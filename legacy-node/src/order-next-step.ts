import type {WorkflowSummary} from './order-workflows.js';

export interface ActionEligibility {allowed:boolean;reason:string|null}
export type OrderActionEligibility = Record<string,ActionEligibility>;
export interface OrderNextStep {code:string;message:string;actionId:string|null;blockedReason:string|null}

/** Describes recorded evidence. This function never grants access or issues recovery commands. */
export function orderNextStep(input:{summary:WorkflowSummary;actorId:string;actions:OrderActionEligibility;refundBlockedReason:string|null}):OrderNextStep {
 const {summary:s,actions,actorId,refundBlockedReason}=input;
 const step=(code:string,message:string,actionId:string|null=null,blockedReason:string|null=null):OrderNextStep=>{
  if(actionId){const eligibility=actions[actionId];return {code,message,actionId:eligibility?.allowed?actionId:null,blockedReason:eligibility?.allowed?null:eligibility?.reason??'This recovery action is not available to this account.'};}
  return {code,message,actionId:null,blockedReason};
 };
 const payments=s.channelPayments.filter(p=>p.status==='confirmed'),source=s.source==='simulation'?'simulation':'channel';
 if(payments.length!==1||payments[0]!.source!==source||payments[0]!.currency!==s.currency||payments[0]!.amountMinor!==s.reportedAmountMinor||s.confirmedAmountMinor!==s.reportedAmountMinor||s.confirmedAmountMinor<=0)
  return step('payment_reconciliation','Reconcile payment evidence before recovery. A device report does not confirm channel receipt.');
 const refunds=[...s.refunds].sort((a,b)=>a.createdAt-b.createdAt||a.id.localeCompare(b.id));
 if(refundBlockedReason&&refunds.some(r=>['requested','approved','processing'].includes(r.status)))return step('refund_print_blocked','Reconcile the original print attempt before progressing the refund.',null,refundBlockedReason);
 const requested=refunds.find(r=>r.status==='requested');
 if(requested)return requested.requesterId===actorId?step('refund_review','Wait for another authorized member to review the refund.',null,'Requesters cannot approve their own refunds.'):step('refund_review','Review the refund request independently.',`approval-${requested.id}`);
 if(refunds.some(r=>['approved','processing'].includes(r.status)))return step('refund_processing','Await the refund processor result. Approval does not confirm that money was returned.');
 if(refunds.some(r=>r.status==='failed'))return step('refund_failed','Investigate the failed refund and reconcile processor evidence before retrying.');
 if(refunds.some(r=>r.status==='succeeded'))return step('refund_completed','A successful refund is recorded. Printing remains on refund hold.');
 const job=s.print;
 if(!job&&(refundBlockedReason||s.stages.some(stage=>stage.stage==='print'&&['queued','running'].includes(stage.status))))return step('print_pending','Await or query the original print attempt; do not issue another print while its result is unresolved.',null,refundBlockedReason);
 if(job&&['unknown','queued','sent','running'].includes(job.state))return step('print_pending','Await or query the original print attempt; do not issue another print while its result is unresolved.');
 if(job?.state==='awaiting_plan')return step('print_plan','Record the purchased print quantity.','print-plan');
 if(job&&['partial','needs_print'].includes(job.state)){
  if(job.remainingCopies===null||job.remainingCopies<=0)return step('investigate','Reconcile the print quantity evidence before further recovery.');
  return step('print_remaining','Print only the confirmed remaining copies.','print-remaining');
 }
 if(s.stages.some(stage=>stage.stage==='upload'&&stage.status==='failed')||s.exceptions.includes('paid_no_photos'))return step('upload_recovery','Investigate missing photos or retry the failed upload.','retry-upload');
 if(s.stages.some(stage=>stage.status==='failed')||s.exceptions.length||job&&['payment_issue','refund_hold'].includes(job.state))return step('investigate','Investigate the unresolved failure and reconcile the recorded evidence before further recovery.');
 return step('no_recovery','No pending recovery step is indicated by the recorded evidence.');
}
