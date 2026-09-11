import test from 'node:test';
import assert from 'node:assert/strict';
import type {WorkflowSummary} from '../src/order-workflows.js';
import type {PrintSummary} from '../src/print-jobs.js';
import {orderNextStep} from '../src/order-next-step.js';

const base=():WorkflowSummary=>({orderId:'order',deviceId:'device',deviceName:'Booth',locationId:'site',reportedAmountMinor:2000,confirmedAmountMinor:2000,remainingRefundableMinor:2000,currency:'CNY',paidAt:1,source:'simulation',photoCount:1,actualPhotoCount:1,receivedAt:1,channelPayments:[{provider:null,merchantId:null,providerReference:null,id:'payment',requestKey:'p',amountMinor:2000,currency:'CNY',actorId:'owner',status:'confirmed',source:'simulation',createdAt:1,updatedAt:1}],refunds:[],stages:[],exceptions:[],timeline:[],print:null});
const print=(state:string):PrintSummary=>({id:'job',ownershipId:1,workspaceId:'workspace',locationId:'site',deviceId:'device',orderId:'order',source:'simulation',actorId:'owner',expectedCopies:2,createdAt:1,attempts:[],state,printedCopies:1,wastedCopies:0,remainingCopies:1,refundHeld:false,consumables:[]});
const refund=(status:WorkflowSummary['refunds'][number]['status'],id='refund',createdAt=2):WorkflowSummary['refunds'][number]=>({provider:null,merchantId:null,providerReference:null,paymentIds:[],id,requestKey:id,requesterId:'requester',amountMinor:500,currency:'CNY',reason:'Missing print',status,approverId:null,approvalReason:null,processorSource:null,attempts:0,createdAt,updatedAt:createdAt});
const run=(summary:WorkflowSummary,actions:Record<string,{allowed:boolean;reason:string|null}>={},refundBlockedReason:string|null=null,actorId='reviewer')=>orderNextStep({summary,actions,refundBlockedReason,actorId});

test('recovery guidance requires matching trusted payment source before other actions',()=>{
 for(const mutate of [(s:WorkflowSummary)=>{s.channelPayments=[];},(s:WorkflowSummary)=>{s.channelPayments[0]!.source='channel';},(s:WorkflowSummary)=>{s.confirmedAmountMinor=1500;}]){
  const s=base();mutate(s);s.refunds=[refund('requested')];assert.equal(run(s,{'approval-refund':{allowed:true,reason:null}}).code,'payment_reconciliation');assert.equal(run(s).actionId,null);
 }
});
test('unsafe printing takes precedence over refund approval/processor guidance',()=>{
 for(const status of ['requested','approved','processing'] as const){const s=base();s.refunds=[refund(status)];const step=run(s,{'approval-refund':{allowed:true,reason:null}},'Original print result is unknown');assert.equal(step.code,'refund_print_blocked');assert.equal(step.actionId,null);assert.equal(step.blockedReason,'Original print result is unknown');}
});
test('refund review uses independent eligible actor and deterministic oldest request',()=>{
 const s=base();s.refunds=[refund('requested','later',3),refund('requested','first',2)];
 assert.equal(run(s,{'approval-first':{allowed:true,reason:null}}).actionId,'approval-first');
 assert.equal(run(s,{'approval-first':{allowed:true,reason:null}},null,'requester').actionId,null);
 assert.equal(run(s,{'approval-first':{allowed:false,reason:'No approval permission'}}).blockedReason,'No approval permission');
});
test('processing, failed and successful refunds cannot silently become completed service',()=>{
 for(const [status,code] of [['approved','refund_processing'],['processing','refund_processing'],['failed','refund_failed'],['succeeded','refund_completed']] as const){const s=base();s.refunds=[refund(status)];assert.equal(run(s).code,code);assert.equal(run(s).actionId,null);}
});
test('unknown printing never offers another print; plan and remaining actions require eligibility',()=>{
 for(const state of ['unknown','queued','sent','running']){const s=base();s.print=print(state);assert.equal(run(s,{'print-remaining':{allowed:true,reason:null}}).code,'print_pending');assert.equal(run(s).actionId,null);}
 for(const [state,action] of [['awaiting_plan','print-plan'],['partial','print-remaining'],['needs_print','print-remaining']] as const){const s=base();s.print=print(state);assert.equal(run(s,{[action]:{allowed:true,reason:null}}).actionId,action);assert.equal(run(s,{[action]:{allowed:false,reason:'Device does not support managed printing'}}).blockedReason,'Device does not support managed printing');}
});
test('failed stages and missing photos remain actionable evidence even without a managed job',()=>{
 for(const stage of ['capture','upload','print'] as const){const s=base();s.stages=[{id:'stage',operationId:'operation',stage,status:'failed',sequence:1,occurredAt:2,receivedAt:2,message:'Failed'}];const step=run(s);assert.notEqual(step.code,'no_recovery');assert.equal(step.actionId,null);}
 const s=base();s.exceptions=['paid_no_photos'];assert.equal(run(s,{'retry-upload':{allowed:true,reason:null}}).actionId,'retry-upload');
});
test('no pending recovery is reported only without unresolved exceptions or failure evidence',()=>{
 assert.equal(run(base()).code,'no_recovery');const s=base();s.exceptions=['stage_failed'];assert.equal(run(s).code,'investigate');
});

test('unknown or zero remaining counts never suggest another print even with an inconsistent eligibility map',()=>{
 for(const remaining of [null,0]){
  const s=base();s.print={...print('partial'),remainingCopies:remaining};
  assert.equal(run(s,{'print-remaining':{allowed:true,reason:null}}).actionId,null);
 }
});

test('legacy queued or running printing and unresolved legacy commands cannot appear complete',()=>{
 for(const status of ['queued','running'] as const){
  const s=base();s.stages=[{id:'legacy',operationId:'legacy-op',stage:'print',status,sequence:1,occurredAt:2,receivedAt:2,message:'Awaiting device'}];
  assert.equal(run(s).code,'print_pending');
 }
 assert.equal(orderNextStep({summary:base(),actorId:'owner',actions:{},refundBlockedReason:'Legacy print result is pending or unknown'}).code,'print_pending');
});
