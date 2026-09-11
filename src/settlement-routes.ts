import { randomUUID } from 'node:crypto';
import type { Express, Request, Response } from 'express';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

const localDate=(at:number)=>new Date(at+8*3_600_000).toISOString().slice(0,10);
const csvCell=(value:unknown)=>typeof value==='number'&&Number.isFinite(value)?String(value):'"'+String(value??'').replace(/^[=+@\-\t\r]/,"'$&").replaceAll('"','""')+'"';

const billStates=['draft','reviewed','payable','paid','simulated_paid','settled_zero'];
export function settlementContext(input:Record<string,unknown>):Record<string,string> {
 for(const key of Object.keys(input))if(/[\[\]]/.test(key))throw new RegistryError(422,'Invalid nested settlement query');
 if(input.case!==undefined&&(typeof input.case!=='string'||!input.case||input.case.length>128))throw new RegistryError(422,'Invalid settlement case');
 const result:Record<string,string>={from:localDate(Date.now()-29*86400000),to:localDate(Date.now()),currency:'CNY',source:'channel',view:'bills',status:'',caseStatus:'',page:'1',casePage:'1',differencePage:'1',reportPage:'1',pageSize:'25',locationId:''};
 for(const key of Object.keys(result))if(input[key]!==undefined){if(typeof input[key]!=='string')throw new RegistryError(422,'Invalid settlement '+key);result[key]=input[key];}
 const choices:Record<string,string[]>={view:['bills','reconciliation','cases'],source:['channel','simulation'],currency:['CNY','USD','EUR'],status:['',...billStates],caseStatus:['','open','submitted','resolved'],pageSize:['10','25','50']};
 for(const [key,values] of Object.entries(choices))if(!values.includes(result[key]!))throw new RegistryError(422,'Invalid settlement '+key);
 for(const key of ['page','casePage','differencePage','reportPage'])if(!/^[1-9]\d{0,5}$/.test(result[key]!))throw new RegistryError(422,'Invalid settlement '+key);
 if(result.locationId!.length>128||/[\x00-\x1f]/.test(result.locationId!))throw new RegistryError(422,'Invalid settlement location');
 for(const key of ['from','to']){const value=result[key]!;if(/^\d+$/.test(value)){if(!Number.isSafeInteger(Number(value))||Number(value)>8640000000000000)throw new RegistryError(422,'Invalid settlement date');}else if(!/^\d{4}-\d{2}-\d{2}$/.test(value)||!Number.isFinite(Date.parse(value))||new Date(value).toISOString().slice(0,10)!==value)throw new RegistryError(422,'Invalid settlement date');}
 if(/^\d+$/.test(result.from!)!==/^\d+$/.test(result.to!))throw new RegistryError(422,'Use matching settlement date formats');
 const start=/^\d+$/.test(result.from!)?Number(result.from):Date.parse(result.from+'T00:00:00+08:00');
 const end=/^\d+$/.test(result.to!)?Number(result.to):Date.parse(result.to+'T00:00:00+08:00')+86400000;
 if(start>=end)throw new RegistryError(422,'Invalid settlement period');
 return result;
}
export function settlementPage<T>(rows:readonly T[],pageValue:string,sizeValue:string){
 const page=Number(pageValue),pageSize=Number(sizeValue),pages=Math.max(1,Math.ceil(rows.length/pageSize));
 if(!Number.isSafeInteger(page)||page<1||page>pages||![10,25,50].includes(pageSize))throw new RegistryError(422,'Settlement page out of range');
 return {rows:rows.slice((page-1)*pageSize,page*pageSize),total:rows.length,page,pages,pageSize};
}

export function installSettlementRoutes(app:Express,store:PlatformStore):void {
  const filtersFor=(req:Request)=>settlementContext(req.query);
  const returnContext=(req:Request,res:Response,clamp=true)=>{
    const actor=currentUser(res),scope=store.scope(actor,'settlement.read'),context=filtersFor(req),size=Number(context.pageSize);
    const bound=(key:string,pages:number)=>{if(!clamp&&Number(context[key])>pages)throw new RegistryError(422,'Settlement page out of range');context[key]=String(Math.min(Number(context[key]),pages));};
    const billPage=store.settlements.list(actor.workspaceId,{...context,page:'1'},scope);
    bound('page',billPage.pages);
    const cases=store.settlements.cases.list(actor.workspaceId,scope,context).filter(c=>!context.caseStatus||c.status===context.caseStatus);
    bound('casePage',Math.max(1,Math.ceil(cases.length/size)));
    const differences=store.settlements.reconciliation(actor.workspaceId,context,scope);
    bound('differencePage',Math.max(1,Math.ceil(differences.total/size)));
    try{bound('reportPage',Math.max(1,Math.ceil(store.settlements.report(actor.workspaceId,context,scope).rows.length/size)));}catch(error){if(!(error instanceof RegistryError)||error.status!==409)throw error;context.reportPage='1';}
    return new URLSearchParams(context).toString();
  };
  const render=(req:Request,res:Response,selectedId?:string,error:string|null=null,caseId?:string)=>{
    const actor=currentUser(res),scope=store.scope(actor,'settlement.read'),filters=filtersFor(req);
    const selected=selectedId&&!caseId&&typeof req.query.case!=='string'?store.settlements.bill(actor.workspaceId,selectedId,scope):null;
    const selectedCase=caseId||typeof req.query.case==='string'?store.settlements.cases.get(actor.workspaceId,caseId||String(req.query.case),scope):null;
    if(selectedCase){if(req.query.source===undefined)filters.source=selectedCase.source;if(req.query.currency===undefined)filters.currency=selectedCase.currency;}
    if(selected){if(req.query.source===undefined)filters.source=selected.source;if(req.query.currency===undefined)filters.currency=selected.currency;if(req.query.from===undefined)filters.from=localDate(selected.from);if(req.query.to===undefined)filters.to=localDate(selected.to-1);}
    let report:ReturnType<typeof store.settlements.report>&{unavailable?:boolean};
    try {report=store.settlements.report(actor.workspaceId,filters,scope);}
    catch(error){if(!(error instanceof RegistryError)||error.status!==409)throw error;report={rows:[],note:'Totals cannot be calculated: '+error.message,unavailable:true};}
    const cases=store.settlements.cases.list(actor.workspaceId,scope,filters);
    const caseResult=settlementPage(cases.filter(c=>!filters.caseStatus||c.status===filters.caseStatus),filters.casePage!,filters.pageSize!);
    const allDifferences=store.settlements.reconciliation(actor.workspaceId,filters,scope);
    const reconciliation=settlementPage([...allDifferences.rows].sort((a,b)=>a.orderId.localeCompare(b.orderId)||a.type.localeCompare(b.type)||a.locationId.localeCompare(b.locationId)),filters.differencePage!,filters.pageSize!);
    const reportPage=settlementPage([...report.rows].sort((a,b)=>a.locationId.localeCompare(b.locationId)),filters.reportPage!,filters.pageSize!);
    const totals:Record<string,number>={};
    for(const key of ['grossMinor','refundMinor','netMinor','feesMinor','dueMinor','pendingMinor','paidMinor','simulatedPaidMinor'] as const){totals[key]=0;for(const row of report.rows){const next=totals[key]!+row[key];if(!Number.isSafeInteger(next))throw new RegistryError(409,'Period totals exceed safe financial limits');totals[key]=next;}}
    const contextQuery=(changes:Record<string,string>={})=>new URLSearchParams({...filters,...changes}).toString();
    const contextUrl=(path='/settlements',changes:Record<string,string>={})=>path+'?'+contextQuery(changes);
    res.render('settlements/page',{
      filters, contextQuery, contextUrl, totals, reportPage, caseResult, selected, error, requestKey:randomUUID(), adjustments:selectedId?store.settlements.adjustments(actor.workspaceId,selectedId,scope):[],
      locations:store.devices.locations(actor.workspaceId,scope),
      rules:store.settlements.rules(actor.workspaceId,scope),
      result:store.settlements.list(actor.workspaceId,filters,scope),
      report,
      reconciliation,
      cases,caseRows:filters.view==='cases'?caseResult.rows.map(c=>store.settlements.cases.get(actor.workspaceId,c.id,scope)):[],selectedCase,
      caseActorLabel:(id:string|undefined)=>{if(!id)return 'Unassigned';const participant=store.user(id);return participant?.workspaceId===actor.workspaceId?participant.email:id;},
      billCases:selected?store.settlements.billCases(selected):[],
      billEvidenceGaps:selected?store.settlements.billEvidenceGaps(selected):[],
      billDifferences:selected?store.settlements.reconciliation(actor.workspaceId,{locationId:selected.locationId,source:selected.source,currency:selected.currency,from:selected.from,to:selected.to},scope).rows:[],
    });
  };
  app.post(['/settlement-cases','/settlement-cases/:id/:action'],requirePermission(store,'settlement.review'),(req,res,next)=>{
    const actor=currentUser(res);let caseId=req.params.id?String(req.params.id):undefined;
    try{
      returnContext(req,res,false);
      if(caseId){
        store.settlements.cases.get(actor.workspaceId,caseId,store.scope(actor,'settlement.review'));
        store.settlements.cases.change(actor,caseId,String(req.params.action),{...req.body,revision:Number(req.body.revision)});
      }else caseId=store.settlements.cases.open(actor,req.body).id;
      res.redirect(303,'/settlements?'+returnContext(req,res)+'&case='+encodeURIComponent(caseId));
    }catch(error){
      if(error instanceof RegistryError&&[409,422].includes(error.status)){res.status(error.status);try{render(req,res,undefined,error.message,caseId);}catch(renderError){if(renderError instanceof RegistryError)res.status(renderError.status).send(renderError.message);else next(renderError);}}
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
      returnContext(req,res,false);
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
      res.redirect(303,(selectedId?`/settlements/${encodeURIComponent(selectedId)}`:'/settlements')+'?'+returnContext(req,res));
    } catch(error) {
      if(error instanceof RegistryError && [409,422].includes(error.status)) {
        res.status(error.status);
        try {render(req,res,selectedId,error.message);}catch(renderError){if(renderError instanceof RegistryError)res.status(renderError.status).send(renderError.message);else next(renderError);}
      } else if(error instanceof RegistryError)res.status(error.status).send(error.message);else next(error);
    }
  });
}
