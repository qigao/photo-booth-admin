import type { Express, Request, Response, NextFunction } from 'express';
import { randomUUID } from 'node:crypto';
import { currentUser } from './auth.js';
import { requirePermission } from './access.js';
import { RegistryError } from './devices/types.js';
import type { PlatformStore } from './store.js';

function scalars(input:Record<string,unknown>):Record<string,string>{
  const output:Record<string,string>={};
  for(const [key,value] of Object.entries(input)){
    if(key.includes('[')||typeof value!=='string')throw new RegistryError(422,'Use one value per field');
    output[key]=value;
  }
  return output;
}
function source(value:string|undefined):'device'|'simulation'{
  if(value!=='device'&&value!=='simulation')throw new RegistryError(422,'Choose physical or simulated service records');return value;
}
function integer(value:string|undefined,label:string):number{
  if(value===undefined||!/^(0|[1-9]\d*)$/.test(value)||!Number.isSafeInteger(Number(value)))throw new RegistryError(422,`${label} must be a whole number`);return Number(value);
}
function failure(error:unknown,res:Response,next:NextFunction){
  if(error instanceof RegistryError)res.status(error.status).type('text/plain').send(`${error.message}\n\nUse your browser’s Back button to review the form. Refresh before retrying a stale revision.`);else next(error);
}
export function installServiceCenterRoutes(app:Express,store:PlatformStore):void{
  app.get('/service/help',requirePermission(store,'service.read'),(req,res,next)=>{try{const input=scalars(req.query),selectedSource=source(input.source??'device');res.render('service/help',{source:selectedSource});}catch(error){failure(error,res,next);}});
  app.get(['/service','/devices/:id/service'],requirePermission(store,'service.read'),(req,res,next)=>{try{
    const input=scalars(req.query),actor=currentUser(res),filters={source:source(input.source??'device'),locationId:input.locationId||undefined,deviceId:input.deviceId||undefined,custodyId:input.custodyId||undefined,page:input.page===undefined?1:integer(input.page,'Page')};
    if(filters.page<1)throw new RegistryError(422,'Page must be positive');
    const selected=req.params.id?store.serviceCenter.device(actor,String(req.params.id),filters):null;
    const report=selected??store.serviceCenter.report(actor,filters);
    const path=selected?`/devices/${encodeURIComponent(String(req.params.id))}/service`:'/service';
    const pageUrl=(page:number)=>{const params=new URLSearchParams({source:report.filters.source,page:String(page)});if(report.filters.locationId)params.set('locationId',report.filters.locationId);if(report.filters.custodyId)params.set('custodyId',report.filters.custodyId);if(report.filters.deviceId&&!selected)params.set('deviceId',report.filters.deviceId);return path+'?'+params;};
    res.set('Cache-Control','private, no-store').render('service/page',{report,selected,path,pageUrl,newKey:randomUUID});
  }catch(error){failure(error,res,next);}});
  const redirect=(res:Response,body:Record<string,string>,chosenSource:'device'|'simulation',locationId?:string)=>{
    const query=new URLSearchParams({source:chosenSource});if(locationId)query.set('locationId',locationId);if(body.returnDeviceId&&body.returnCustodyId)query.set('custodyId',body.returnCustodyId);
    const path=body.returnDeviceId?`/devices/${encodeURIComponent(body.returnDeviceId)}/service`:'/service';res.redirect(303,path+'?'+query);
  };
  app.post('/service/warranty',requirePermission(store,'service.manage'),(req,res,next)=>{try{
    const body=scalars(req.body),chosenSource=source(body.source);
    const result=store.serviceCenter.saveWarranty(currentUser(res),{deviceId:body.deviceId,expectedCustodyId:body.expectedCustodyId,source:chosenSource,startDate:body.startDate,endDate:body.endDate,contactName:body.contactName,contactEmail:body.contactEmail,contactPhone:body.contactPhone,notes:body.notes,reason:body.reason,expectedRevision:integer(body.expectedRevision,'Revision'),requestKey:body.requestKey});
    redirect(res,body,chosenSource,result.locationId);
  }catch(error){failure(error,res,next);}});
  app.post('/service/requests',requirePermission(store,'service.manage'),(req,res,next)=>{try{
    const body=scalars(req.body),chosenSource=source(body.source);
    const result=store.serviceCenter.createRequest(currentUser(res),{locationId:body.locationId,source:chosenSource,model:body.model,paper:integer(body.paper,'Paper quantity'),ribbon:integer(body.ribbon,'Ribbon quantity'),deviceId:body.deviceId||undefined,expectedCustodyId:body.expectedCustodyId,reason:body.reason,requestKey:body.requestKey});
    redirect(res,body,chosenSource,result.locationId);
  }catch(error){failure(error,res,next);}});
  app.post('/service/requests/:id/transition',requirePermission(store,'service.manage'),(req,res,next)=>{try{
    const body=scalars(req.body),chosenSource=source(body.source);
    const result=store.serviceCenter.transition(currentUser(res),String(req.params.id),{source:chosenSource,action:body.action,expectedRevision:integer(body.expectedRevision,'Revision'),requestKey:body.requestKey,reason:body.reason,reference:body.reference,paper:body.paper===undefined?undefined:integer(body.paper,'Paper quantity'),ribbon:body.ribbon===undefined?undefined:integer(body.ribbon,'Ribbon quantity')});
    redirect(res,body,result.source,result.locationId);
  }catch(error){failure(error,res,next);}});
  app.post('/service/tickets',requirePermission(store,'service.manage'),(req,res,next)=>{try{
    const body=scalars(req.body),chosenSource=source(body.source);
    store.serviceCenter.linkTicket(currentUser(res),{deviceId:body.deviceId||undefined,expectedCustodyId:body.expectedCustodyId,requestId:body.requestId||undefined,source:chosenSource,ticketId:body.ticketId,expectedRevision:integer(body.expectedRevision,'Revision'),requestKey:body.requestKey,reason:body.reason});
    redirect(res,body,chosenSource,body.returnLocationId||undefined);
  }catch(error){failure(error,res,next);}});
}
