import type {PlatformStore} from './store.js';
import type {User} from './types.js';
import type {WorkflowSummary} from './order-workflows.js';
import type {ActionEligibility, OrderActionEligibility} from './order-next-step.js';
import {RegistryError} from './devices/types.js';

function check(operation:()=>void):ActionEligibility {
  try { operation(); return {allowed:true,reason:null}; }
  catch(error) {
    if(error instanceof RegistryError)return {allowed:false,reason:error.message};
    throw error;
  }
}

export function refundSafetyBlock(store:PlatformStore,actor:User,orderId:string):string|null {
  store.orders.get(actor.workspaceId,orderId,store.scope(actor,'order.read'));
  return check(()=>store.printJobs.assertRefundSafe(actor.workspaceId,orderId)).reason;
}

/** Read-only preview. Mutations recheck eligibility in their own transaction. */
export function workflowActionEligibility(store:PlatformStore,actor:User,summary:WorkflowSummary,simulationRunning:boolean,now=Date.now()):OrderActionEligibility {
  const id=summary.orderId;
  store.orders.get(actor.workspaceId,id,store.scope(actor,'order.read'));
  const actions:OrderActionEligibility={
    'print-plan':check(()=>store.printJobs.assertPlanEligible(actor,id)),
    'print-remaining':check(()=>store.printJobs.assertRetryEligible(actor,id,now)),
    'retry-upload':check(()=>store.telemetry.assertFulfillmentEligible(actor,id,'retry-upload',now,simulationRunning)),
    reprint:check(()=>store.telemetry.assertFulfillmentEligible(actor,id,'reprint',now,simulationRunning)),
    'request-refund':check(()=>{
      store.authorize(actor,'refund.request',summary.locationId);
      if(summary.remainingRefundableMinor<=0)throw new RegistryError(409,'No confirmed balance remains refundable');
    }),
    'request-early-refund':check(()=>{
      store.authorize(actor,'refund.request',summary.locationId);
      if(summary.remainingRefundableMinor<=0)throw new RegistryError(409,'No confirmed balance remains refundable');
      if(!refundSafetyBlock(store,actor,id))throw new RegistryError(409,'Early refund is only available while print evidence is unresolved');
    }),
  };
  for(const refund of summary.refunds) actions[`approval-${refund.id}`]=check(()=>{
    store.authorize(actor,'refund.approve',summary.locationId);
    if(refund.requesterId===actor.id)throw new RegistryError(409,'Requester cannot approve their own refund');
    if(refund.status!=='requested')throw new RegistryError(409,'Refund is no longer awaiting approval');
  });
  for(const refund of summary.refunds) if(refund.earlyRefund===1&&refund.status==='succeeded') actions[`compensation-${refund.id}`]=check(()=>store.printJobs.assertCompensationEligible(actor,id,refund.id));
  return actions;
}
