import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';

export function fixture() {
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Print shop');
 const actor=store.createUser({email:'print@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:location.id});
 const orderId=randomUUID(),base=Date.now();
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:base,photoCount:0,photos:[]},base,'simulation');
 return {store,actor,device,orderId,base};
}

test('exception classification stays current without loading consumable or timeline evidence',()=>{
 const f=fixture();
 try {
  const verify=(now:number)=>{
   const full=f.store.workflows.summary(f.actor.workspaceId,f.orderId,now);
   const db=f.store['db'],prepare=db.prepare.bind(db),queries:string[]=[];
   db.prepare=(sql:string)=>{queries.push(sql);return prepare(sql);};
   try {
    assert.deepEqual(f.store.workflows.exceptions(f.actor.workspaceId,f.orderId,now),full.exceptions);
    assert.ok(!queries.some(sql=>/supplies_history|payment_attempts|refund_events/.test(sql)), 'classification must not load detail evidence');
   } finally { db.prepare=prepare; }
   return full;
  };
  assert.deepEqual(verify(f.base).exceptions,['unconfirmed_payment']);
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()},f.base);
  assert.ok(verify(f.base).exceptions.includes('print_plan'));
  assert.ok(verify(f.base+120001).exceptions.includes('paid_no_photos'));
  f.store.printJobs.plan(f.actor,f.orderId,2,'Two copies');
  assert.ok(verify(f.base+120001).exceptions.includes('print_pending'));
  const attempt=f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.attempts[0]!;
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'fulfillment',orderId:f.orderId,operationId:attempt.id,stage:'print',status:'failed',sequence:2,occurredAt:f.base+100,message:'Paper jam',printedCopies:1,wastedCopies:1},f.base+100,'simulation');
  assert.ok(verify(f.base+200).exceptions.includes('print_partial'));
  f.store.workflows.requestRefund(f.actor,f.orderId,{requestKey:randomUUID(),amountMinor:1000,reason:'Partial print'});
  assert.equal(verify(f.base+300).print?.state,'refund_hold');
 } finally { f.store.close(); }
});

test('confirmed payment creates one durable job; missing print quantity never guesses from photo count',()=>{
 const f=fixture();try{
  const input={requestKey:randomUUID()};f.store.workflows.simulatePayment(f.actor,f.orderId,input);
  const first=f.store.workflows.summary(f.actor.workspaceId,f.orderId).print;
  assert.ok(first,'Payment confirmation must create a print job');
  assert.equal(first.expectedCopies,null);assert.equal(first.state,'awaiting_plan');
  f.store.workflows.simulatePayment(f.actor,f.orderId,input);
  assert.equal(f.store.workflows.summary(f.actor.workspaceId,f.orderId).print?.id,first.id);
 }finally{f.store.close();}
});

test('partial printing counts delivered and wasted copies once; retry prints only the outstanding copy',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});
  f.store.printJobs.plan(f.actor,f.orderId,2,'Two-copy package');
  const job=f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!;
  const attempt=job.attempts[0]!;
  const event={v:1 as const,id:randomUUID(),type:'fulfillment' as const,orderId:f.orderId,operationId:attempt.id,stage:'print' as const,status:'failed' as const,sequence:2,occurredAt:Date.now(),message:'Paper jam',printedCopies:1,wastedCopies:1};
  f.store.telemetry.ingest(f.device,event,Date.now(),'simulation');f.store.telemetry.ingest(f.device,event,Date.now(),'simulation');
  const partial=f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!;
  assert.equal(partial.state,'partial');assert.equal(partial.printedCopies,1);assert.equal(partial.wastedCopies,1);assert.equal(partial.remainingCopies,1);
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},f.base,'simulation');
  const key=randomUUID();f.store.printJobs.retry(f.actor,f.orderId,key,'Complete missing copy');f.store.printJobs.retry(f.actor,f.orderId,key,'Complete missing copy');
  const retried=f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!;
  assert.equal(retried.attempts.length,2);assert.equal(retried.attempts[1]!.copies,1);
 }finally{f.store.close();}
});

test('refund request cancels unsent print and blocks retry; payment never changes paper',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});f.store.printJobs.plan(f.actor,f.orderId,2,'Two copies');
  f.store.workflows.requestRefund(f.actor,f.orderId,{requestKey:randomUUID(),amountMinor:1000,reason:'Cancel'});
  const job=f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!;
  assert.equal(job.state,'refund_hold');assert.equal(job.attempts[0]!.state,'cancelled');
  assert.throws(()=>f.store.printJobs.retry(f.actor,f.orderId,randomUUID(),'Retry'),/refund/i);
 }finally{f.store.close();}
});

test('sent attempt is queried with its original ID after timeout and blocks refund execution',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});f.store.printJobs.plan(f.actor,f.orderId,2,'Two copies');
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},f.base,'simulation');
  const first=f.store.printJobs.commands(f.device,'simulation',f.base+100)[0]!;assert.ok(first);
  assert.equal(first.type,'print.execute');assert.equal(first.copies,2);
  assert.equal(f.store.printJobs.forwarded(f.device,'simulation',first,f.base+100),true);
  const later=f.store.printJobs.commands(f.device,'simulation',f.base+31001)[0]!;
  assert.equal(later.type,'print.query');assert.equal(later.id,first.id);
  assert.throws(()=>f.store.printJobs.retry(f.actor,f.orderId,randomUUID(),'Retry'),/pending|unknown/i);
  const r=f.store.workflows.requestRefund(f.actor,f.orderId,{requestKey:randomUUID(),amountMinor:1000,reason:'Print missing'});
  const approver=f.store.createUser({email:'approver@test.com',passwordHash:'test',workspaceId:f.actor.workspaceId,role:'admin'});
  f.store.workflows.approveRefund(approver,r.id,true,'Checked');
  assert.throws(()=>f.store.workflows.processSimulatedRefund(f.actor,r.id,'success'),/pending|unknown/i);
  assert.equal(f.store.printJobs.commands(f.device,'simulation',f.base+32001)[0]!.type,'print.query');
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'fulfillment',orderId:f.orderId,operationId:first.id,stage:'print',status:'failed',sequence:1,occurredAt:f.base+500,message:'Partial',printedCopies:1,wastedCopies:1},f.base+33000,'simulation');
  assert.equal(f.store.workflows.processSimulatedRefund(f.actor,r.id,'success').status,'succeeded');
  assert.equal(f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.printedCopies,1);
 }finally{f.store.close();}
});

test('exceptional early refunds require explicit approval and allow one post-refund compensation attempt',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});f.store.printJobs.plan(f.actor,f.orderId,2,'Two copies');
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},f.base,'simulation');
  const first=f.store.printJobs.commands(f.device,'simulation',f.base+100)[0]!;assert.ok(first);assert.equal(f.store.printJobs.forwarded(f.device,'simulation',first,f.base+100),true);
  const approver=f.store.createUser({email:'early-approver@print.test',passwordHash:'test',workspaceId:f.actor.workspaceId,role:'admin'});
  const refund=f.store.workflows.requestRefund(f.actor,f.orderId,{requestKey:randomUUID(),amountMinor:1000,reason:'Customer cannot wait',early:true});
  assert.equal(refund.earlyRefund,1);
  assert.throws(()=>f.store.workflows.approveRefund(approver,refund.id,true,'Reviewed'),/acknowledge|early/i);
  f.store.workflows.approveRefund(approver,refund.id,true,'Reviewed early print risk',{acceptEarly:true});
  assert.equal(f.store.workflows.processSimulatedRefund(f.actor,refund.id,'success').status,'succeeded');
  const attempt=f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.attempts[0]!;
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'fulfillment',orderId:f.orderId,operationId:attempt.id,stage:'print',status:'failed',sequence:1,occurredAt:f.base+200,message:'Paper jam',printedCopies:1,wastedCopies:1},f.base+200,'simulation');
  const compensation=f.store.printJobs.createCompensation(f.actor,f.orderId,refund.id,randomUUID(),'Customer still wants the missing copy',f.base+300);
  assert.equal(compensation.status,'queued');assert.equal(compensation.copies,1);
  assert.equal(f.store.printJobs.createCompensation(f.actor,f.orderId,refund.id,compensation.requestKey,'Customer still wants the missing copy',f.base+301).id,compensation.id);
  assert.equal(f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.attempts.length,2);
  const next=f.store.printJobs.commands(f.device,'simulation',f.base+302)[0]!;assert.equal(next.id,compensation.attemptId);assert.equal(next.copies,1);
  assert.equal(f.store.printJobs.forwarded(f.device,'simulation',next,f.base+302),true);
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'fulfillment',orderId:f.orderId,operationId:compensation.attemptId,stage:'print',status:'succeeded',sequence:1,occurredAt:f.base+400,message:'Compensation complete',printedCopies:1,wastedCopies:0},f.base+400,'simulation');
  assert.equal(f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.compensation?.status,'succeeded');
 }finally{f.store.close();}
});

test('exceptional early refund cannot be used when the print result is already safe',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});f.store.printJobs.plan(f.actor,f.orderId,1,'One copy');
  assert.throws(()=>f.store.workflows.requestRefund(f.actor,f.orderId,{requestKey:randomUUID(),amountMinor:1000,reason:'No risk',early:true}),/only available while print evidence is unresolved/i);
 }finally{f.store.close();}
});

test('delivery requires explicit capability, original owner, authorized actor and matching evidence source',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});f.store.printJobs.plan(f.actor,f.orderId,2,'Two copies');
  assert.deepEqual(f.store.printJobs.commands(f.device,'simulation'),[]);
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1});
  assert.deepEqual(f.store.printJobs.commands(f.device,'device'),[]);
  const viewer=f.store.createUser({email:'viewer@test.com',passwordHash:'test',workspaceId:f.actor.workspaceId,role:'viewer'});
  assert.throws(()=>f.store.printJobs.retry(viewer,f.orderId,randomUUID(),'Unauthorized'),/permission|denied|authorized/i);
  assert.equal(f.store.printJobs.commands(f.device,'simulation').length,1);
 }finally{f.store.close();}
});

test('a device returned to its previous shop cannot execute a previous ownership print',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});f.store.printJobs.plan(f.actor,f.orderId,2,'Package');
  const other=f.store.createUser({email:'other@print.test',passwordHash:'test',workspaceId:f.store.createWorkspace('Other').id,role:'admin'}),location=f.store.devices.addLocation(other,{name:'Other'}),now=Date.now()+100;
  const forward=f.store.lifecycle.request(f.actor,{deviceId:f.device.id,targetWorkspaceId:other.workspaceId,targetLocationId:location.id,reason:'Move'},now);f.store.lifecycle.accept(other,forward.id,'Accept',now+1);f.store.lifecycle.complete(f.actor,forward.id,{reason:'Done'},now+2);
  const back=f.store.lifecycle.request(other,{deviceId:f.device.id,targetWorkspaceId:f.actor.workspaceId,targetLocationId:f.device.locationId,reason:'Return'},now+3);f.store.lifecycle.accept(f.actor,back.id,'Accept',now+4);f.store.lifecycle.complete(other,back.id,{reason:'Done'},now+5);
  const returned=f.store.devices.get(f.actor.workspaceId,f.device.id)!;f.store.telemetry.ingest(returned,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},now+6,'simulation');
  assert.deepEqual(f.store.printJobs.commands(returned,'simulation',now+7),[]);
 }finally{f.store.close();}
});

test('managed receipt with incomplete quantities cannot silently assume zero waste',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});f.store.printJobs.plan(f.actor,f.orderId,2,'Package');
  const id=f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.attempts[0]!.id;
  assert.throws(()=>f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'fulfillment',orderId:f.orderId,operationId:id,stage:'print',status:'failed',sequence:2,occurredAt:Date.now(),message:'Jam',printedCopies:1},Date.now(),'simulation'),/quantities/i);
 }finally{f.store.close();}
});

test('revoked unsent job does not starve a later authorized order',()=>{
 const f=fixture();try{
  const manager=f.store.createUser({email:'manager@print.test',passwordHash:'test',workspaceId:f.actor.workspaceId,role:'viewer'});f.store.memberships.setMember(f.actor,manager.id,'manager',[f.device.locationId]);
  f.store.workflows.simulatePayment(manager,f.orderId,{requestKey:randomUUID()});f.store.printJobs.plan(manager,f.orderId,2,'Package');
  const second=randomUUID(),now=Date.now();f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'order',orderId:second,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:now,photoCount:0,photos:[]},now,'simulation');
  f.store.workflows.simulatePayment(f.actor,second,{requestKey:randomUUID()});f.store.printJobs.plan(f.actor,second,2,'Package');
  f.store.memberships.setMember(f.actor,manager.id,'viewer',[f.device.locationId]);f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1});
  assert.equal(f.store.printJobs.commands(f.device,'simulation')[0]?.orderId,second);
 }finally{f.store.close();}
});

test('legacy print is not duplicated by payment confirmation and pending result blocks refund processing',()=>{
 const f=fixture();try{
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',capabilities:['reprint']});
  f.store.telemetry.fulfillmentCommand(f.actor,f.orderId,'reprint',randomUUID(),'Legacy print',Date.now(),true);
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});
  assert.equal(f.store.printJobs.summary(f.actor.workspaceId,f.orderId),null);
  const r=f.store.workflows.requestRefund(f.actor,f.orderId,{requestKey:randomUUID(),amountMinor:1000,reason:'Missing'});
  assert.throws(()=>f.store.printJobs.assertLegacyReprintSafe(f.actor.workspaceId,f.orderId),/refund/i);
  assert.throws(()=>f.store.printJobs.assertRefundSafe(f.actor.workspaceId,f.orderId),/legacy|pending|unknown/i);
  assert.equal(r.status,'requested');
 }finally{f.store.close();}
});

test('confirming a historical order after a round-trip transfer cannot adopt the new custody',()=>{
 const f=fixture();try{
  const other=f.store.createUser({email:'late@print.test',passwordHash:'test',workspaceId:f.store.createWorkspace('Other').id,role:'admin'}),location=f.store.devices.addLocation(other,{name:'Other'}),now=Date.now()+100;
  const transfer=f.store.lifecycle.request(f.actor,{deviceId:f.device.id,targetWorkspaceId:other.workspaceId,targetLocationId:location.id,reason:'Move'},now);f.store.lifecycle.accept(other,transfer.id,'Accept',now+1);f.store.lifecycle.complete(f.actor,transfer.id,{reason:'Done'},now+2);
  const back=f.store.lifecycle.request(other,{deviceId:f.device.id,targetWorkspaceId:f.actor.workspaceId,targetLocationId:f.device.locationId,reason:'Return'},now+3);f.store.lifecycle.accept(f.actor,back.id,'Accept',now+4);f.store.lifecycle.complete(other,back.id,{reason:'Done'},now+5);
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()},now+6);assert.throws(()=>f.store.printJobs.plan(f.actor,f.orderId,2,'Original package',now+7),/ownership/i);
  const returned=f.store.devices.get(f.actor.workspaceId,f.device.id)!;f.store.telemetry.ingest(returned,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},now+8,'simulation');
  assert.deepEqual(f.store.printJobs.commands(returned,'simulation',now+9),[]);
 }finally{f.store.close();}
});

test('approved demo refunds remain discoverable independently of latest orders or daemon start time',()=>{
 const f=fixture();try{
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:randomUUID()});
  const r=f.store.workflows.requestRefund(f.actor,f.orderId,{requestKey:randomUUID(),amountMinor:1000,reason:'Missing'});
  const approver=f.store.createUser({email:'review-old@print.test',passwordHash:'test',workspaceId:f.actor.workspaceId,role:'admin'});f.store.workflows.approveRefund(approver,r.id,true,'Checked');
  assert.deepEqual(f.store.workflows.pendingSimulationRefunds(f.actor,[f.device.id]),[r.id]);
  assert.deepEqual(f.store.workflows.pendingSimulationRefunds(f.actor,[]),[]);
 }finally{f.store.close();}
});

test('confirmed payment uses the sold package snapshot to enqueue the initial quantity automatically',()=>{
 const f=fixture();try{
  f.store.configuration.setSimulationAuthorizer(()=>true);
  f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',configCapabilities:['config-apply']},Date.now(),'simulation');
  const draft=f.store.configuration.saveDraft(f.actor,{locationId:null,source:'simulation',reason:'Package',config:{currency:'CNY',packages:[{id:'three',name:'Three copies',priceMinor:2000,copies:3}],timezone:'Asia/Shanghai',weeklyHours:Array(7).fill(null),captureCountdownSeconds:3,printEnabled:true}});
  const published=f.store.configuration.publish(f.actor,draft.id,draft.revision,f.store.configuration.preview(f.actor,draft.id).expectedVersionId),dep=published.deployments[0]!;
  f.store.configuration.forward(f.device,'simulation',dep.id);
  const now=Date.now();f.store.configuration.receipt(f.device,{deploymentId:dep.id,versionId:published.version.id,expectedVersionId:dep.expectedVersionId,sequence:2,status:'applied',occurredAt:now},'simulation',now);
  const orderId=randomUUID();f.store.telemetry.ingest(f.device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:now,photoCount:0,photos:[],pricing:{versionId:published.version.id,packageId:'three'}},now,'simulation');
  const input={requestKey:randomUUID()};f.store.workflows.simulatePayment(f.actor,orderId,input);f.store.workflows.simulatePayment(f.actor,orderId,input);
  const job=f.store.printJobs.summary(f.actor.workspaceId,orderId)!;assert.equal(job.expectedCopies,3);assert.equal(job.attempts.length,1);assert.equal(job.attempts[0]!.copies,3);
 }finally{f.store.close();}
});
