import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('order operations render scoped modals and enforce refund separation, CSRF and simulation boundary', async () => {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Dealer');
  const owner = store.createUser({email:'owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const approver = store.createUser({email:'approver@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
  const a = store.devices.addLocation(owner,{name:'Allowed shop'}), b = store.devices.addLocation(owner,{name:'Hidden shop'});
  const device = store.devices.register(owner,{name:'Allowed booth',serial:'WORKFLOW-A',model:'Mini',locationId:a.id});
  const hidden = store.devices.register(owner,{name:'Secret booth',serial:'WORKFLOW-B',model:'Mini',locationId:b.id});
  store.memberships.setMember(owner,approver.id,'finance',[a.id]);
  store.memberships.addGrant(owner,approver.id,'refund_approver',[a.id]);
  const order = (d: typeof device, source:'simulation'|'device') => {
    const event = {v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:Date.now()-1000,photoCount:2,photos:[]};
    store.telemetry.ingest(d,event,Date.now(),source); return event.orderId;
  };
  const simulated = order(device,'simulation'), real = order(device,'device'), secret = order(hidden,'simulation');
  store.devices.issueCredential(owner,device.id);
  store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'1',config:'1',capabilities:['reprint']});
  store.telemetry.fulfillmentCommand(owner,real,'reprint',randomUUID(),'PRIVATE ORDER REASON');
  const server = createApp({store}).listen(0,'127.0.0.1'); await once(server,'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const session = store.createSession(owner.id), staffSession = store.createSession(approver.id);
  const request = (path:string,body?:Record<string,string>,staff=false) => {
    const auth = staff ? staffSession : session;
    return fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${auth.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:auth.csrf,...body}):undefined});
  };
  try {
    const defaultHtml=await(await request('/orders/operations')).text();const defaultSource=defaultHtml.match(/name="source" value="([^"]*)"/)![1]!;assert.equal((await request('/orders/operations?source='+defaultSource)).status,200);
    let response = await request('/orders/operations',undefined,true);
    assert.equal(response.status,200); assert.doesNotMatch(await response.text(),/Secret booth/);
    assert.equal((await request(`/orders/operations/${secret}`,undefined,true)).status,404);
    response = await request(`/orders/operations/${simulated}`);
    assert.equal(response.status,200); const html = await response.text();
    assert.match(html,/<dialog id="order-review"/); assert.match(html,/Recorded order/); assert.doesNotMatch(html,/Simulate payment confirmation/);
    assert.equal((await request(`/orders/operations/${real}/simulate-payment`,{requestKey:randomUUID()})).status,409);
    assert.equal((await request(`/orders/operations/${simulated}/simulate-payment`,{requestKey:randomUUID(),_csrf:'invalid'})).status,403);
    assert.equal((await request(`/orders/operations/${simulated}/simulate-payment`,{requestKey:randomUUID()},true)).status,403);
    assert.equal((await request(`/orders/operations/${simulated}/simulate-payment`,{requestKey:randomUUID()})).status,303);
    assert.match(await (await request(`/orders/operations/${simulated}`)).text(),/Set print quantity/);
    const receipt=store.workflows.summary(workspace.id,simulated).channelPayments[0]!;
    const receiptHtml=await(await request(`/orders/operations/${simulated}`)).text();
    assert.ok(receiptHtml.includes(receipt.merchantId!));assert.ok(receiptHtml.includes(receipt.providerReference!));
    assert.match(receiptHtml,/Dealer receives directly/);
    assert.equal((await request(`/orders/operations/${simulated}/print-plan`,{copies:'2',reason:'Two-copy package'})).status,303);
    assert.equal(store.workflows.summary(workspace.id,simulated).print?.expectedCopies,2);
    assert.match(await (await request(`/orders/operations/${simulated}`)).text(),/Remaining copies/);
    const refundKey = randomUUID();
    assert.equal((await request(`/orders/operations/${simulated}/request-refund`,{requestKey:refundKey,amountMinor:'1000',reason:'Missing print'})).status,303);
    const refund = store.workflows.summary(workspace.id,simulated).refunds[0]!;
    assert.match(await (await request(`/orders/operations/${simulated}`)).text(),/name="amountMinor" min="1" max="1500"/);
    const remaining=store.workflows.requestRefund(owner,simulated,{requestKey:randomUUID(),amountMinor:1500,reason:'Remaining balance'});
    assert.doesNotMatch(await (await request(`/orders/operations/${simulated}`)).text(),/id="request-refund"/);
    store.workflows.approveRefund(approver,remaining.id,false,'Duplicate request rejected');
    assert.match(await (await request(`/orders/operations/${simulated}`)).text(),/name="amountMinor" min="1" max="1500"/);
    assert.equal((await request(`/orders/operations/${simulated}/approve`,{refundId:refund.id,reason:'Checked'})).status,409);
    assert.equal((await request(`/orders/operations/${real}/approve`,{refundId:refund.id,reason:'Wrong order'},true)).status,404);
    response = await request(`/orders/operations/${simulated}`,undefined,true);
    assert.equal(response.status,200); assert.match(await response.text(),/Review refund/);
    assert.equal((await request(`/orders/operations/${simulated}/approve`,{refundId:refund.id,reason:'Checked'},true)).status,303);
    assert.equal((await request(`/orders/operations/${simulated}/simulate-refund`,{refundId:refund.id,result:'success'})).status,303);
    assert.equal(store.workflows.summary(workspace.id,simulated).refunds.find(row=>row.id===refund.id)!.status,'succeeded');
    const completed=store.workflows.summary(workspace.id,simulated).refunds.find(row=>row.id===refund.id)!;
    assert.ok((await(await request(`/orders/operations/${simulated}`)).text()).includes(completed.providerReference!));
    store.memberships.setMember(owner,approver.id,'operations',[a.id]);
    const deviceResponse = await request(`/devices/${device.id}`,undefined,true);
    assert.equal(deviceResponse.status,200);
    assert.doesNotMatch(await deviceResponse.text(),/PRIVATE ORDER REASON/);
    store.memberships.setMember(owner,approver.id,'viewer',[a.id]);
    assert.equal((await request(`/orders/operations/${simulated}`,undefined,true)).status,403);
  } finally { await new Promise<void>(resolve=>server.close(()=>resolve())); store.close(); }
});

test('order operations expose explicit early-refund acknowledgement and one compensation modal', async () => {
  const store = new PlatformStore(':memory:'), workspace = store.createWorkspace('Early refund dealer');
  const owner = store.createUser({email:'early-owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const approver = store.createUser({email:'early-reviewer@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const location = store.devices.addLocation(owner,{name:'Early shop'}), device = store.devices.register(owner,{name:'Early booth',serial:'EARLY-WORKFLOW',model:'Mini',locationId:location.id});
  const now = Date.now(), orderId = randomUUID();
  store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:now,photoCount:0,photos:[]},now,'simulation');
  store.workflows.simulatePayment(owner,orderId,{requestKey:randomUUID()},now+1); store.printJobs.plan(owner,orderId,2,'Two copies',now+2);
  store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim',config:'1',printProtocol:1},now+3,'simulation');
  const sent = store.printJobs.commands(device,'simulation',now+4)[0]!; store.printJobs.forwarded(device,'simulation',sent,now+4);
  const server = createApp({store}).listen(0,'127.0.0.1'); await once(server,'listening'); const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const ownerSession = store.createSession(owner.id), reviewerSession = store.createSession(approver.id);
  const request = (path:string, body?:Record<string,string>, reviewer=false) => { const auth=reviewer?reviewerSession:ownerSession; return fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${auth.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:auth.csrf,...body}):undefined}); };
  try {
    let html = await (await request(`/orders/operations/${orderId}`)).text(); assert.match(html,/Request exceptional early refund/);
    const refundResponse = await request(`/orders/operations/${orderId}/request-early-refund`,{requestKey:randomUUID(),amountMinor:'1000',reason:'Customer cannot wait'}); assert.equal(refundResponse.status,303);
    const refund = store.workflows.summary(workspace.id,orderId).refunds[0]!;
    assert.match(await (await request(`/orders/operations/${orderId}`,undefined,true)).text(),/acknowledge the unresolved print risk/);
    assert.equal((await request(`/orders/operations/${orderId}/approve`,{refundId:refund.id,reason:'Reviewed'},true)).status,409);
    assert.equal((await request(`/orders/operations/${orderId}/approve`,{refundId:refund.id,reason:'Reviewed early risk',acceptEarly:'yes'},true)).status,303);
    assert.equal((await request(`/orders/operations/${orderId}/simulate-refund`,{refundId:refund.id,result:'success'})).status,303);
    const original = store.printJobs.summary(workspace.id,orderId)!.attempts[0]!;
    store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'fulfillment',orderId,operationId:original.id,stage:'print',status:'failed',sequence:1,occurredAt:now+10,message:'Jam',printedCopies:1,wastedCopies:1},now+10,'simulation');
    html = await (await request(`/orders/operations/${orderId}`)).text(); assert.match(html,/Request compensation print/);
    assert.equal((await request(`/orders/operations/${orderId}/compensate`,{refundId:refund.id,requestKey:randomUUID(),reason:'Deliver missing copy'})).status,303);
    html = await (await request(`/orders/operations/${orderId}`)).text(); assert.match(html,/Compensation print queued/);
  } finally { await new Promise<void>(resolve=>server.close(()=>resolve())); store.close(); }
});
