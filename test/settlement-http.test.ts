import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('settlement pages isolate scopes, require CSRF and review rights, and label simulated receipts', async () => {
  const store=new PlatformStore(':memory:');
  assert.ok(store.settlements,'settlement store must be wired');
  const workspace=store.createWorkspace('Dealer');
  const owner=store.createUser({email:'owner@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const staff=store.createUser({email:'finance@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'viewer'});
  const a=store.devices.addLocation(owner,{name:'Allowed shop'}), b=store.devices.addLocation(owner,{name:'Secret shop'});
  store.memberships.setMember(owner,staff.id,'finance',[a.id]);
  const at=Date.now()-3_600_000;
  const date=(value:number)=>new Date(value+8*3_600_000).toISOString().slice(0,10);
  const bills=[];
  for(const location of [a,b]) {
    const device=store.devices.register(owner,{name:location.name+' booth',serial:location.id,model:'Mini',locationId:location.id});
    const orderId=randomUUID();
    store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:at,photoCount:0,photos:[]},at,'simulation');
    store.workflows.simulatePayment(owner,orderId,{requestKey:randomUUID()},at);
    store.settlements.addRule(owner,{locationId:location.id,currency:'CNY',effectiveAt:at-1000,feeBps:100,fixedFeeMinor:0,platformBps:1000});
    store.settlements.sync(owner,location.id);
    bills.push(store.settlements.createBill(owner,{requestKey:randomUUID(),locationId:location.id,currency:'CNY',source:'simulation',from:date(at),to:date(at)}));
  }
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,session=store.createSession(staff.id);
  const request=(path:string,body?:Record<string,string>)=>fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
  try {
    const defaultHtml=await(await request('/settlements')).text();const defaultSource=defaultHtml.match(/name="source" value="([^"]*)"/)![1]!;assert.equal((await request('/settlements?source='+defaultSource)).status,200);
    assert.equal((await request('/settlements?source=')).status,422);
    assert.equal((await request('/settlements?currency=INVALID')).status,422);
    let response=await request('/settlements?source=simulation');assert.equal(response.status,200);
    const html=await response.text();assert.match(html,/Records/);assert.doesNotMatch(html,/Secret shop/);
    const realOnly=await request('/settlements?source=channel');assert.equal(realOnly.status,200);assert.doesNotMatch(await realOnly.text(),new RegExp(bills[0]!.id));
    assert.equal((await request(`/settlements/${bills[1]!.id}`)).status,404);
    assert.equal((await request(`/settlements/${bills[1]!.id}/export.csv`)).status,404);
    const id=bills[0]!.id;
    assert.equal((await request(`/settlements/${id}/review`,{_csrf:'invalid'})).status,403);
    assert.equal((await request(`/settlements/${id}/review`,{})).status,303);
    assert.equal((await request(`/settlements/${id}/payable`,{})).status,303);
    const receiptKey=randomUUID();
    assert.equal((await request(`/settlements/${id}/payment`,{reference:'BAD-DATE',reason:'Invalid receipt date',requestKey:randomUUID(),amountMinor:String(bills[0]!.totals.dueMinor),currency:'CNY',receivedAt:'2026-02-30T12:00'})).status,422);
    assert.equal((await request(`/settlements/${id}/payment`,{reference:'SIM-REF',reason:'Demo receipt',requestKey:receiptKey,amountMinor:String(bills[0]!.totals.dueMinor),currency:'CNY',receivedAt:String(at)})).status,303);
    assert.equal(store.settlements.bill(workspace.id,id,[a.id]).status,'payable');
    assert.equal((await request(`/settlements/${id}/verify`,{receiptRequestKey:receiptKey,reason:'Checked'})).status,409);
    const ownerSession=store.createSession(owner.id);
    assert.equal((await fetch(base+`/settlements/${id}/verify`,{redirect:'manual',method:'POST',headers:{Cookie:`frame_session=${ownerSession.token}`,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:ownerSession.csrf,receiptRequestKey:receiptKey,reason:'Checked independently'})})).status,303);
    assert.equal(store.settlements.bill(workspace.id,id,[a.id]).status,'simulated_paid');
    response=await request(`/settlements/${id}`);assert.equal(response.status,200);assert.match(await response.text(),/Receipt/);
    assert.equal((await request(`/settlements/${id}/adjust`,{amountMinor:'-100',reason:'=SUM(1,2)',requestKey:randomUUID()})).status,303);
    response=await request(`/settlements/${id}/export.csv`);assert.equal(response.status,200);assert.match(response.headers.get('content-disposition')||'',/attachment/);
    const csv=await response.text();assert.match(csv,/SIM-REF/);assert.match(csv,/originalPaymentId/);assert.match(csv,/cumulativeRefundBeforeMinor/);assert.match(csv,/referenceBillId/);assert.match(csv,/'=SUM\(1,2\)/);assert.match(csv,/,-100,/);
    assert.ok(store.audit(workspace.id).some(entry=>entry.action==='settlement.exported'));
    store.memberships.setMember(owner,staff.id,'manager',[a.id]);
    assert.equal((await request('/settlements/rules',{locationId:a.id,currency:'CNY',effectiveAt:String(Date.now()+86400000),feeBps:'100',fixedFeeMinor:'0',platformBps:'1000'})).status,403);
    store.memberships.setMember(owner,staff.id,'operations',[a.id]);
    assert.equal((await request('/settlements')).status,403);
  } finally {await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('missing rule leaves the finance page usable for adding a rule without fabricating totals',async()=>{
  const store=new PlatformStore(':memory:');const workspace=store.createWorkspace('Missing rule');
  const owner=store.createUser({email:'missing@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
  const location=store.devices.addLocation(owner,{name:'Needs a contract rule'});
  const device=store.devices.register(owner,{name:'Booth',serial:'MISSING-RULE',model:'Mini',locationId:location.id});
  const at=Date.now()-1000,orderId=randomUUID();
  store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:1000,currency:'CNY',paidAt:at,photoCount:0,photos:[]},at,'simulation');
  store.workflows.simulatePayment(owner,orderId,{requestKey:randomUUID()},at);
  store.settlements.sync(owner,location.id);
  const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');
  const session=store.createSession(owner.id);
  try {
    const response=await fetch(`http://127.0.0.1:${(server.address() as AddressInfo).port}/settlements?source=simulation`,{headers:{Cookie:`frame_session=${session.token}`}});
    assert.equal(response.status,200);const html=await response.text();
    assert.match(html,/Totals cannot be calculated/);assert.match(html,/Add rule version/);assert.match(html,/missing_rule/);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
