import type {Express, Request, Response, NextFunction} from 'express';
import {currentUser} from './auth.js';
import type {PlatformStore} from './store.js';
import type {User} from './types.js';
import type {Order} from './orders.js';
import {RegistryError} from './devices/types.js';
import type {PhotoCollectionQuery,PhotoRetentionStatus} from './photo-delivery.js';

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
 const detailBase=(id:string)=>`/bookings/${encodeURIComponent(id)}/delivery`;
 function query(req:Request):PhotoCollectionQuery&{claimPage:number} {
  const keys=['source','q','status','page','pageSize','claimPage'];
  if(Object.entries(req.query).some(([name,value])=>!keys.includes(name)||typeof value!=='string'))throw new RegistryError(422,'Invalid delivery query');
  const source=req.query.source??'device',status=req.query.status??'all',q=String(req.query.q??'').trim();
  const page=req.query.page===undefined?1:integer(req.query,'page'),pageSize=req.query.pageSize===undefined?25:integer(req.query,'pageSize'),claimPage=req.query.claimPage===undefined?1:integer(req.query,'claimPage');
  if(!['device','simulation'].includes(String(source))||!['all','eligible','held','pending','retained','deleted'].includes(String(status))||q.length>200||/[\x00-\x1f]/.test(q)||page<1||claimPage<1||![10,25,50].includes(pageSize))throw new RegistryError(422,'Invalid delivery filters');
  return {source:source as 'device'|'simulation',q,status:status as PhotoRetentionStatus,page,pageSize,claimPage};
 }
 function state(req:Request,res:Response,clamp=false) {
  const actor=currentUser(res),filters=query(req);
  const shareScope=store.scope(actor,'photo.share'),deleteScope=store.scope(actor,'photo.delete');
  if(shareScope!==null&&!shareScope.length&&deleteScope!==null&&!deleteScope.length)throw new RegistryError(403,'Permission required');
  const scope=shareScope===null||deleteScope===null?null:[...new Set([...shareScope,...deleteScope])];
  if(clamp)filters.page=Math.min(filters.page,delivery.collections(actor,scope,{...filters,page:1}).pages);
  const collections=delivery.collections(actor,scope,filters);
  const selected=req.params.orderId?store.orders.get(actor.workspaceId,String(req.params.orderId),scope):null;
  const canShare=!!selected&&store.can(actor,'photo.share',selected.locationId)&&store.can(actor,'photo.view',selected.locationId);
  const canDelete=!!selected&&store.can(actor,'photo.delete',selected.locationId);
  if(selected&&!canShare&&!canDelete)throw new RegistryError(403,'Permission required');
  if(clamp&&selected&&canShare)filters.claimPage=Math.min(filters.claimPage,delivery.claimsPage(actor,selected.orderId,1,filters.pageSize).pages);
  const claims=selected&&canShare?delivery.claimsPage(actor,selected.orderId,filters.claimPage,filters.pageSize):null;
  const selectedRetention=selected&&canDelete?delivery.retentionDetail(actor,selected.orderId):null;
  const url=(path:string,changes:Partial<typeof filters>={})=>{const value={...filters,...changes};return `${path}?${new URLSearchParams({source:value.source,q:value.q,status:value.status,page:String(value.page),pageSize:String(value.pageSize),...(value.claimPage!==1?{claimPage:String(value.claimPage)}:{})})}`;};
  return {selected,selectedRetention,claims,collections,filters,url,policy:collections.policy,canShare,canDelete,canPolicy:store.can(actor,'photo.delete'),detailBase,detailPath:(id:string)=>url(detailBase(id),{claimPage:1}),listUrl:url('/photo-delivery',{claimPage:1})};
 }
 function render(req:Request,res:Response,token:string|null=null) {
  res.render('photo-delivery/admin',{...state(req,res,token!==null),token});
 }
 function redirect(req:Request,res:Response,detail=true) {
  const view=state(req,res,true);res.redirect(303,view.url(detail?detailBase(String(req.params.orderId)):'/photo-delivery'));
 }
 const handle=(fn:(req:Request,res:Response)=>void|Promise<void>)=>async(req:Request,res:Response,next:NextFunction)=>{
  res.set({'Cache-Control':'no-store','Referrer-Policy':'same-origin','X-Content-Type-Options':'nosniff'});
  try{
   if(req.method==='POST'&&(!req.body||typeof req.body!=='object'||Object.entries(req.body).some(([name,value])=>!/^[A-Za-z_]+$/.test(name)||typeof value!=='string')))throw new RegistryError(422,'Invalid form fields');
   if(req.method==='POST')state(req,res);
   await fn(req,res);
  }catch(error){if(error instanceof RegistryError)res.status(error.status).type('text').send(error.message);else next(error);}
 };
 app.get(['/photo-delivery','/bookings/:orderId/delivery'],handle((req,res)=>render(req,res)));
 app.post('/photo-delivery/policy',handle((req,res)=>{
  const body=req.body as Record<string,unknown>,retention=field(body,'retentionDays');
  delivery.setPolicy(currentUser(res),{revision:integer(body,'revision'),claimTTLSeconds:integer(body,'claimTTLSeconds'),signedTTLSeconds:integer(body,'signedTTLSeconds'),retentionDays:retention===''?null:integer(body,'retentionDays')});
  redirect(req,res,false);
 }));
 app.post('/bookings/:orderId/delivery/claims',handle((req,res)=>{
  const body=req.body as Record<string,unknown>;
  const issued=delivery.issue(currentUser(res),String(req.params.orderId),{download:bool(body,'download'),...(body.ttlSeconds!==undefined?{ttlSeconds:integer(body,'ttlSeconds')}:{})});
  render(req,res,issued.token);
 }));
 app.post('/bookings/:orderId/delivery/claims/:claimId/revoke',handle((req,res)=>{
  if(field(req.body,'confirm')!=='revoke')throw new RegistryError(422,'Confirm revocation');
  const actor=currentUser(res),id=String(req.params.orderId);
  delivery.revoke(actor,String(req.params.claimId),id);redirect(req,res);
 }));
 app.post('/bookings/:orderId/delivery/hold',handle((req,res)=>{
  const id=String(req.params.orderId);delivery.hold(currentUser(res),id,bool(req.body,'held'),field(req.body,'reason'));redirect(req,res);
 }));
 app.post('/bookings/:orderId/delivery/cleanup',handle(async(req,res)=>{
  if(field(req.body,'confirm')!=='cleanup')throw new RegistryError(422,'Confirm cleanup');
  const id=String(req.params.orderId);await cleanup(currentUser(res),id,integer(req.body,'revision'));redirect(req,res);
 }));
}
