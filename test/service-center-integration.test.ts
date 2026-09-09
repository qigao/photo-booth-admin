import { test } from 'node:test';
import assert from 'node:assert/strict';
import { PlatformStore } from '../src/store.js';
import { randomUUID } from 'node:crypto';

test('service associations use existing repair tickets and preserve the warranty revision when terms change', () => {
  const store = new PlatformStore(':memory:');
  try {
    const workspace=store.createWorkspace('Linked repair history');
    const owner=store.createUser({email:'service-links@example.test',passwordHash:'test',workspaceId:workspace.id,role:'admin'});
    const location=store.devices.addLocation(owner,{name:'Repair location'});
    const device=store.devices.register(owner,{name:'Repair booth',serial:'SERVICE-LINK',model:'Mini',locationId:location.id});
    const now=Date.now();
    store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'test',config:'1'},now,'simulation');
    const warranty={expectedCustodyId:store.serviceCenter.device(owner,device.id,{source:'simulation'}).device.custodyId,deviceId:device.id,source:'simulation',startDate:'2026-01-01',endDate:'2026-12-31',contactName:'Repair desk',contactEmail:'repair@example.test',contactPhone:'12345',notes:'Original coverage',reason:'Initial terms',expectedRevision:0,requestKey:'warranty'};
    store.serviceCenter.saveWarranty(owner,warranty,now);
    const request=store.serviceCenter.createRequest(owner,{expectedCustodyId:warranty.expectedCustodyId,locationId:location.id,deviceId:device.id,source:'simulation',model:'Mini',paper:10,ribbon:5,reason:'Parts for repair',requestKey:'parts'},now);
    const ticket=store.operations.createTicket(owner,{deviceId:device.id,source:'simulation',title:'Existing repair',description:'Repair tracked only in Operations'},now+1);
    const input={requestId:request.id,source:'simulation',ticketId:ticket.id,expectedRevision:request.revision,requestKey:'link',reason:'Associate repair parts'};
    const link=store.serviceCenter.linkTicket(owner,input,now+2);
    assert.equal(link.warrantyRevision,1);
    assert.deepEqual(store.serviceCenter.linkTicket(owner,input,now+3),link);
    store.serviceCenter.saveWarranty(owner,{...warranty,notes:'Revised coverage',expectedRevision:1,requestKey:'warranty-2'},now+4);
    const report=store.serviceCenter.report(owner,{source:'simulation'});
    assert.equal(report.requests[0]!.ticketLinks?.[0]?.warrantyRevision,1);
    assert.equal(report.requests[0]!.ticketLinks?.[0]?.ticketId,ticket.id);
    assert.equal(store.operations.tickets(workspace.id,{deviceId:device.id,source:'simulation'},null).length,1,'service linking creates no parallel repair ticket');
    assert.equal(store.operations.ticket(workspace.id,ticket.id,null)!.status,'open','service linking does not change repair state');
  } finally { store.close(); }
});

test('a transferred device cannot retarget its outstanding shipment or expose former dealer warranty contacts', () => {
  const store = new PlatformStore(':memory:');
  try {
    const a = store.createWorkspace('Original dealer'), b = store.createWorkspace('Receiving dealer');
    const owner = store.createUser({ email:'service-original@example.test', passwordHash:'test', workspaceId:a.id, role:'admin' });
    const buyer = store.createUser({ email:'service-buyer@example.test', passwordHash:'test', workspaceId:b.id, role:'admin' });
    const first = store.devices.addLocation(owner,{name:'Original receiving store'});
    const second = store.devices.addLocation(buyer,{name:'New dealer store'});
    const device = store.devices.register(owner,{name:'Service booth',serial:'SERVICE-CUSTODY',model:'Mini',locationId:first.id});
    const now = Date.now();
    const warranty = {expectedCustodyId:store.serviceCenter.device(owner,device.id,{source:'simulation'}).device.custodyId,deviceId:device.id,source:'simulation',startDate:'2026-01-01',endDate:'2026-12-31',contactName:'Original private contact',contactEmail:'private-original@example.test',contactPhone:'+861234',notes:'Original dealer agreement',reason:'Recorded agreement',expectedRevision:0,requestKey:'original-warranty'};
    store.serviceCenter.saveWarranty(owner,warranty,now);
    const created = store.serviceCenter.createRequest(owner,{expectedCustodyId:warranty.expectedCustodyId,locationId:first.id,deviceId:device.id,model:'Mini',source:'simulation',paper:100,ribbon:20,reason:'Original location supplies',requestKey:'original-order'},now);
    const confirmed = store.serviceCenter.transition(owner,created.id,{action:'confirm',expectedRevision:created.revision,requestKey:'confirm',reason:'Manually confirmed'},now+1);
    const shipped = store.serviceCenter.transition(owner,created.id,{action:'ship',expectedRevision:confirmed.revision,requestKey:'ship',reason:'Simulated shipment',reference:'TEST-SHIP'},now+2);
    const transfer = store.lifecycle.request(owner,{deviceId:device.id,targetWorkspaceId:b.id,targetLocationId:second.id,reason:'Device sold'},now+3);
    store.lifecycle.accept(buyer,transfer.id,'Accepted custody',now+4);
    store.lifecycle.complete(owner,transfer.id,{reason:'Completed handover'},now+5);
    assert.equal(store.serviceCenter.device(buyer,device.id,{source:'simulation'}).device.warranty,null);
    assert.ok(!JSON.stringify(store.serviceCenter.report(buyer,{source:'simulation'})).includes('private-original'));
    assert.throws(()=>store.serviceCenter.transition(buyer,created.id,{action:'receive',expectedRevision:shipped.revision,requestKey:'foreign-receipt',reason:'Foreign attempt',reference:'NO',paper:100,ribbon:20}),/not found|permission/i);
    const receipt = {action:'receive',expectedRevision:shipped.revision,requestKey:'original-receipt',reason:'Counted full delivery at original location',reference:'TEST-RECEIPT',paper:100,ribbon:20};
    store.serviceCenter.transition(owner,created.id,receipt,now+6);
    store.serviceCenter.transition(owner,created.id,receipt,now+7);
    const inventory = store.supplies.report(a.id,{source:'simulation'},null).inventory;
    assert.equal(inventory.length,1);assert.equal(inventory[0]!.locationId,first.id);assert.equal(inventory[0]!.paper,100);
    assert.equal(store.supplies.report(b.id,{source:'simulation'},null).inventory.length,0);
    assert.equal(store.supplies.report(a.id,{source:'device'},null).inventory.length,0);
    assert.equal(store.serviceCenter.device(owner,device.id,{source:'simulation'}).warrantyHistory[0]!.contactEmail,'private-original@example.test');
    const back = store.lifecycle.request(buyer,{deviceId:device.id,targetWorkspaceId:a.id,targetLocationId:first.id,reason:'Device returned'},now+8);
    store.lifecycle.accept(owner,back.id,'Accepted return',now+9);
    store.lifecycle.complete(buyer,back.id,{reason:'Return handover'},now+10);
    assert.equal(store.serviceCenter.device(owner,device.id,{source:'simulation'}).device.warranty,null,'returning to the old dealer starts a new warranty custody');
    assert.throws(()=>store.serviceCenter.saveWarranty(owner,{...warranty,expectedRevision:1,requestKey:'stale-warranty'},now+11),/revision|custody/i);
    store.telemetry.ingest(store.devices.get(a.id,device.id)!,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'test',config:'1'},now+12,'simulation');
    const newTicket=store.operations.createTicket(owner,{deviceId:device.id,source:'simulation',title:'New custody repair',description:'Created only after return'},now+13);
    assert.throws(()=>store.serviceCenter.linkTicket(owner,{requestId:created.id,source:'simulation',ticketId:newTicket.id,expectedRevision:4,requestKey:'wrong-custody-link',reason:'Old shipment must not acquire new repair'},now+14),/ticket.*not found|custody/i);
  } finally { store.close(); }
});
