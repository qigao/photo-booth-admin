import type { Express,Request,Response } from 'express';
import type { PlatformStore } from './store.js';
import type { PhotoSigner,PhotoReader } from './order-photos.js';
import type { Thumbnails } from './thumbnails.js';
import { RegistryError } from './devices/types.js';

export function installPhotoClaimRoutes(app:Express,store:PlatformStore,signPhoto?:PhotoSigner,readPhoto?:PhotoReader,thumbnails?:Thumbnails):void {
 app.use('/claim',(req,res,next)=>{
  res.set({'Cache-Control':'no-store','Referrer-Policy':'no-referrer','X-Content-Type-Options':'nosniff','X-Robots-Tag':'noindex, nofollow'});
  if(!store.consumeLimit(`photo-claim-ip:${req.ip??req.socket.remoteAddress??'unknown'}`,240,60000)){res.status(429).set('Retry-After','60').send('Please try again later.');return;}next();
 });
 const failure=(res:Response,error:unknown)=>{res.status(error instanceof RegistryError&&error.status===429?429:error instanceof RegistryError&&error.status===503?503:404).type('text/plain').send(error instanceof RegistryError&&error.status===503?'Photo temporarily unavailable.':'Collection unavailable.');};
 const photo=(req:Request,operation:'view'|'download')=>{
  const resolved=store.photoDelivery.resolve(String(req.params.token),operation);
  const value=String(req.params.index);if(!/^(0|[1-9][0-9]?)$/.test(value))throw new RegistryError(404,'Photo unavailable');
  const index=Number(value),key=store.orders.photo(resolved.claim.workspaceId,resolved.claim.orderId,index).key;
  return {...resolved,index,key};
 };
 app.get('/claim/:token',(req,res)=>{try{
  const {claim,order}=store.photoDelivery.resolve(String(req.params.token),'view');
  store.photoDelivery.recordAccess(claim,-1,'view');
  res.render('photo-delivery/claim',{token:String(req.params.token),expiresAt:claim.expiresAt,download:claim.download,indices:order.photos.flatMap((_,index)=>order.photoStates[index]?[]:[index]),previewConfigured:!!readPhoto,downloadConfigured:!!signPhoto});
 }catch(error){failure(res,error);}});
 for(const kind of ['thumbnail','preview','download'] as const)app.get(`/claim/:token/photos/:index/${kind}`,async(req,res)=>{try{
  const operation=kind==='download'?'download':'view',before=photo(req,operation);
  if(kind==='download'){
   if(!signPhoto)throw new RegistryError(503,'Unavailable');
   let url:string;try{url=await signPhoto(before.key,before.policy.signedTTLSeconds);}catch{throw new RegistryError(503,'Unavailable');}
   const after=photo(req,operation);if(after.key!==before.key)throw new RegistryError(404,'Unavailable');
   let parsed:URL;try{parsed=new URL(url);}catch{throw new RegistryError(503,'Unavailable');}if(parsed.protocol!=='https:'||parsed.username||parsed.password)throw new RegistryError(503,'Unavailable');
   store.photoDelivery.recordAccess(after.claim,after.index,'download');res.redirect(303,url);return;
  }
  if(!readPhoto||!thumbnails)throw new RegistryError(503,'Unavailable');
  let body:Uint8Array,contentType:string;
  try{if(kind==='thumbnail'){body=await thumbnails.get(before.key);contentType='image/webp';}else{const result=await readPhoto(before.key);body=result.body;contentType=result.contentType;}}catch{throw new RegistryError(503,'Unavailable');}
  const after=photo(req,operation);if(after.key!==before.key)throw new RegistryError(404,'Unavailable');
  if(!['image/jpeg','image/png','image/webp','image/gif','image/avif','image/svg+xml'].includes(contentType)||body.byteLength>10*1024*1024)throw new RegistryError(503,'Unavailable');
  store.photoDelivery.recordAccess(after.claim,after.index,'view');
  res.set({'Content-Type':contentType,'Content-Security-Policy':"sandbox; default-src 'none'; style-src 'unsafe-inline'",'Content-Disposition':'inline'}).send(Buffer.from(body));
 }catch(error){failure(res,error);}});
 app.use('/claim',(_req,res)=>res.status(404).type('text/plain').send('Collection unavailable.'));
}
