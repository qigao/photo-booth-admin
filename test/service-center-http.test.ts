import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('service pages enforce current scope, scalar filters and safe contact rendering',async()=>{
  const store=new PlatformStore(':memory:'),workspace=store.createWorkspace('Service');
  const owner=store.createUser({email:'service-owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const staff=store.createUser({email:'service-staff@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
  const a=store.devices.addLocation(owner,{name:'Allowed shop'}),b=store.devices.addLocation(owner,{name:'Secret shop'});
  store.memberships.setMember(owner,staff.id,'operations',[a.id]);
  const device=store.devices.register(owner,{name:'<script>alert(1)</script>',serial:'SERVICE-A',model:'Mini',locationId:a.id});
  const hidden=store.devices.register(owner,{name:'Secret booth',serial:'SERVICE-B',model:'Mini',locationId:b.id});
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,session=store.createSession(staff.id);
  const request=(path:string,body?:Record<string,string>)=>fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
  try{
    assert.equal((await fetch(base+'/service',{redirect:'manual'})).status,303);
    for(const query of ['source=unknown','source=device&source=simulation','page=0','deviceId=x&deviceId=y','source[x]=simulation'])assert.equal((await request('/service?'+query)).status,422,query);
    const before=store.audit(workspace.id).length;
    const response=await request('/service?source=simulation');assert.equal(response.status,200);
    const html=await response.text();assert.doesNotMatch(html,/Secret shop|Secret booth|<script>alert/);assert.match(html,/SIMULATED/);
    assert.equal((await request(`/devices/${hidden.id}/service`)).status,404);
    const detail=await(await request(`/devices/${device.id}/service?source=simulation`)).text();
    assert.match(detail,/Unknown/);assert.match(detail,/&lt;script&gt;/);assert.match(detail,/<dialog/);assert.match(detail,/source=simulation/);
    assert.equal((await request('/service/help?source=simulation')).status,200);
    assert.equal(store.audit(workspace.id).length,before);
    assert.equal((await request('/service/requests',{_csrf:'bad'})).status,403);
    const ticket=store.operations.createTicket(owner,{deviceId:device.id,source:'device',title:'Repair camera',description:'Camera inspection'});
    const link={deviceId:device.id,expectedCustodyId:store.serviceCenter.device(owner,device.id).device.custodyId,source:'device',ticketId:ticket.id,expectedRevision:'0',requestKey:randomUUID(),reason:'Service history',returnDeviceId:device.id};
    assert.equal((await request('/service/tickets',link)).status,303);
    assert.equal((await request('/service/tickets',link)).status,303);
    const linkedPage=await(await request(`/devices/${device.id}/service?source=device`)).text();
    assert.match(linkedPage,/Warranty revision 0/);
    assert.match(linkedPage,new RegExp(`/operations/tickets/${ticket.id}`));
    const otherWorkspace=store.createWorkspace('Unrelated dealer');
    const otherOwner=store.createUser({email:'unrelated-service@test.com',passwordHash:'unused',workspaceId:otherWorkspace.id,role:'admin'});
    const otherLocation=store.devices.addLocation(otherOwner,{name:'Unrelated location'});
    const otherDevice=store.devices.register(otherOwner,{name:'Unrelated booth',serial:'OTHER-SERVICE',model:'Mini',locationId:otherLocation.id});
    assert.equal((await request(`/devices/${otherDevice.id}/service`)).status,404);
    assert.equal((await request('/service/tickets',{...link,deviceId:otherDevice.id,requestKey:randomUUID()})).status,404);
    store.memberships.setMember(owner,staff.id,'viewer',[a.id]);
    assert.equal((await request('/service')).status,403);
    assert.equal((await request('/service/requests',{source:'simulation',locationId:a.id,model:'Mini',paper:'10',ribbon:'10',reason:'Restock',requestKey:randomUUID()})).status,403);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('service POSTs keep revisions and retries safe and receive exact simulated quantities once',async()=>{
  const store=new PlatformStore(':memory:'),workspace=store.createWorkspace('Receipts');
  const owner=store.createUser({email:'service-receipt@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const staff=store.createUser({email:'service-operator@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
  const location=store.devices.addLocation(owner,{name:'Receiving shop'});store.memberships.setMember(owner,staff.id,'operations',[location.id]);
  const device=store.devices.register(owner,{name:'Service booth',serial:'SERVICE-RECEIPT',model:'Mini',locationId:location.id});
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,session=store.createSession(staff.id);
  const request=(path:string,body?:Record<string,string>)=>fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
  try{
    const warranty={source:'simulation',deviceId:device.id,expectedCustodyId:store.serviceCenter.device(owner,device.id).device.custodyId,returnDeviceId:device.id,startDate:'2026-01-01',endDate:'2027-01-01',contactName:'<img src=x onerror=alert(1)>',contactEmail:'repair@example.com',contactPhone:'12345',notes:'Recorded warranty',reason:'Initial record',expectedRevision:'0',requestKey:randomUUID()};
    assert.equal((await request('/service/warranty',{...warranty,_csrf:'bad'})).status,403);
    let response=await request('/service/warranty',warranty);assert.equal(response.status,303);assert.match(response.headers.get('location')||'',new RegExp(`/devices/${device.id}/service\\?source=simulation`));
    assert.equal((await request('/service/warranty',warranty)).status,303);
    assert.equal((await request('/service/warranty',{...warranty,requestKey:randomUUID(),notes:'Stale replacement'})).status,409);
    const creation={source:'simulation',locationId:location.id,deviceId:device.id,expectedCustodyId:warranty.expectedCustodyId,returnDeviceId:device.id,model:'Mini',paper:'100',ribbon:'30',reason:'Replenishment',requestKey:randomUUID()};
    assert.equal((await request('/service/requests',{...creation,paper:'1.5'})).status,422);
    assert.equal((await request('/service/requests',creation)).status,303);
    assert.equal((await request('/service/requests',creation)).status,303);
    assert.equal((await request('/service/requests',{...creation,paper:'101'})).status,409);
    const report=store.serviceCenter.report(owner,{source:'simulation'});assert.equal(report.total,1);
    const row=report.requests[0]!;
    const change=(action:string,revision:number,extras:Record<string,string>={})=>({source:'simulation',returnDeviceId:device.id,action,expectedRevision:String(revision),requestKey:randomUUID(),reason:'Checked by operator',...extras});
    assert.equal((await request(`/service/requests/${row.id}/transition`,change('confirm',row.revision,{source:'device'}))).status,409);
    assert.equal((await request(`/service/requests/${row.id}/transition`,change('confirm',row.revision))).status,303);
    let current=store.serviceCenter.report(owner,{source:'simulation'}).requests[0]!;
    assert.equal((await request(`/service/requests/${row.id}/transition`,change('ship',current.revision,{reference:'<script>alert(2)</script>'}))).status,303);
    current=store.serviceCenter.report(owner,{source:'simulation'}).requests[0]!;
    const receipt=change('receive',current.revision,{reference:'Counted receipt',paper:'100',ribbon:'30'});
    assert.equal((await request(`/service/requests/${row.id}/transition`,{...receipt,paper:'99'})).status,422);
    assert.equal((await request(`/service/requests/${row.id}/transition`,receipt)).status,303);
    assert.equal((await request(`/service/requests/${row.id}/transition`,receipt)).status,303);
    const stock=store.supplies.report(workspace.id,{source:'simulation'},null).inventory[0]!;assert.equal(stock.paper,100);assert.equal(stock.ribbon,30);
    assert.equal(store.supplies.report(workspace.id,{source:'device'},null).inventory.length,0);
    const page=await(await request(`/devices/${device.id}/service?source=simulation`)).text();
    assert.match(page,/&lt;img/);assert.match(page,/&lt;script&gt;alert\(2\)/);assert.doesNotMatch(page,/<img src=x|<script>alert/);assert.match(page,/received/);
    for(let revision=1;revision<=50;revision++)store.serviceCenter.saveWarranty(owner,{...warranty,expectedRevision:revision,requestKey:randomUUID(),reason:'Contact revision '+revision});
    const history=await(await request(`/devices/${device.id}/service?source=simulation`)).text();
    const next=history.match(/rel="next" href="([^"]+)"/);assert.ok(next,'Warranty history must remain reachable when no request needs a second page');
    const secondPage=await(await request(next[1]!.replaceAll('&amp;','&'))).text();
    assert.match(secondPage,/Revision 1 · 2026-01-01/);
    assert.doesNotMatch(secondPage,/rel="next"/);
    store.memberships.setMember(owner,staff.id,'viewer',[location.id]);
    assert.equal((await request(`/service/requests/${row.id}/transition`,receipt)).status,403);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});


test('historical service links preserve custody after a device returns to the same location',async()=>{
  const store=new PlatformStore(':memory:'),workspace=store.createWorkspace('Custody');
  const owner=store.createUser({email:'service-custody@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const first=store.devices.addLocation(owner,{name:'First location'}),second=store.devices.addLocation(owner,{name:'Second location'});
  const device=store.devices.register(owner,{name:'Custody booth',serial:'HTTP-CUSTODY',model:'Mini',locationId:first.id});
  const oldCustody=store.serviceCenter.device(owner,device.id).device.custodyId;
  const warranty={deviceId:device.id,source:'device',startDate:'2026-01-01',endDate:'2027-01-01',contactName:'Original contact',reason:'Recorded contact',expectedRevision:0,expectedCustodyId:oldCustody,requestKey:randomUUID()};
  store.serviceCenter.saveWarranty(owner,warranty);
  store.devices.update(owner,device.id,{name:device.name,locationId:second.id});
  store.devices.update(owner,device.id,{name:device.name,locationId:first.id});
  const currentCustody=store.serviceCenter.device(owner,device.id).device.custodyId;
  store.serviceCenter.saveWarranty(owner,{...warranty,contactName:'Returned custody contact',expectedCustodyId:currentCustody,requestKey:randomUUID()});
  const session=store.createSession(owner.id),server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const request=(path:string)=>fetch(base+path,{headers:{Cookie:`frame_session=${session.token}`}});
  try{
    const page=await(await request('/service?source=device&locationId='+first.id)).text();
    const links=[...page.matchAll(/href="(\/devices\/[^\"]+\/service\?[^\"]+)"/g)].map(match=>new URL(match[1]!.replaceAll('&amp;','&'),base));
    const historical=links.find(link=>link.searchParams.get('custodyId')===oldCustody);assert.ok(historical);
    assert.equal(historical.searchParams.get('locationId'),first.id);
    const detail=await(await request(historical.pathname+historical.search)).text();
    assert.match(detail,/Original contact/);assert.doesNotMatch(detail,/Returned custody contact|id="warranty-edit"|id="request-new"/);
    assert.match(detail,new RegExp(`name="custodyId" value="${oldCustody}"`));
    const stale=await fetch(base+'/service/warranty',{redirect:'manual',method:'POST',headers:{Cookie:`frame_session=${session.token}`,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:session.csrf,deviceId:device.id,source:'device',startDate:'2026-01-01',endDate:'2027-01-01',contactName:'Stale overwrite',reason:'Old open form',expectedRevision:'1',expectedCustodyId:oldCustody,requestKey:randomUUID()})});
    assert.equal(stale.status,409);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
