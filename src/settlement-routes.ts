import { randomUUID } from 'node:crypto';
import type { Express, Request, Response } from 'express';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

const localDate=(at:number)=>new Date(at+8*3_600_000).toISOString().slice(0,10);
const csvCell=(value:unknown)=>typeof value==='number'&&Number.isFinite(value)?String(value):'"'+String(value??'').replace(/^[=+@\-\t\r]/,"'$&").replaceAll('"','""')+'"';

export function installSettlementRoutes(app:Express,store:PlatformStore):void {
  const filtersFor=(req:Request)=>{
    const filters={from:localDate(Date.now()-29*86400000),to:localDate(Date.now()),currency:'CNY',source:'channel',...req.query};
    if(typeof filters.source!=='string'||!['channel','simulation'].includes(filters.source))throw new RegistryError(422,'Choose channel evidence or simulation');
    if(typeof filters.currency!=='string'||!['CNY','USD','EUR'].includes(filters.currency))throw new RegistryError(422,'Choose a supported currency');
    return filters;
  };
  const render=(req:Request,res:Response,selectedId?:string,error:string|null=null,caseId?:string)=>{
    const actor=currentUser(res),scope=store.scope(actor,'settlement.read'),filters=filtersFor(req);
    const selected=selectedId&&!caseId&&typeof req.query.case!=='string'?store.settlements.bill(actor.workspaceId,selectedId,scope):null;
    const selectedCase=caseId||typeof req.query.case==='string'?store.settlements.cases.get(actor.workspaceId,caseId||String(req.query.case),scope):null;
    if(selectedCase){filters.source=selectedCase.source;filters.currency=selectedCase.currency;}
    if(selected){filters.source=selected.source;filters.currency=selected.currency;filters.from=localDate(selected.from);filters.to=localDate(selected.to-1);}
    let report:ReturnType<typeof store.settlements.report>&{unavailable?:boolean};
    try {report=store.settlements.report(actor.workspaceId,filters,scope);}
    catch(error){if(!(error instanceof RegistryError)||error.status!==409)throw error;report={rows:[],note:'Totals cannot be calculated: '+error.message,unavailable:true};}
    const cases=store.settlements.cases.list(actor.workspaceId,scope,filters),casePage=Number(req.query.casePage??1),casePages=Math.max(1,Math.ceil(cases.length/50));
    if(!Number.isSafeInteger(casePage)||casePage<1||casePage>casePages)throw new RegistryError(422,'Invalid case page');
    res.render('settlements/page',{
      filters, selected, error, requestKey:randomUUID(), adjustments:selectedId?store.settlements.adjustments(actor.workspaceId,selectedId,scope):[],
      locations:store.devices.locations(actor.workspaceId,scope),
      rules:store.settlements.rules(actor.workspaceId,scope),
      result:store.settlements.list(actor.workspaceId,filters,scope),
      report,
      reconciliation:store.settlements.reconciliation(actor.workspaceId,filters,scope),
      cases,casePage,casePages,caseRows:cases.slice((casePage-1)*50,casePage*50).map(c=>store.settlements.cases.get(actor.workspaceId,c.id,scope)),selectedCase,
      caseActorLabel:(id:string|undefined)=>{if(!id)return 'Unassigned';const participant=store.user(id);return participant?.workspaceId===actor.workspaceId?participant.email:id;},
      billCases:selected?store.settlements.billCases(selected):[],
      billEvidenceGaps:selected?store.settlements.billEvidenceGaps(selected):[],
      billDifferences:selected?store.settlements.reconciliation(actor.workspaceId,{locationId:selected.locationId,source:selected.source,currency:selected.currency,from:selected.from,to:selected.to},scope).rows:[],
    });
  };
  app.post(['/settlement-cases','/settlement-cases/:id/:action'],requirePermission(store,'settlement.review'),(req,res,next)=>{
    const actor=currentUser(res);let caseId=req.params.id?String(req.params.id):undefined;
    try{
      if(caseId){
        store.settlements.cases.get(actor.workspaceId,caseId,store.scope(actor,'settlement.review'));
        store.settlements.cases.change(actor,caseId,String(req.params.action),{...req.body,revision:Number(req.body.revision)});
      }else caseId=store.settlements.cases.open(actor,req.body).id;
      res.redirect(303,'/settlements?case='+encodeURIComponent(caseId));
    }catch(error){
      if(error instanceof RegistryError&&[409,422].includes(error.status)){res.status(error.status);try{render(req,res,undefined,error.message,caseId);}catch(renderError){next(renderError);}}
      else if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);
    }
  });
  app.get('/settlements/:id/export.csv',requirePermission(store,'settlement.export'),(req,res,next)=>{
    try {
      const actor=currentUser(res),bill=store.settlements.bill(actor.workspaceId,String(req.params.id),store.scope(actor,'settlement.export'));
      store.recordAudit(actor,'settlement.exported',bill.id,'succeeded');
      const rows:unknown[][]=[['Bill',bill.id],['Status',bill.status],['Source',bill.source],['Currency',bill.currency],['From',new Date(bill.from).toISOString()],['To (exclusive)',new Date(bill.to).toISOString()],
        ['Gross minor units',bill.totals.grossMinor],['Refund minor units',bill.totals.refundMinor],['Net minor units',bill.totals.netMinor],['Fees minor units',bill.totals.feesMinor],['Due minor units',bill.totals.dueMinor],
        ['Payment reference',bill.payment?.reference],['Payment direction',bill.payment?.direction],['Payment reason',bill.payment?.reason],['Payment recorded by',bill.payment?.actorId],['Payment recorded at',bill.payment?new Date(bill.payment.at).toISOString():''],
        ['Receipt amount minor units',bill.payment?.amountMinor],['Receipt currency',bill.payment?.currency],['Received at',bill.payment?.receivedAt===undefined?'':new Date(bill.payment.receivedAt).toISOString()],
        ['Verified by',bill.payment?.verifiedBy],['Verified at',bill.payment?.verifiedAt===undefined?'':new Date(bill.payment.verifiedAt).toISOString()],['Verification reason',bill.payment?.verificationReason],
        ['Receipt verification',bill.payment?.verifiedBy?'Independently verified':bill.payment?.rejectedBy?'Rejected':bill.status==='payable'?'Pending':'Historical record without independent verification'],
        [],['Receipt evidence history'],['Reference','Amount minor units','Currency','Received at','Recorded by','Recorded at','Rejected by','Rejected at','Rejection reason']];
      for(const receipt of [...(bill.payment?.history??[]),...(bill.payment?[bill.payment]:[])])rows.push([receipt.reference,receipt.amountMinor,receipt.currency,receipt.receivedAt,receipt.actorId,receipt.at,receipt.rejectedBy,receipt.rejectedAt,receipt.rejectionReason]);
      rows.push([],['Evidence snapshot']);
      const columns=['id','orderId','source','evidenceId','kind','amountMinor','currency','occurredAt','originalPaymentId','cumulativeRefundBeforeMinor','referenceBillId','reason','actorId','rule','feeMinor','platformMinor','dueMinor'] as const;
      const entryRow=(entry:Record<string,unknown>)=>columns.map(column=>typeof entry[column]==='object'?JSON.stringify(entry[column]):entry[column]??'');
      rows.push([...columns]);
      for(const entry of bill.entries)rows.push(entryRow(entry as unknown as Record<string,unknown>));
      const adjustments=store.settlements.adjustments(actor.workspaceId,bill.id,store.scope(actor,'settlement.export'));
      if(adjustments.length){rows.push([],['Subsequent adjustments (original bill unchanged)'],[...columns]);for(const entry of adjustments)rows.push(entryRow(entry as unknown as Record<string,unknown>));}
      res.attachment(`settlement-${bill.id}.csv`).type('text/csv').send('\uFEFF'+rows.map(row=>row.map(csvCell).join(',')).join('\r\n'));
    } catch(error){if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);}
  });
  app.get(['/settlements','/settlements/:id'],requirePermission(store,'settlement.read'),(req,res,next)=>{
    try {render(req,res,req.params.id?String(req.params.id):undefined);}
    catch(error){if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);}
  });
  app.post(['/settlements/rules','/settlements/sync','/settlements/bills','/settlements/:id/:action'],requirePermission(store,'settlement.review'),(req,res,next)=>{
    let selectedId:string|undefined;
    try {
      const actor=currentUser(res);
      if(req.path==='/settlements/rules') {
        const raw=req.body.effectiveAt;
        const effectiveAt=typeof raw==='string'&&/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(raw)?Date.parse(raw+':00+08:00'):Number(raw);
        store.settlements.addRule(actor,{...req.body,effectiveAt,feeBps:Number(req.body.feeBps),fixedFeeMinor:Number(req.body.fixedFeeMinor),platformBps:Number(req.body.platformBps)});
      } else if(req.path==='/settlements/sync') store.settlements.sync(actor,req.body.locationId);
      else if(req.path==='/settlements/bills') selectedId=store.settlements.createBill(actor,req.body).id;
      else {
        selectedId=String(req.params.id);
        store.settlements.bill(actor.workspaceId,selectedId,store.scope(actor,'settlement.review'));
        switch(req.params.action) {
          case 'refresh':store.settlements.refreshBill(actor,selectedId);break;
          case 'review':store.settlements.reviewBill(actor,selectedId);break;
          case 'payable':store.settlements.makePayable(actor,selectedId);break;
          case 'payment': {
            const raw=req.body.receivedAt;
            const receivedAt=typeof raw==='string'&&/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(raw)?Date.parse(raw+':00+08:00'):typeof raw==='string'&&/^\d+$/.test(raw)?Number(raw):NaN;
            if(typeof raw==='string'&&raw.includes('T')&&(!Number.isFinite(receivedAt)||new Date(receivedAt+28800000).toISOString().slice(0,16)!==raw))throw new RegistryError(422,'Invalid receipt date');
            const amountMinor=typeof req.body.amountMinor==='string'&&/^\d+$/.test(req.body.amountMinor)?Number(req.body.amountMinor):NaN;
            store.settlements.recordPayment(actor,selectedId,{...req.body,amountMinor,receivedAt});break;
          }
          case 'verify':store.settlements.verifyPayment(actor,selectedId,req.body);break;
          case 'reject':store.settlements.rejectPayment(actor,selectedId,req.body);break;
          case 'adjust':store.settlements.addAdjustment(actor,selectedId,{...req.body,amountMinor:Number(req.body.amountMinor)});break;
          default:throw new RegistryError(404,'Settlement action not found');
        }
      }
      res.redirect(303,selectedId?`/settlements/${encodeURIComponent(selectedId)}`:'/settlements');
    } catch(error) {
      if(error instanceof RegistryError && [409,422].includes(error.status)) {
        res.status(error.status);
        try {render(req,res,selectedId,error.message);}catch(renderError){next(renderError);}
      } else if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);
    }
  });
}
