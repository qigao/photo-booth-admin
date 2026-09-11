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
  const bills:ReturnType<PlatformStore['settlements']['createBill']>[]=[];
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
    const response=await fetch(`http://127.0.0.1:${(server.address() as AddressInfo).port}/settlements?source=simulation&view=reconciliation`,{headers:{Cookie:`frame_session=${session.token}`}});
    assert.equal(response.status,200);const html=await response.text();
    assert.match(html,/Totals cannot be calculated/);assert.match(html,/Add rule version/);assert.match(html,/missing_rule/);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});


test('settlement workspaces paginate focused lists without changing period totals and preserve modal context',async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Paged finance');
 const owner=store.createUser({email:'pages@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'}),location=store.devices.addLocation(owner,{name:'Paged shop'});
 const device=store.devices.register(owner,{name:'Page booth',serial:randomUUID(),model:'Mini',locationId:location.id}),at=Date.now()-60000;
 store.settlements.addRule(owner,{locationId:location.id,currency:'CNY',effectiveAt:0,feeBps:0,fixedFeeMinor:0,platformBps:0});
 const bills:ReturnType<PlatformStore['settlements']['createBill']>[]=[];
 for(let i=0;i<12;i++){
  const orderId=randomUUID(),time=at+i*10;
  store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:1000,currency:'CNY',paidAt:time,photoCount:0,photos:[]},time,'simulation');
  store.workflows.simulatePayment(owner,orderId,{requestKey:randomUUID()},time);store.settlements.sync(owner,location.id);
  bills.push(store.settlements.createBill(owner,{requestKey:randomUUID(),locationId:location.id,currency:'CNY',source:'simulation',from:time,to:time+1}));
  const missing=randomUUID();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId:missing,transactionId:randomUUID(),amountMinor:500,currency:'CNY',paidAt:time,photoCount:0,photos:[]},time,'simulation');
  store.settlements.cases.open(owner,{locationId:location.id,orderId:missing,currency:'CNY',source:'simulation',type:'unconfirmed_payment'});
 }
 const untracked='ffffffff-ffff-4fff-8fff-ffffffffffff';store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId:untracked,transactionId:randomUUID(),amountMinor:500,currency:'CNY',paidAt:at,photoCount:0,photos:[]},at,'simulation');
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,session=store.createSession(owner.id);
 const request=(path:string,body?:Record<string,string>)=>fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
 try{
  const query=new URLSearchParams({source:'simulation',currency:'CNY',locationId:location.id,from:String(at),to:String(at+200),pageSize:'10',page:'2',status:'draft'});
  let response=await request('/settlements?'+query);assert.equal(response.status,200);let html=await response.text();
  assert.equal((html.match(/View bill<span/g)||[]).length,2);assert.match(html,/CNY 120\.00/);assert.doesNotMatch(html,/<h2>Investigation cases/);assert.match(html,/12 bills/);assert.match(html,/page=2/);
  const selected=bills[0]!;response=await request(`/settlements/${selected.id}?`+query);assert.equal(response.status,200);html=await response.text();assert.match(html,/page=2/);assert.match(html,/CNY 120\.00/);
  response=await request(`/settlements/${selected.id}/refresh?`+query,{});assert.equal(response.status,303);const redirect=new URL(response.headers.get('location')!,base);assert.equal(redirect.searchParams.get('page'),'2');assert.equal(redirect.searchParams.get('from'),String(at));
  query.set('view','reconciliation');query.set('differencePage','2');response=await request('/settlements?'+query);assert.equal(response.status,200);html=await response.text();assert.equal((html.match(/unconfirmed_payment<\/td>/g)||[]).length,3);assert.match(html,/Track difference/);assert.match(html,/<dialog[^>]+track-difference/);assert.doesNotMatch(html,/<h2>Bills<\/h2>/);
  query.set('view','cases');query.set('casePage','2');query.set('caseStatus','open');response=await request('/settlements?'+query);assert.equal(response.status,200);html=await response.text();assert.equal((html.match(/Open case<span/g)||[]).length,2);assert.match(html,/12 cases/);
  assert.equal(store.settlements.reconciliation(ws.id,{from:at,to:at+200,source:'simulation',currency:'CNY'},null).total,13);assert.equal(store.settlements.cases.list(ws.id,null).length,12);
  const reviewer=store.createUser({email:'page-review@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'}),reviewSession=store.createSession(reviewer.id);
  const billContext=new URLSearchParams(query);billContext.set('view','bills');billContext.set('casePage','1');billContext.set('differencePage','1');
  for(const bill of bills.slice(0,2)){
   const changed=await fetch(base+`/settlements/${bill.id}/review?`+billContext,{method:'POST',redirect:'manual',headers:{Cookie:`frame_session=${reviewSession.token}`,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:reviewSession.csrf})});
   assert.equal(changed.status,303);const target=new URL(changed.headers.get('location')!,base);assert.equal(target.searchParams.get('status'),'draft');
   if(bill===bills[1]){assert.equal(target.searchParams.get('page'),'1');assert.equal((await fetch(target,{headers:{Cookie:`frame_session=${reviewSession.token}`}})).status,200);}
  }
  const orderedCases=store.settlements.cases.list(ws.id,null),related=orderedCases.find(c=>c.eventTimes.includes(bills[1]!.from))!;
  assert.ok(orderedCases.indexOf(related)>=10,'related case is beyond the first ten displayed cases');
  store.workflows.simulatePayment(owner,related.orderId,{requestKey:'correct-off-page'},Date.now());
  assert.equal(store.settlements.reconciliation(ws.id,{from:bills[1]!.from,to:bills[1]!.to,source:'simulation',currency:'CNY'},null).total,0);
  assert.throws(()=>store.settlements.makePayable(owner,bills[1]!.id),/cases/,'off-page case continues to block financial progression');
  let changedCase=store.settlements.cases.change(owner,related.id,'claim',{revision:related.revision});
  changedCase=store.settlements.cases.change(owner,related.id,'submit',{revision:changedCase.revision,reference:'corrected-source',reason:'Source payment corrected'});
  store.settlements.cases.change(reviewer,related.id,'approve',{revision:changedCase.revision,reason:'Independently checked source'});
  const resolvedContext=new URLSearchParams(billContext);resolvedContext.set('view','cases');resolvedContext.set('page','1');resolvedContext.set('caseStatus','resolved');
  response=await request('/settlements?'+resolvedContext);assert.equal(response.status,200);html=await response.text();assert.match(html,/1 cases/);assert.equal((html.match(/Open case<span/g)||[]).length,1);
  const invalidContext=new URLSearchParams(billContext);invalidContext.set('page','999');const before=store.audit(ws.id).length;
  assert.equal((await request(`/settlements/${bills[2]!.id}/refresh?`+invalidContext,{})).status,422);assert.equal(store.audit(ws.id).length,before);
  for(const bad of ['pageSize=11','caseStatus=bogus','view=bogus','page=1e2','page=1&page=2'])assert.equal((await request('/settlements?source=simulation&'+bad)).status,422);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
