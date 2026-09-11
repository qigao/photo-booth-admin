import { randomBytes, randomUUID, timingSafeEqual } from 'node:crypto';
import type { Express, Request, Response } from 'express';
import QRCode from 'qrcode';
import type { PlatformStore } from './store.js';
import { currentUser } from './auth.js';
import { RegistryError, type Device } from './devices/types.js';
import type { PhotoReader, PhotoSigner } from './order-photos.js';

export type CustomerPrintDeviceAuthenticator = (req:Request) => {device:Device;source:'device'|'simulation'} | Promise<{device:Device;source:'device'|'simulation'}>;
const cookie=(req:Request,name:string)=>(req.headers.cookie??'').split(';').map(v=>v.trim()).find(v=>v.startsWith(`${name}=`))?.slice(name.length+1)??'';
const equal=(a:unknown,b:string)=>typeof a==='string'&&Buffer.byteLength(a)===Buffer.byteLength(b)&&b.length>0&&timingSafeEqual(Buffer.from(a),Buffer.from(b));
const pathToken=(value:unknown)=>encodeURIComponent(String(value));
const safeNext=(value:unknown)=>typeof value==='string'&&/^\/customer(?:\/|$)/.test(value)&&!/[\\\r\n]/.test(value)?value:'/customer/albums';
function originOK(app:Express,req:Request):boolean {
 const origin=req.get('origin'),site=req.get('sec-fetch-site');
 return site!=='cross-site'&&(!origin||origin===(app.get('publicOrigin')??`${req.protocol}://${req.get('host')}`));
}
function failure(res:Response,error:unknown):void {
 const status=error instanceof RegistryError?error.status:503;
 res.status(status).render('customer/error',{message:error instanceof RegistryError?error.message:'Temporarily unavailable. Please try again.',title:'Unable to continue'});
}
export function installCustomerPrintRoutes(app:Express,store:PlatformStore,signPhoto?:PhotoSigner,readPhoto?:PhotoReader,secureCookies=false,authenticateDevice?:CustomerPrintDeviceAuthenticator):void {
 const session=(req:Request)=>store.customerPrint.customer(cookie(req,'customer_session'));
 const requireCustomer=(req:Request)=>{const customer=session(req);if(!customer)throw new RegistryError(401,'Start a customer session to continue.');return customer;};
 const options={httpOnly:true,sameSite:'lax' as const,secure:secureCookies,path:'/customer'};
 app.use('/customer',(req,res,next)=>{
  res.set({'Cache-Control':'no-store','Referrer-Policy':'strict-origin','X-Robots-Tag':'noindex, nofollow','X-Frame-Options':'DENY'});
  if(!store.consumeLimit(`customer-ip:${req.ip}`,240,60000)){failure(res,new RegistryError(429,'Please try again in a minute.'));return;}
  if(req.method==='POST'&&(!originOK(app,req)|| (req.path!=='/start'&&!equal(req.body?._csrf,session(req)?.csrf??'')))) {failure(res,new RegistryError(403,'Form expired. Reload the page and try again.'));return;}
  next();
 });
 const startPage=(req:Request,res:Response,next:string)=>{
  const csrf=randomBytes(32).toString('hex');res.cookie('customer_bootstrap',csrf,{...options,maxAge:600000});
  res.render('customer/start',{csrf,next,title:'Your photo albums'});
 };
 app.get('/customer',(req,res)=>{if(session(req))res.redirect(303,'/customer/albums');else startPage(req,res,safeNext(req.query.next));});
 app.post('/customer/start',(req,res)=>{try{
  if(!equal(req.body?._csrf,cookie(req,'customer_bootstrap')))throw new RegistryError(403,'Form expired. Reload the page and try again.');
  if(!store.consumeLimit(`customer-start:${req.ip}`,20,60000))throw new RegistryError(429,'Please try again in a minute.');
  if(!session(req)){const created=store.customerPrint.createCustomer();res.cookie('customer_session',created.token,{...options,expires:new Date(created.expiresAt)});}
  res.clearCookie('customer_bootstrap',options);res.redirect(303,safeNext(req.body.next));
 }catch(error){failure(res,error);}});
 app.post('/customer/logout',(req,res)=>{store.customerPrint.revokeCustomer(cookie(req,'customer_session'));res.clearCookie('customer_session',options);res.redirect(303,'/customer');});
 app.get('/customer/claim/:token',(req,res)=>{const next=`/customer/claim/${pathToken(req.params.token)}`,customer=session(req);if(!customer){startPage(req,res,next);return;}res.render('customer/claim',{title:'Add your album',token:String(req.params.token),csrf:customer.csrf});});
 app.post('/customer/claim/:token',(req,res)=>{try{const result=store.customerPrint.claimAlbum(requireCustomer(req).id,String(req.params.token));res.redirect(303,`/customer/albums/${pathToken(result.orderId)}`);}catch(error){failure(res,error);}});
 app.get('/customer/albums',(req,res)=>{try{const customer=requireCustomer(req);res.render('customer/albums',{title:'Your albums',albums:store.customerPrint.albums(customer.id),printer:null,printerToken:'',csrf:customer.csrf,requestKey:randomUUID()});}catch(error){failure(res,error);}});
 app.get('/customer/albums/:id',(req,res)=>{try{const customer=requireCustomer(req);res.render('customer/album',{title:'Your photo album',album:store.customerPrint.album(customer.id,String(req.params.id)),csrf:customer.csrf,requestKey:randomUUID(),previewConfigured:!!readPhoto});}catch(error){failure(res,error);}});
 app.get('/customer/albums/:id/photos/:index',async(req,res)=>{try{
  const index=Number(req.params.index);if(!Number.isSafeInteger(index)||index<0)throw new RegistryError(404,'Photo unavailable.');
  const customer=requireCustomer(req),before=store.customerPrint.photo(customer.id,String(req.params.id),index);
  if(!readPhoto)throw new RegistryError(503,'Photo preview is not configured.');
  let result:Awaited<ReturnType<PhotoReader>>;try{result=await readPhoto(before.key);}catch{throw new RegistryError(503,'Photo temporarily unavailable.');}
  const after=store.customerPrint.photo(requireCustomer(req).id,String(req.params.id),index);
  if(before.key!==after.key)throw new RegistryError(404,'Photo unavailable.');
  if(!['image/jpeg','image/png','image/webp','image/gif','image/avif'].includes(result.contentType)||result.body.byteLength>10*1024*1024)throw new RegistryError(503,'Photo unavailable.');
  res.set({'Content-Type':result.contentType,'Content-Disposition':'inline','Content-Security-Policy':"sandbox; default-src 'none'"}).send(Buffer.from(result.body));
 }catch(error){failure(res,error);}});
 app.post('/customer/albums/:id/payment',(req,res)=>{try{
  const customer=requireCustomer(req);if(!store.consumeLimit(`customer-pay:${customer.id}`,20,60000))throw new RegistryError(429,'Please try again in a minute.');
  store.customerPrint.requestPayment(customer.id,String(req.params.id),req.body.provider,req.body.requestKey);res.redirect(303,`/customer/albums/${pathToken(req.params.id)}`);
 }catch(error){failure(res,error);}});
 app.get('/customer/printer/:token',(req,res)=>{try{
  const customer=session(req);if(!customer){startPage(req,res,`/customer/printer/${pathToken(req.params.token)}`);return;}
  const printerToken=String(req.params.token),printer=store.customerPrint.printer(printerToken);
  res.render('customer/albums',{title:'Choose an album to print',albums:store.customerPrint.albums(customer.id,printerToken),printer,printerToken,csrf:customer.csrf,requestKey:randomUUID()});
 }catch(error){failure(res,error);}});
 app.post('/customer/printer/:token/print',(req,res)=>{try{
  const customer=requireCustomer(req);if(!store.consumeLimit(`customer-print:${customer.id}`,20,60000))throw new RegistryError(429,'Please try again in a minute.');
  store.customerPrint.requestPrint(customer.id,req.body.orderId,String(req.params.token),req.body.requestKey);res.redirect(303,`/customer/albums/${pathToken(req.body.orderId)}`);
 }catch(error){failure(res,error);}});
 app.get('/customer/account-link',(req,res)=>{try{
  const customer=requireCustomer(req);
  res.render('customer/account-link',{title:'Connect your mini-program account',csrf:customer.csrf,link:null,token:null,qr:null});
 }catch(error){failure(res,error);}});
 app.post('/customer/account-link',async(req,res)=>{try{
  const customer=requireCustomer(req);
  if(!store.consumeLimit(`customer-link:${customer.id}`,10,60000))throw new RegistryError(429,'Please try again in a minute.');
  const issued=store.customerIdentity.createLink(customer.id),relative=`/customer/link/${pathToken(issued.token)}`;
  const configured=app.get('publicOrigin') as string|undefined;
  let url=relative;
  if(configured){const origin=new URL(configured);if(!['http:','https:'].includes(origin.protocol)||origin.username||origin.password||origin.pathname!=='/'||origin.search||origin.hash)throw new RegistryError(503,'Public origin unavailable.');url=new URL(relative,origin).href;}
  const qr=await QRCode.toString(url,{type:'svg',errorCorrectionLevel:'M',margin:4});
  if(requireCustomer(req).id!==customer.id)throw new RegistryError(401,'Customer session expired.');
  const link=store.customerIdentity.link(customer.id,issued.id);
  res.render('customer/account-link',{title:'Connect your mini-program account',csrf:customer.csrf,link,token:issued.token,qr});
 }catch(error){failure(res,error);}});
 app.get('/customer/account-link/:id',(req,res)=>{try{
  const customer=requireCustomer(req),link=store.customerIdentity.link(customer.id,String(req.params.id));
  res.render('customer/account-link',{title:'Connect your mini-program account',csrf:customer.csrf,link,token:null,qr:null});
 }catch(error){failure(res,error);}});
 app.post('/customer/account-link/:id/confirm',(req,res)=>{try{
  const customer=requireCustomer(req);
  store.customerIdentity.confirmLink(customer.id,String(req.params.id));
  res.redirect(303,`/customer/account-link/${pathToken(req.params.id)}`);
 }catch(error){failure(res,error);}});
 app.use('/customer',(_req,res)=>failure(res,new RegistryError(404,'Page unavailable.')));
 app.get('/device-print/:orderId/:attemptId/materials',async(req,res)=>{res.set({'Cache-Control':'no-store','Referrer-Policy':'strict-origin'});try{
  if(!authenticateDevice)throw new RegistryError(503,'Device authentication unavailable.');
  if(!store.consumeLimit(`device-material:${req.ip}`,60,60000))throw new RegistryError(429,'Please try again later.');
  const identity=await authenticateDevice(req),orderId=String(req.params.orderId),attemptId=String(req.params.attemptId);
  const before=store.customerPrint.printMaterials(identity.device,identity.source,orderId,attemptId);
  if(!signPhoto)throw new RegistryError(503,'Print materials unavailable.');
  const materials=await Promise.all(before.map(async item=>{let url:string;try{url=await signPhoto(item.key,60);}catch{throw new RegistryError(503,'Print materials unavailable.');}const parsed=new URL(url);if(parsed.protocol!=='https:'||parsed.username||parsed.password)throw new RegistryError(503,'Print materials unavailable.');return {index:item.index,url};}));
  const current=await authenticateDevice(req);if(current.device.id!==identity.device.id||current.source!==identity.source)throw new RegistryError(403,'Print materials unavailable.');
  const after=store.customerPrint.printMaterials(current.device,current.source,orderId,attemptId);
  if(JSON.stringify(before)!==JSON.stringify(after))throw new RegistryError(403,'Print materials unavailable.');
  res.json({orderId,attemptId,expiresInSeconds:60,materials});
 }catch(error){res.status(error instanceof RegistryError?error.status:503).json({error:'Print materials unavailable.'});}});
}

export function installPrintSettingsRoutes(app:Express,store:PlatformStore):void {
 const render=(req:Request,res:Response,kind:'settings'|'printer'|'claim',qr:string|null=null,url:string|null=null,error:string|null=null)=>{
  const actor=currentUser(res),id=String(req.params.id),settings=kind==='claim'?null:store.customerPrint.settings(actor,id);
  if(kind==='claim'){const order=store.orders.get(actor.workspaceId,id);if(!order)throw new RegistryError(404,'Order unavailable.');store.authorize(actor,'order.manage',order.locationId);}
  res.render('customer-print-settings',{kind,id,settings,qr,url,error,title:kind==='settings'?'Print settings':kind==='printer'?'Printer QR code':'Customer album QR code'});
 };
 for(const [path,kind] of [['/devices/:id/print-settings','settings'],['/devices/:id/printer-code','printer'],['/orders/:id/customer-claim','claim']] as const){
  app.get(path,(req,res)=>{try{render(req,res,kind);}catch(error){failure(res,error);}});
  app.post(path,async(req,res)=>{try{
   const actor=currentUser(res),id=String(req.params.id);
   if(!store.consumeLimit(`customer-admin:${actor.id}`,30,60000))throw new RegistryError(429,'Please try again in a minute.');
   if(kind==='settings'){store.customerPrint.saveSettings(actor,id,{mode:req.body.mode,copies:Number(req.body.copies),enabledPrinter:req.body.enabledPrinter==='on',expectedRevision:Number(req.body.expectedRevision)});res.redirect(303,`/devices/${pathToken(id)}`);return;}
   const issued=kind==='claim'?store.customerPrint.issueAlbumClaim(actor,id):store.customerPrint.issuePrinterCode(actor,id);
   const relative=`/customer/${kind==='claim'?'claim':'printer'}/${pathToken(issued.token)}`;
   // Never derive QR hosts from client-controlled Host or forwarded headers.
   const configured=app.get('publicOrigin') as string|undefined;
   let url=relative;if(configured){const origin=new URL(configured);if(!['http:','https:'].includes(origin.protocol)||origin.username||origin.password||origin.pathname!=='/'||origin.search||origin.hash)throw new RegistryError(503,'Public origin unavailable.');url=new URL(relative,origin).href;}
   const qr=await QRCode.toString(url,{type:'svg',errorCorrectionLevel:'M',margin:4});
   render(req,res,kind,qr,url);
  }catch(error){
   if(error instanceof RegistryError&&[409,422,429].includes(error.status)){try{res.status(error.status);render(req,res,kind,null,null,error.message);}catch(renderError){failure(res,renderError);}}
   else failure(res,error);
  }});
 }
}
