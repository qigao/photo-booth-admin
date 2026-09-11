import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import {PlatformStore} from '../src/store.js';
import {workflowActionEligibility,refundSafetyBlock} from '../src/order-action-eligibility.js';
import {orderNextStep} from '../src/order-next-step.js';

test('guidance offers only admitted actions and keeps assignment separate from refund authority',()=>{
 const store=new PlatformStore(':memory:');
 const owner=store.createUser({email:'guidance-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Guidance').id,role:'admin'});
 const reader=store.createUser({email:'guidance-reader@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'});
 const site=store.devices.addLocation(owner,{name:'Guidance site'}),device=store.devices.register(owner,{name:'Guidance booth',serial:'GUIDANCE',model:'Mini',locationId:site.id});
 store.memberships.setMember(owner,reader.id,'clerk',[site.id]);
 const id=randomUUID();store.orders.ingest(device,{orderId:id,transactionId:id,amountMinor:2000,currency:'CNY',paidAt:Date.now(),photoCount:0,photos:[]},'simulation',Date.now());
 const guidance=(actor:typeof owner)=>{
  const summary=store.workflows.summary(owner.workspaceId,id);
  const actions=workflowActionEligibility(store,actor,summary,false);
  return {actions,step:orderNextStep({summary,actorId:actor.id,actions,refundBlockedReason:null})};
 };
 try{
  assert.equal(guidance(owner).step.code,'payment_reconciliation');
  store.workflows.simulatePayment(owner,id,{requestKey:randomUUID()});
  assert.equal(guidance(owner).step.actionId,'print-plan');
  assert.equal(guidance(reader).step.actionId,null);
  assert.equal(guidance(reader).actions['print-plan'].allowed,false);
  assert.equal(guidance(owner).actions['retry-upload'].allowed,false);
  store.orderResponsibility.assign(owner,id,{assigneeId:reader.id,expectedRevision:0,requestKey:randomUUID(),reason:'Follow up'});
  const refund=store.workflows.requestRefund(owner,id,{requestKey:randomUUID(),amountMinor:500,reason:'Missing service'});
  assert.equal(guidance(owner).step.actionId,null);
  assert.equal(guidance(reader).actions[`approval-${refund.id}`].allowed,false);
  assert.equal(guidance(reader).step.actionId,null);
  const finance=store.createUser({email:'guidance-finance@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'viewer'});
  store.memberships.setMember(owner,finance.id,'finance',[site.id]);
  assert.equal(guidance(finance).step.actionId,null);
  store.memberships.addGrant(owner,finance.id,'refund_approver',[site.id]);
  assert.equal(guidance(finance).step.actionId,`approval-${refund.id}`);
  store.workflows.approveRefund(finance,refund.id,true,'Independent review');
  assert.equal(guidance(finance).step.code,'refund_processing');
  assert.equal(guidance(finance).step.actionId,null);
 }finally{store.close();}
});

test('pending legacy printing blocks completion guidance but retains independent review and rejection',()=>{
 const store=new PlatformStore(':memory:');
 const owner=store.createUser({email:'legacy-owner@test.com',passwordHash:'unused',workspaceId:store.createWorkspace('Legacy guidance').id,role:'admin'});
 const reviewer=store.createUser({email:'legacy-reviewer@test.com',passwordHash:'unused',workspaceId:owner.workspaceId,role:'admin'});
 const site=store.devices.addLocation(owner,{name:'Legacy site'}),device=store.devices.register(owner,{name:'Legacy booth',serial:'LEGACY-GUIDANCE',model:'Mini',locationId:site.id});
 const id=randomUUID(),now=Date.now();
 store.orders.ingest(device,{orderId:id,transactionId:id,amountMinor:2000,currency:'CNY',paidAt:now,photoCount:0,photos:[]},'simulation',now);
 try{
  store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim',config:'1',capabilities:['reprint']},now,'simulation');
  store.telemetry.fulfillmentCommand(owner,id,'reprint',randomUUID(),'Original legacy attempt',now,true);
  store.workflows.simulatePayment(owner,id,{requestKey:randomUUID()});
  const summary=store.workflows.summary(owner.workspaceId,id);
  assert.equal(summary.print,null);
  const block=refundSafetyBlock(store,reviewer,id);assert.match(block!,/Legacy print result/);
  assert.equal(orderNextStep({summary,actorId:reviewer.id,actions:workflowActionEligibility(store,reviewer,summary,true),refundBlockedReason:block}).code,'print_pending');
  const refund=store.workflows.requestRefund(owner,id,{requestKey:randomUUID(),amountMinor:500,reason:'Check incomplete print'});
  const pending=store.workflows.summary(owner.workspaceId,id),actions=workflowActionEligibility(store,reviewer,pending,true);
  assert.equal(actions[`approval-${refund.id}`].allowed,true,'review/rejection must remain available while processing is blocked');
  assert.equal(orderNextStep({summary:pending,actorId:reviewer.id,actions,refundBlockedReason:block}).code,'refund_print_blocked');
  assert.equal(store.workflows.approveRefund(reviewer,refund.id,false,'Reject after review').status,'rejected');
 }finally{store.close();}
});
