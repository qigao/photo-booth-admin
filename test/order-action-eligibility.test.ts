import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import type {DatabaseSync} from 'node:sqlite';
import {PlatformStore} from '../src/store.js';

function fixture(source:'simulation'|'device'='simulation'){
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Eligibility'),actor=store.createUser({email:'owner@test.io',passwordHash:'x',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:location.id}),orderId=randomUUID(),now=Date.now();
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:1000,currency:'CNY',paidAt:now,photoCount:0,photos:[]},now,source);
 const db=(store as unknown as {db:DatabaseSync}).db;
 const paid=()=>store.workflows.simulatePayment(actor,orderId,{requestKey:randomUUID()});
 const remaining=()=>{paid();store.printJobs.plan(actor,orderId,2,'Two copies');const attempt=store.printJobs.summary(ws.id,orderId)!.attempts[0]!;store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'fulfillment',orderId,operationId:attempt.id,stage:'print',status:'failed',sequence:1,occurredAt:now,message:'Jam',printedCopies:1,wastedCopies:1},now,'simulation');};
 const snapshot=()=>JSON.stringify(db.prepare("SELECT name FROM sqlite_master WHERE type='table' ORDER BY name").all().map(r=>[r.name,db.prepare(`SELECT * FROM "${r.name}" ORDER BY rowid`).all()]));
 return {store,actor,device,orderId,now,db,paid,remaining,snapshot};
}
function failure(fn:()=>unknown){try{fn();assert.fail('Expected rejection');}catch(e){assert.ok(e instanceof Error && 'status' in e);return {status:e.status,message:e.message};}}

test('new fulfillment commands reject disabled devices but an accepted request remains replayable',()=>{
 const f=fixture();try{
  f.db.prepare('UPDATE devices SET capabilities_json=?').run('["retry-upload","reprint"]');
  const key=randomUUID(),accepted=f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'retry-upload',key,'Retry',f.now,true);
  f.store.lifecycle.disable(f.actor,f.device.id,'Repair',f.now+1);
  f.db.prepare('UPDATE devices SET capabilities_json=?').run('["retry-upload","reprint"]');
  for(const type of ['retry-upload','reprint'] as const){
   const before=f.snapshot();assert.throws(()=>f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,type,randomUUID(),'Retry',f.now+40000,true),/disabled/i);assert.equal(f.snapshot(),before);
   assert.deepEqual(failure(()=>f.store.telemetry.assertFulfillmentEligible(f.actor,f.orderId,type,f.now+40000,true)),failure(()=>f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,type,randomUUID(),'Retry',f.now+40000,true)));
  }
  assert.equal(f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'retry-upload',key,'Retry',f.now+40000,true).id,accepted.id);
 }finally{f.store.close();}
});

test('round-trip transfer cannot admit a new command for a previous custody order',()=>{
 const f=fixture();try{
  f.db.prepare('UPDATE devices SET capabilities_json=?').run('["retry-upload","reprint"]');
  const key=randomUUID(),accepted=f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'retry-upload',key,'Retry',f.now,true);
  const other=f.store.createUser({email:'buyer@test.io',passwordHash:'x',workspaceId:f.store.createWorkspace('Buyer').id,role:'admin'}),location=f.store.devices.addLocation(other,{name:'Buyer shop'});
  const move=f.store.lifecycle.request(f.actor,{deviceId:f.device.id,targetWorkspaceId:other.workspaceId,targetLocationId:location.id,reason:'Sale'},f.now+10);f.store.lifecycle.accept(other,move.id,'Accept',f.now+11);f.store.lifecycle.complete(f.actor,move.id,{reason:'Deliver'},f.now+12);
  const back=f.store.lifecycle.request(other,{deviceId:f.device.id,targetWorkspaceId:f.actor.workspaceId,targetLocationId:f.device.locationId,reason:'Return'},f.now+13);f.store.lifecycle.accept(f.actor,back.id,'Accept',f.now+14);f.store.lifecycle.complete(other,back.id,{reason:'Deliver'},f.now+15);
  f.db.prepare('UPDATE devices SET capabilities_json=?').run('["retry-upload","reprint"]');
  for(const type of ['retry-upload','reprint'] as const){
   const before=f.snapshot();assert.throws(()=>f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,type,randomUUID(),'Retry',f.now+40000,true),/ownership|custody/i);assert.equal(f.snapshot(),before);
   assert.deepEqual(failure(()=>f.store.telemetry.assertFulfillmentEligible(f.actor,f.orderId,type,f.now+40000,true)),failure(()=>f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,type,randomUUID(),'Retry',f.now+40000,true)));
  }
  assert.equal(f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'retry-upload',key,'Retry',f.now+40000,true).id,accepted.id);
 }finally{f.store.close();}
});

test('new remaining-copy retries reject unsupported and disabled devices without recording attempts',()=>{
 for(const state of ['unsupported','disabled']){const f=fixture();try{
  f.remaining();if(state==='disabled')f.db.prepare("UPDATE devices SET print_protocol=1,lifecycle_state='disabled'").run();
  const before=f.snapshot();assert.throws(()=>f.store.printJobs.retry(f.actor,f.orderId,randomUUID(),'Finish copies'),/protocol|support|disabled/i);assert.equal(f.snapshot(),before);
 }finally{f.store.close();}}
});

test('print plan rejects unavailable or changed custody while undeclared protocol remains allowed',()=>{
 for(const state of ['disabled','deleted','moved','custody']){const f=fixture();try{
  f.paid();
  if(state==='disabled')f.db.exec("UPDATE devices SET lifecycle_state='disabled'");
  if(state==='deleted')f.db.exec('UPDATE devices SET deleted_at=1');
  if(state==='moved')f.db.prepare('UPDATE devices SET location_id=?').run(f.store.devices.addLocation(f.actor,{name:'Moved'}).id);
  if(state==='custody')f.db.exec('UPDATE device_ownership_history SET end_at=1 WHERE end_at IS NULL');
  const before=f.snapshot();assert.throws(()=>f.store.printJobs.plan(f.actor,f.orderId,2,'Plan'),/disabled|available|moved|ownership/i);assert.equal(f.snapshot(),before);
  assert.deepEqual(failure(()=>f.store.printJobs.assertPlanEligible(f.actor,f.orderId)),failure(()=>f.store.printJobs.plan(f.actor,f.orderId,2,'Plan')));
 }finally{f.store.close();}}
});

test('fulfillment helper revalidates real-device credentials and current operator grants',()=>{
 const f=fixture('device');try{
  f.db.prepare('UPDATE devices SET capabilities_json=?').run('["retry-upload"]');
  assert.match(failure(()=>f.store.telemetry.assertFulfillmentEligible(f.actor,f.orderId,'retry-upload')).message,/credential/i);
  assert.deepEqual(failure(()=>f.store.telemetry.assertFulfillmentEligible(f.actor,f.orderId,'retry-upload')),failure(()=>f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'retry-upload',randomUUID(),'Retry')));
  f.store.devices.issueCredential(f.actor,f.device.id);const before=f.snapshot();f.store.telemetry.assertFulfillmentEligible(f.actor,f.orderId,'retry-upload');assert.equal(f.snapshot(),before);
  const viewer=f.store.createUser({email:'reader@test.io',passwordHash:'x',workspaceId:f.actor.workspaceId,role:'viewer'});
  assert.equal(failure(()=>f.store.telemetry.assertFulfillmentEligible(viewer,f.orderId,'retry-upload')).status,403);
 }finally{f.store.close();}
});

test('print plan and retry helpers are read-only and share execution rejection and replay semantics',()=>{
 const f=fixture();try{
  f.paid();const before=f.snapshot();assert.equal(typeof f.store.printJobs.assertPlanEligible,'function');f.store.printJobs.assertPlanEligible(f.actor,f.orderId);assert.equal(f.snapshot(),before);
  f.store.printJobs.plan(f.actor,f.orderId,2,'Plan');
  assert.deepEqual(failure(()=>f.store.printJobs.assertPlanEligible(f.actor,f.orderId)),failure(()=>f.store.printJobs.plan(f.actor,f.orderId,2,'Plan')));
  assert.deepEqual(failure(()=>f.store.printJobs.assertRetryEligible(f.actor,f.orderId)),failure(()=>f.store.printJobs.retry(f.actor,f.orderId,randomUUID(),'Retry')));
 }finally{f.store.close();}
 const g=fixture();try{
  g.remaining();g.db.prepare('UPDATE devices SET print_protocol=1').run();const before=g.snapshot();g.store.printJobs.assertRetryEligible(g.actor,g.orderId);assert.equal(g.snapshot(),before);
  const key=randomUUID(),accepted=g.store.printJobs.retry(g.actor,g.orderId,key,'Retry');g.db.prepare("UPDATE devices SET lifecycle_state='disabled'").run();
  assert.deepEqual(g.store.printJobs.retry(g.actor,g.orderId,key,'Retry'),accepted);
 }finally{g.store.close();}
});

test('fulfillment helper matches capability, simulation, credential, busy and ownership execution gates without writes',()=>{
 const f=fixture();try{
  assert.equal(typeof f.store.telemetry.assertFulfillmentEligible,'function');
  const parity=(simulation:boolean)=>{const before=f.snapshot();assert.deepEqual(failure(()=>f.store.telemetry.assertFulfillmentEligible(f.actor,f.orderId,'retry-upload',f.now,simulation)),failure(()=>f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'retry-upload',randomUUID(),'Retry',f.now,simulation)));assert.equal(f.snapshot(),before);};
  parity(false);parity(true);
  f.db.prepare('UPDATE devices SET capabilities_json=?').run('["retry-upload"]');
  const before=f.snapshot();f.store.telemetry.assertFulfillmentEligible(f.actor,f.orderId,'retry-upload',f.now,true);assert.equal(f.snapshot(),before);
  const key=randomUUID(),accepted=f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'retry-upload',key,'Retry',f.now,true);parity(true);
  assert.deepEqual(f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'retry-upload',key,'Retry',f.now,true),accepted);
  f.db.prepare('UPDATE devices SET location_id=?').run(f.store.devices.addLocation(f.actor,{name:'Moved'}).id);parity(true);
 }finally{f.store.close();}
});
