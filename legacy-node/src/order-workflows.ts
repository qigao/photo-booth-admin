import { simulatedPaymentChannel, type PaymentProvider } from './simulated-payment-channel.js';
import type { PrintJobStore, PrintSummary } from './print-jobs.js';
import { randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { Permission } from './permissions.js';
import type { User } from './types.js';
import type { Device } from './devices/types.js';
import { RegistryError } from './devices/types.js';

type PaymentSource = 'simulation'|'channel'|'device_report';
type FulfillmentStage = 'capture'|'upload'|'print';
type FulfillmentStatus = 'queued'|'running'|'succeeded'|'failed';
type RefundStatus = 'requested'|'approved'|'rejected'|'processing'|'succeeded'|'failed';
export interface FulfillmentInput { id:string; orderId:string; operationId:string; stage:FulfillmentStage; status:FulfillmentStatus; sequence:number; occurredAt:number; message:string }
interface OrderRow { orderId:string; deviceId:string; deviceName:string; locationId:string; reportedAmountMinor:number; currency:string; paidAt:number; source:'device'|'simulation'; photoCount:number; actualPhotoCount:number; receivedAt:number }
interface PaymentRoute { provider:PaymentProvider|null; merchantId:string|null; providerReference:string|null }
interface PaymentRow extends PaymentRoute { id:string; requestKey:string; amountMinor:number; currency:string; actorId:string|null; status:'pending'|'confirmed'|'failed'; source:PaymentSource; createdAt:number; updatedAt:number }
interface RefundRow extends PaymentRoute { paymentIds:string[]; id:string; requestKey:string; requesterId:string; amountMinor:number; currency:string; reason:string; status:RefundStatus; approverId:string|null; approvalReason:string|null; processorSource:string|null; attempts:number; earlyRefund:number; createdAt:number; updatedAt:number }
interface StageRow { id:string; operationId:string; stage:FulfillmentStage; status:FulfillmentStatus; sequence:number; occurredAt:number; receivedAt:number; message:string }
export type WorkflowException = 'unconfirmed_payment'|'payment_mismatch'|'stage_failed'|'paid_no_photos'|'print_partial'|'print_unknown'|'print_pending'|'print_plan';
export interface TimelineItem { kind:'payment'|'refund'|'fulfillment'; id:string; status:string; at:number; source?:string; message?:string; actorId?:string; accepted?:number; sequence?:number }
export interface WorkflowSummary extends OrderRow { confirmedAmountMinor:number; remainingRefundableMinor:number; stages:StageRow[]; channelPayments:PaymentRow[]; refunds:RefundRow[]; exceptions:WorkflowException[]; timeline:TimelineItem[]; print:PrintSummary|null }

const orderColumns=`o.order_id orderId,o.device_id deviceId,o.device_name deviceName,o.location_id locationId,p.amount_minor reportedAmountMinor,p.currency,p.occurred_at paidAt,p.source,o.photo_count photoCount,json_array_length(o.photos_json) actualPhotoCount,o.received_at receivedAt`;
const orderJoins=`device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id`;
const routeColumns=`provider,merchant_id merchantId,provider_reference providerReference`;
const paymentColumns=`${routeColumns},id,request_key requestKey,amount_minor amountMinor,currency,actor_id actorId,status,source,created_at createdAt,updated_at updatedAt`;
const refundColumns=`${routeColumns},payment_ids_json paymentIds,id,request_key requestKey,requester_id requesterId,amount_minor amountMinor,currency,reason,status,approver_id approverId,approval_reason approvalReason,processor_source processorSource,attempt_count attempts,early_refund earlyRefund,created_at createdAt,updated_at updatedAt`;
const stageColumns=`id,operation_id operationId,stage,status,sequence,occurred_at occurredAt,received_at receivedAt,message`;
const terminal=(status:FulfillmentStatus)=>status==='succeeded'||status==='failed';
const textValue=(value:unknown,name:string,max:number)=>{if(typeof value!=='string'||!value.trim()||value.length>max)throw new RegistryError(422,`Invalid ${name}`);return value.trim();};
const money=(value:unknown)=>{if(!Number.isSafeInteger(value)||Number(value)<=0)throw new RegistryError(422,'Amount must be a positive integer');return Number(value);};
const sumMoney=<T>(rows:T[],value:(row:T)=>number)=>{let total=0;for(const row of rows){total+=value(row);if(!Number.isSafeInteger(total))throw new RegistryError(422,'Currency total exceeds the supported range');}return total;};

export class OrderWorkflowStore {
  constructor(private readonly db:DatabaseSync, private readonly authorize:(actor:User,permission:Permission,locationId?:string)=>void, private readonly audit:(actor:User,action:string,target:string,outcome:string)=>void, private readonly printJobs?:PrintJobStore) {}

  private transaction<T>(operation:()=>T):T { if(this.db.isTransaction)return operation();this.db.exec('BEGIN IMMEDIATE');try{const result=operation();this.db.exec('COMMIT');return result;}catch(error){this.db.exec('ROLLBACK');throw error;} }
  private order(workspaceId:string,orderId:string):OrderRow {
    const row=this.db.prepare(`SELECT ${orderColumns} FROM ${orderJoins} WHERE o.workspace_id=? AND o.order_id=?`).get(workspaceId,orderId) as unknown as OrderRow|undefined;
    if(!row)throw new RegistryError(404,'Order not found');return row;
  }
  private refund(workspaceId:string,id:string):RefundRow {
    const row=this.db.prepare(`SELECT ${refundColumns} FROM refund_requests WHERE workspace_id=? AND id=?`).get(workspaceId,id) as unknown as RefundRow|undefined;
    if(!row)throw new RegistryError(404,'Refund not found');return {...row,paymentIds:JSON.parse(row.paymentIds as unknown as string) as string[]};
  }
  private payments(workspaceId:string,orderId:string):PaymentRow[] { return this.db.prepare(`SELECT ${paymentColumns} FROM channel_payments WHERE workspace_id=? AND order_id=? ORDER BY created_at,id`).all(workspaceId,orderId) as unknown as PaymentRow[]; }
  private refunds(workspaceId:string,orderId:string):RefundRow[] { const rows=this.db.prepare(`SELECT ${refundColumns} FROM refund_requests WHERE workspace_id=? AND order_id=? ORDER BY created_at,id`).all(workspaceId,orderId) as unknown as RefundRow[]; return rows.map(row=>({...row,paymentIds:JSON.parse(row.paymentIds as unknown as string) as string[]})); }
  private stages(workspaceId:string,orderId:string):StageRow[] {
    const events=this.db.prepare(`SELECT ${stageColumns} FROM order_fulfillment_events WHERE workspace_id=? AND order_id=? AND accepted=1 ORDER BY sequence,id`).all(workspaceId,orderId) as unknown as StageRow[];
    const operations=new Map<string,StageRow>();
    for(const event of events){const current=operations.get(event.operationId);if(!current||(!terminal(current.status)&&event.sequence>current.sequence))operations.set(event.operationId,event);}
    const stages=new Map<FulfillmentStage,StageRow>();
    for(const event of operations.values()){const current=stages.get(event.stage);if(!current||event.occurredAt>current.occurredAt||(event.occurredAt===current.occurredAt&&event.operationId>current.operationId))stages.set(event.stage,event);}
    return [...stages.values()].sort((a,b)=>a.occurredAt-b.occurredAt||a.stage.localeCompare(b.stage));
  }
  exceptions(workspaceId:string,orderId:string,now=Date.now()):WorkflowException[] {
    return this.classify(this.order(workspaceId,orderId),this.payments(workspaceId,orderId),this.stages(workspaceId,orderId),this.printJobs?.status(workspaceId,orderId,now)??null,now);
  }
  private classify(order:OrderRow,channelPayments:PaymentRow[],stages:StageRow[],print:Omit<PrintSummary,'consumables'>|null,now:number):WorkflowException[] {
    const confirmedAmountMinor=sumMoney(channelPayments.filter(p=>p.status==='confirmed'),p=>p.amountMinor);
    const exceptions:WorkflowException[]=[];
    if(!confirmedAmountMinor)exceptions.push('unconfirmed_payment');else if(confirmedAmountMinor!==order.reportedAmountMinor)exceptions.push('payment_mismatch');
    if(stages.some(stage=>stage.status==='failed'))exceptions.push('stage_failed');
    const confirmedAt=channelPayments.filter(p=>p.status==='confirmed').reduce((latest,p)=>Math.max(latest,p.updatedAt),order.paidAt);
    if(confirmedAmountMinor>0&&order.actualPhotoCount===0&&now-confirmedAt>=120_000)exceptions.push('paid_no_photos');
    if(print){if(print.state==='partial')exceptions.push('print_partial');else if(print.state==='unknown')exceptions.push('print_unknown');else if(print.state==='awaiting_plan')exceptions.push('print_plan');else if(['queued','sent','running','needs_print'].includes(print.state)&&now-print.createdAt>=120000)exceptions.push('print_pending');}
    return exceptions;
  }
  summary(workspaceId:string,orderId:string,now=Date.now()):WorkflowSummary {
    const order=this.order(workspaceId,orderId),channelPayments=this.payments(workspaceId,orderId),refunds=this.refunds(workspaceId,orderId),stages=this.stages(workspaceId,orderId);
    const confirmedAmountMinor=sumMoney(channelPayments.filter(p=>p.status==='confirmed'),p=>p.amountMinor);
    const print=this.printJobs?.summary(workspaceId,orderId,now)??null;
    const exceptions=this.classify(order,channelPayments,stages,print,now);
    const paymentTimeline=this.db.prepare("SELECT id,status,created_at at,source,actor_id actorId FROM payment_attempts WHERE workspace_id=? AND order_id=?").all(workspaceId,orderId) as unknown as TimelineItem[];
    const refundTimeline=this.db.prepare("SELECT e.refund_id id,e.status,e.created_at at,'refund' source,e.reason message,e.actor_id actorId,e.id sequence FROM refund_events e JOIN refund_requests r ON r.id=e.refund_id WHERE r.workspace_id=? AND r.order_id=? ORDER BY e.id").all(workspaceId,orderId) as unknown as TimelineItem[];
    const fulfillmentTimeline=this.db.prepare("SELECT id,status,occurred_at at,stage source,message,accepted FROM order_fulfillment_events WHERE workspace_id=? AND order_id=?").all(workspaceId,orderId) as unknown as TimelineItem[];
    const timeline=[...paymentTimeline.map(item=>({...item,kind:'payment' as const})),...refundTimeline.map(item=>({...item,kind:'refund' as const})),...fulfillmentTimeline.map(item=>({...item,kind:'fulfillment' as const}))].sort((a,b)=>a.at-b.at||(a.sequence??0)-(b.sequence??0)||a.id.localeCompare(b.id));
    const remainingRefundableMinor=Math.max(0,confirmedAmountMinor-sumMoney(refunds.filter(r=>['requested','approved','processing','succeeded'].includes(r.status)),r=>r.amountMinor));
    return {...order,confirmedAmountMinor,remainingRefundableMinor,stages,channelPayments,refunds,exceptions,timeline,print};
  }
  simulatePayment(actor:User,orderId:string,input:{requestKey:unknown;amountMinor?:unknown;provider?:unknown},now=Date.now()):PaymentRow {
    return this.transaction(()=>{const order=this.order(actor.workspaceId,orderId);this.authorize(actor,'order.manage',order.locationId);const requestKey=textValue(input.requestKey,'request key',128),amount=money(input.amountMinor??order.reportedAmountMinor);
      const existing=this.db.prepare(`SELECT ${paymentColumns} FROM channel_payments WHERE workspace_id=? AND order_id=? AND request_key=?`).get(actor.workspaceId,orderId,requestKey) as unknown as PaymentRow|undefined;
      const route=simulatedPaymentChannel(actor.workspaceId,orderId,input.provider);
      if(existing){if(existing.amountMinor!==amount||existing.source!=='simulation'||existing.actorId!==actor.id||(input.provider!==undefined&&existing.provider!==route.provider))throw new RegistryError(409,'Conflicting payment request');return existing;}
      if(order.source!=='simulation')throw new RegistryError(409,'Payment simulation is limited to simulation orders');
      const previous=this.payments(actor.workspaceId,orderId);
      const selectedRoute=input.provider===undefined&&previous.length&&previous[0]!.provider ? simulatedPaymentChannel(actor.workspaceId,orderId,previous[0]!.provider) : route;
      if(previous.some(p=>p.provider!==selectedRoute.provider||p.merchantId!==selectedRoute.merchantId||p.source!=='simulation'))throw new RegistryError(409,'An order must use one payment channel and dealer merchant');
      const id=randomUUID();
      this.db.prepare("INSERT INTO payment_attempts(id,workspace_id,order_id,request_key,amount_minor,currency,actor_id,source,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?,'simulation','confirmed',?,?)").run(id,actor.workspaceId,orderId,requestKey,amount,order.currency,actor.id,now,now);
      this.db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,actor_id,source,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?,'simulation','confirmed',?,?)").run(id,actor.workspaceId,orderId,requestKey,amount,order.currency,actor.id,now,now);
      for(const table of ['payment_attempts','channel_payments'])this.db.prepare(`UPDATE ${table} SET provider=?,merchant_id=?,provider_reference=? WHERE id=? AND workspace_id=?`).run(selectedRoute.provider,selectedRoute.merchantId,`sim-payment:${selectedRoute.provider}:${id}`,id,actor.workspaceId);
      this.printJobs?.ensurePaidOrder(actor,orderId,now);this.audit(actor,'order.payment.simulated',id,'succeeded');return this.payments(actor.workspaceId,orderId).find(p=>p.id===id)!;});
  }
  requestRefund(actor:User,orderId:string,input:{requestKey:unknown;amountMinor:unknown;reason:unknown;early?:unknown},now=Date.now()):RefundRow {
    return this.transaction(()=>{const order=this.order(actor.workspaceId,orderId);this.authorize(actor,'refund.request',order.locationId);const requestKey=textValue(input.requestKey,'request key',128),amount=money(input.amountMinor),reason=textValue(input.reason,'reason',500),early=input.early===true;
      const existing=this.db.prepare(`SELECT ${refundColumns} FROM refund_requests WHERE workspace_id=? AND order_id=? AND request_key=?`).get(actor.workspaceId,orderId,requestKey) as unknown as RefundRow|undefined;
      if(existing){if(existing.amountMinor!==amount||existing.reason!==reason||existing.requesterId!==actor.id||existing.earlyRefund!==(early?1:0))throw new RegistryError(409,'Conflicting refund request');return this.refund(actor.workspaceId,existing.id);}
      const confirmed=sumMoney(this.payments(actor.workspaceId,orderId).filter(p=>p.status==='confirmed'),p=>p.amountMinor),reserved=sumMoney(this.refunds(actor.workspaceId,orderId).filter(r=>['requested','approved','processing','succeeded'].includes(r.status)),r=>r.amountMinor);
      if(amount>confirmed-reserved)throw new RegistryError(409,'Refund exceeds remaining confirmed payment');const id=randomUUID();
      if(early){const safety=this.printJobs?.refundSafetyReason(actor.workspaceId,orderId);if(!safety)throw new RegistryError(409,'Early refund is only available while print evidence is unresolved');}
      this.db.prepare("INSERT INTO refund_requests(id,workspace_id,order_id,request_key,requester_id,amount_minor,currency,reason,status,early_refund,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,'requested',?,?,?)").run(id,actor.workspaceId,orderId,requestKey,actor.id,amount,order.currency,reason,early?1:0,now,now);
      const payments=this.payments(actor.workspaceId,orderId).filter(p=>p.status==='confirmed');
      const first=payments[0]!;const common=payments.every(p=>p.provider===first.provider&&p.merchantId===first.merchantId&&p.source===first.source);
      this.db.prepare('UPDATE refund_requests SET provider=?,merchant_id=?,payment_ids_json=? WHERE id=?').run(common?first.provider:null,common?first.merchantId:null,JSON.stringify(payments.map(p=>p.id)),id);
      this.db.prepare("INSERT INTO refund_events(refund_id,status,actor_id,reason,created_at) VALUES (?,'requested',?,?,?)").run(id,actor.id,reason,now);this.printJobs?.holdForRefund(actor.workspaceId,orderId,now);this.audit(actor,early?'order.refund.early_requested':'order.refund.requested',id,'requested');return this.refund(actor.workspaceId,id);});
  }
  approveRefund(actor:User,refundId:string,approve:boolean,reasonInput:unknown,options?:{acceptEarly?:unknown}|number,now=Date.now()):RefundRow {
    const actualNow=typeof options==='number'?options:now,acceptEarly=typeof options==='object'&&options?.acceptEarly===true;
    return this.transaction(()=>{const refund=this.refund(actor.workspaceId,refundId),orderId=String(this.db.prepare('SELECT order_id FROM refund_requests WHERE id=? AND workspace_id=?').get(refundId,actor.workspaceId)!.order_id),order=this.order(actor.workspaceId,orderId);this.authorize(actor,'refund.approve',order.locationId);const reason=textValue(reasonInput,'approval reason',500);
      if(refund.requesterId===actor.id)throw new RegistryError(409,'Requester cannot approve their own refund');if(approve&&refund.earlyRefund&&!acceptEarly)throw new RegistryError(409,'Explicitly acknowledge the early-refund print risk');const status:RefundStatus=approve?'approved':'rejected';if(refund.status===status&&refund.approverId===actor.id&&refund.approvalReason===reason)return refund;if(refund.status!=='requested')throw new RegistryError(409,'Refund is no longer awaiting approval');
      this.db.prepare('UPDATE refund_requests SET status=?,approver_id=?,approval_reason=?,updated_at=? WHERE id=?').run(status,actor.id,reason,actualNow,refundId);this.db.prepare('INSERT INTO refund_events(refund_id,status,actor_id,reason,created_at) VALUES (?,?,?,?,?)').run(refundId,status,actor.id,reason,actualNow);this.audit(actor,`order.refund.${status}`,refundId,status);return this.refund(actor.workspaceId,refundId);});
  }
  processSimulatedRefund(actor:User,refundId:string,mode:'success'|'failure',now=Date.now()):RefundRow {
    if(mode!=='success'&&mode!=='failure')throw new RegistryError(422,'Choose a refund simulation result');return this.transaction(()=>{const refund=this.refund(actor.workspaceId,refundId),orderId=String(this.db.prepare('SELECT order_id FROM refund_requests WHERE id=? AND workspace_id=?').get(refundId,actor.workspaceId)!.order_id),order=this.order(actor.workspaceId,orderId);this.authorize(actor,'order.manage',order.locationId);
      if(refund.status!=='approved'&&refund.status!=='failed')throw new RegistryError(409,'Refund must be approved before processing');const payments=this.payments(actor.workspaceId,orderId).filter(p=>p.status==='confirmed');
      const originals=refund.paymentIds.length?payments.filter(p=>refund.paymentIds.includes(p.id)):payments;
      if(!originals.length||originals.some(p=>p.source!=='simulation')||sumMoney(originals,p=>p.amountMinor)<refund.amountMinor)throw new RegistryError(409,'Real refunds require a configured payment adapter');
      if((refund.paymentIds.length&&originals.length!==refund.paymentIds.length)||originals.some(p=>p.provider!==refund.provider||p.merchantId!==refund.merchantId))throw new RegistryError(409,'Refund payment route no longer matches original evidence');
      if(refund.provider&&refund.merchantId!==simulatedPaymentChannel(actor.workspaceId,orderId,refund.provider).merchantId)throw new RegistryError(409,'Refund merchant does not belong to dealer');
      if(!refund.earlyRefund)this.printJobs?.assertRefundSafe(actor.workspaceId,orderId);
      if(refund.status==='failed'){const confirmed=sumMoney(this.payments(actor.workspaceId,orderId).filter(p=>p.status==='confirmed'),p=>p.amountMinor),reserved=sumMoney(this.refunds(actor.workspaceId,orderId).filter(r=>r.id!==refund.id&&['requested','approved','processing','succeeded'].includes(r.status)),r=>r.amountMinor);if(refund.amountMinor>confirmed-reserved)throw new RegistryError(409,'Refund exceeds remaining confirmed payment');}
      if(refund.provider)this.db.prepare('UPDATE refund_requests SET provider_reference=COALESCE(provider_reference,?) WHERE id=? AND workspace_id=?').run(`sim-refund:${refund.provider}:${refund.id}`,refundId,actor.workspaceId);
      const status:RefundStatus=mode==='success'?'succeeded':'failed',attempt=refund.attempts+1;this.db.prepare("UPDATE refund_requests SET status='processing',processor_source='simulation',attempt_count=?,updated_at=? WHERE id=?").run(attempt,now,refundId);this.db.prepare("INSERT INTO refund_events(refund_id,status,actor_id,reason,created_at) VALUES (?,'processing',?,'simulation',?)").run(refundId,actor.id,now);this.db.prepare('UPDATE refund_requests SET status=?,updated_at=? WHERE id=?').run(status,now,refundId);this.db.prepare('INSERT INTO refund_events(refund_id,status,actor_id,reason,created_at) VALUES (?,?,?,?,?)').run(refundId,status,actor.id,mode,now);this.audit(actor,`order.refund.${status}`,refundId,status);return this.refund(actor.workspaceId,refundId);});
  }
  pendingSimulationRefunds(actor:User,deviceIds:readonly string[]):string[] {
    if(!deviceIds.length)return [];
    const rows=this.db.prepare("SELECT r.id,o.location_id,o.device_id FROM refund_requests r JOIN device_orders o ON o.workspace_id=r.workspace_id AND o.order_id=r.order_id JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id WHERE r.workspace_id=? AND r.status='approved' AND p.source='simulation' AND o.device_id IN (SELECT value FROM json_each(?)) ORDER BY r.created_at,r.id LIMIT 500").all(actor.workspaceId,JSON.stringify(deviceIds));
    return rows.filter(row=>{try{this.authorize(actor,'order.manage',String(row.location_id));this.authorize(actor,'device.simulate',String(row.location_id));return true;}catch{return false;}}).map(row=>String(row.id));
  }
  ingestFulfillment(device:Pick<Device,'id'|'workspaceId'>,input:FulfillmentInput,now=Date.now()):boolean {
    for(const value of [input.id,input.orderId,input.operationId])textValue(value,'fulfillment identifier',128);textValue(input.message,'fulfillment message',1000);
    if(!['capture','upload','print'].includes(input.stage)||!['queued','running','succeeded','failed'].includes(input.status)||!Number.isSafeInteger(input.sequence)||input.sequence<0||!Number.isSafeInteger(input.occurredAt)||input.occurredAt<0||input.occurredAt>now+300_000)throw new RegistryError(422,'Invalid fulfillment event');
    const order=this.db.prepare('SELECT device_id FROM device_orders WHERE workspace_id=? AND order_id=?').get(device.workspaceId,input.orderId);if(!order)throw new RegistryError(409,'Order must be replayed before fulfillment');if(input.stage==='print'&&this.printJobs?.status(device.workspaceId,input.orderId)){if(!this.printJobs.acceptsReceipt(device,input.orderId,input.operationId))throw new RegistryError(403,'Print receipt target scope mismatch');}else if(order.device_id!==device.id)throw new RegistryError(403,'Fulfillment device does not own order');
    const duplicate=this.db.prepare(`SELECT workspace_id workspaceId,device_id deviceId,order_id orderId,operation_id operationId,stage,status,sequence,occurred_at occurredAt,message FROM order_fulfillment_events WHERE id=?`).get(input.id) as Record<string,unknown>|undefined;if(duplicate){if(duplicate.workspaceId!==device.workspaceId||duplicate.deviceId!==device.id||duplicate.orderId!==input.orderId||duplicate.operationId!==input.operationId||duplicate.stage!==input.stage||duplicate.status!==input.status||duplicate.sequence!==input.sequence||duplicate.occurredAt!==input.occurredAt||duplicate.message!==input.message)throw new RegistryError(409,'Conflicting fulfillment event');return false;}
    const operation=this.db.prepare('SELECT stage FROM order_fulfillment_events WHERE workspace_id=? AND order_id=? AND operation_id=? LIMIT 1').get(device.workspaceId,input.orderId,input.operationId);if(operation&&operation.stage!==input.stage)throw new RegistryError(409,'Fulfillment operation stage cannot change');
    const sameSequence=this.db.prepare('SELECT 1 FROM order_fulfillment_events WHERE workspace_id=? AND order_id=? AND operation_id=? AND sequence=?').get(device.workspaceId,input.orderId,input.operationId,input.sequence);if(sameSequence)throw new RegistryError(409,'Conflicting fulfillment sequence');
    const current=this.db.prepare('SELECT status,sequence FROM order_fulfillment_events WHERE workspace_id=? AND order_id=? AND operation_id=? AND accepted=1 ORDER BY sequence DESC,id DESC LIMIT 1').get(device.workspaceId,input.orderId,input.operationId),accepted=!current||(!terminal(current.status as FulfillmentStatus)&&input.sequence>Number(current.sequence));
    this.db.prepare('INSERT INTO order_fulfillment_events(id,workspace_id,order_id,device_id,operation_id,stage,status,sequence,occurred_at,received_at,message,accepted) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)').run(input.id,device.workspaceId,input.orderId,device.id,input.operationId,input.stage,input.status,input.sequence,input.occurredAt,now,input.message,Number(accepted));
    return accepted;
  }
  list(workspaceId:string,input:Record<string,unknown>,locationIds:readonly string[]|null,now=Date.now()) {
    const pageText=input.page??'1';if(typeof pageText!=='string'||!/^[1-9][0-9]{0,5}$/.test(pageText))throw new RegistryError(422,'Invalid exception page');const page=Number(pageText),type=input.type===undefined?'':String(input.type),locationId=input.locationId===undefined?'':String(input.locationId),deviceId=input.deviceId===undefined?'':String(input.deviceId),source=input.source===undefined?'':String(input.source);
    if(type&&!['unconfirmed_payment','payment_mismatch','stage_failed','paid_no_photos','print_partial','print_unknown','print_pending','print_plan'].includes(type))throw new RegistryError(422,'Invalid exception type');if(source&&!['simulation','channel','device_report'].includes(source))throw new RegistryError(422,'Invalid evidence source');
    const from=input.from===undefined?0:Number(input.from),to=input.to===undefined?now:Number(input.to);if(!Number.isSafeInteger(from)||!Number.isSafeInteger(to)||from<0||to<from)throw new RegistryError(422,'Invalid exception period');
    const locations=locationIds===null?null:JSON.stringify(locationIds),orders=this.db.prepare(`SELECT ${orderColumns} FROM ${orderJoins} WHERE o.workspace_id=? AND (? IS NULL OR o.location_id IN (SELECT value FROM json_each(?))) AND p.occurred_at>=? AND p.occurred_at<=? ORDER BY p.occurred_at DESC,o.order_id`).all(workspaceId,locations,locations,from,to) as unknown as OrderRow[];
    const rows:{type:WorkflowException;order:WorkflowSummary;orderId:string;deviceId:string;deviceName:string;locationId:string;source:PaymentSource;reportedAmountMinor:number;confirmedAmountMinor:number;currency:string;paidAt:number}[]=[];
    for(const order of orders){if(locationId&&order.locationId!==locationId||deviceId&&order.deviceId!==deviceId)continue;const summary=this.summary(workspaceId,order.orderId,now);for(const exception of summary.exceptions){const evidenceSource:PaymentSource=order.source==='simulation'?'simulation':summary.channelPayments.find(p=>p.status==='confirmed')?.source??'device_report';if(type&&exception!==type||source&&evidenceSource!==source)continue;rows.push({type:exception,order:summary,orderId:order.orderId,deviceId:order.deviceId,deviceName:order.deviceName,locationId:order.locationId,source:evidenceSource,reportedAmountMinor:order.reportedAmountMinor,confirmedAmountMinor:summary.confirmedAmountMinor,currency:order.currency,paidAt:order.paidAt});}}
    const total=rows.length,pages=Math.max(1,Math.ceil(total/50));if(page>pages)throw new RegistryError(422,'Exception page out of range');return {rows:rows.slice((page-1)*50,page*50),total,page,pages};
  }
  selectors(workspaceId:string,locationIds:readonly string[]|null) { const locations=locationIds===null?null:JSON.stringify(locationIds),where=`o.workspace_id=? AND (? IS NULL OR o.location_id IN (SELECT value FROM json_each(?)))`,plain=(rows:Record<string,unknown>[])=>rows.map(row=>({id:String(row.id),name:String(row.name)}));return {locations:plain(this.db.prepare(`SELECT DISTINCT l.id,l.name FROM device_orders o JOIN locations l ON l.workspace_id=o.workspace_id AND l.id=o.location_id WHERE ${where} ORDER BY l.name,l.id`).all(workspaceId,locations,locations)),devices:plain(this.db.prepare(`SELECT id,name FROM (SELECT o.device_id AS id,o.device_name AS name,ROW_NUMBER() OVER (PARTITION BY o.device_id ORDER BY o.received_at DESC,o.order_id DESC) AS position FROM device_orders o WHERE ${where}) WHERE position=1 ORDER BY name,id`).all(workspaceId,locations,locations))}; }
}
