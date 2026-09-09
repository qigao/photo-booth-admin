import type {Express, Request, Response, NextFunction} from 'express';
import {currentUser} from './auth.js';
import type {PlatformStore} from './store.js';
import type {User} from './types.js';
import type {Order} from './orders.js';
import {RegistryError} from './devices/types.js';

function field(body:Record<string,unknown>,name:string):string {
 const value=body[name];if(typeof value!=='string')throw new RegistryError(422,`Invalid ${name}`);return value;
}
function integer(body:Record<string,unknown>,name:string):number {
 const value=field(body,name);if(!/^(0|[1-9][0-9]*)$/.test(value)||!Number.isSafeInteger(Number(value)))throw new RegistryError(422,`Invalid ${name}`);return Number(value);
}
function bool(body:Record<string,unknown>,name:string):boolean {
 const value=field(body,name);if(value!=='true'&&value!=='false')throw new RegistryError(422,`Invalid ${name}`);return value==='true';
}
export function installPhotoDeliveryAdminRoutes(app:Express,store:PlatformStore,cleanup:(actor:User,orderId:string,revision:number)=>Promise<Order|void>) {
 const delivery=store.photoDelivery;
 const detailPath=(id:string)=>`/bookings/${encodeURIComponent(id)}/delivery`;
 function render(req:Request,res:Response,token:string|null=null) {
  const actor=currentUser(res),source=req.query.source??'device';
  if(source!=='device'&&source!=='simulation')throw new RegistryError(422,'Invalid source');
  if(Object.keys(req.query).some(name=>name.startsWith('page[')))throw new RegistryError(422,'Invalid page');
  const page=req.query.page===undefined?1:integer(req.query,'page');
  if(page<1)throw new RegistryError(422,'Invalid page');
  const shareScope=store.scope(actor,'photo.share'),deleteScope=store.scope(actor,'photo.delete');
  if(shareScope!==null&&!shareScope.length&&deleteScope!==null&&!deleteScope.length)throw new RegistryError(403,'Permission required');
  const scope=shareScope===null||deleteScope===null?null:[...new Set([...shareScope,...deleteScope])];
  const selected=req.params.orderId?store.orders.get(actor.workspaceId,String(req.params.orderId),scope):null;
  const canShare=!!selected&&store.can(actor,'photo.share',selected.locationId)&&store.can(actor,'photo.view',selected.locationId);
  const claims=selected&&canShare?delivery.list(actor,selected.orderId):[];
  const preview=delivery.preview(actor,deleteScope,source,Date.now(),page);
  const canDelete=!!selected&&store.can(actor,'photo.delete',selected.locationId);
  const selectedRetention=selected&&canDelete?delivery.retentionDetail(actor,selected.orderId):null;
  const pageUrl=(value:number)=>`/photo-delivery?${new URLSearchParams({source,page:String(value)})}`;
  res.render('photo-delivery/admin',{selected,selectedRetention,claims,token,source,preview,pageUrl,policy:preview.policy,canShare,canDelete,canPolicy:store.can(actor,'photo.delete'),detailPath});
 }
 const handle=(fn:(req:Request,res:Response)=>void|Promise<void>)=>async(req:Request,res:Response,next:NextFunction)=>{
  res.set({'Cache-Control':'no-store','Referrer-Policy':'no-referrer','X-Content-Type-Options':'nosniff'});
  try{
   if(req.method==='POST'&&(!req.body||typeof req.body!=='object'||Object.entries(req.body).some(([name,value])=>!/^[A-Za-z_]+$/.test(name)||typeof value!=='string')))throw new RegistryError(422,'Invalid form fields');
   await fn(req,res);
  }catch(error){if(error instanceof RegistryError)res.status(error.status).type('text').send(error.message);else next(error);}
 };
 app.get(['/photo-delivery','/bookings/:orderId/delivery'],handle((req,res)=>render(req,res)));
 app.post('/photo-delivery/policy',handle((req,res)=>{
  const body=req.body as Record<string,unknown>,retention=field(body,'retentionDays');
  delivery.setPolicy(currentUser(res),{revision:integer(body,'revision'),claimTTLSeconds:integer(body,'claimTTLSeconds'),signedTTLSeconds:integer(body,'signedTTLSeconds'),retentionDays:retention===''?null:integer(body,'retentionDays')});
  res.redirect(303,'/photo-delivery');
 }));
 app.post('/bookings/:orderId/delivery/claims',handle((req,res)=>{
  const body=req.body as Record<string,unknown>;
  const issued=delivery.issue(currentUser(res),String(req.params.orderId),{download:bool(body,'download'),...(body.ttlSeconds!==undefined?{ttlSeconds:integer(body,'ttlSeconds')}:{})});
  render(req,res,issued.token);
 }));
 app.post('/bookings/:orderId/delivery/claims/:claimId/revoke',handle((req,res)=>{
  if(field(req.body,'confirm')!=='revoke')throw new RegistryError(422,'Confirm revocation');
  const actor=currentUser(res),id=String(req.params.orderId);
  if(!delivery.list(actor,id).some(claim=>claim.id===req.params.claimId))throw new RegistryError(404,'Claim not found');
  delivery.revoke(actor,String(req.params.claimId));res.redirect(303,detailPath(id));
 }));
 app.post('/bookings/:orderId/delivery/hold',handle((req,res)=>{
  const id=String(req.params.orderId);delivery.hold(currentUser(res),id,bool(req.body,'held'),field(req.body,'reason'));res.redirect(303,detailPath(id));
 }));
 app.post('/bookings/:orderId/delivery/cleanup',handle(async(req,res)=>{
  if(field(req.body,'confirm')!=='cleanup')throw new RegistryError(422,'Confirm cleanup');
  const id=String(req.params.orderId);await cleanup(currentUser(res),id,integer(req.body,'revision'));res.redirect(303,detailPath(id));
 }));
}
