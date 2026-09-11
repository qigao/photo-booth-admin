import {createHash} from 'node:crypto';
import express, {type Express, type Request, type Response, type ErrorRequestHandler} from 'express';
import type {PlatformStore} from './store.js';
import type {PhotoSigner} from './order-photos.js';
import {RegistryError} from './devices/types.js';
import {MiniappAuthError, type MiniappAuth, type MiniappProvider} from './miniapp-auth.js';

function body(req:Request, keys:readonly string[]):Record<string,unknown> {
 const value=req.body;
 if(!value||typeof value!=='object'||Array.isArray(value)||Object.keys(value).some(key=>!keys.includes(key)))throw new RegistryError(422,'Invalid request fields');
 return value as Record<string,unknown>;
}
function required(value:unknown, name:string):string {
 if(typeof value!=='string'||!value.length||value.length>2048||/[\x00-\x20\x7f]/.test(value))throw new RegistryError(422,`Invalid ${name}`);
 return value;
}
const parameter=(req:Request,key:string)=>String(req.params[key]);
function fail(res:Response,error:unknown) {
 if(error instanceof MiniappAuthError){res.status(error.status).json({error:{code:error.code,message:error.message}});return;}
 const status=error instanceof RegistryError?error.status:503;
 const code=({401:'authentication_required',403:'forbidden',404:'not_found',409:'conflict',410:'gone',422:'invalid_request',429:'rate_limited'} as Record<number,string>)[status]??'unavailable';
 res.status(status).json({error:{code,message:error instanceof RegistryError?error.message:'Service temporarily unavailable'}});
}

export function installMiniappRoutes(app:Express,store:PlatformStore,auth:MiniappAuth,signPhoto?:PhotoSigner):void {
 const router=express.Router();
 router.use((req,res,next)=>{
  res.set({'Cache-Control':'no-store','Referrer-Policy':'no-referrer','X-Content-Type-Options':'nosniff','X-Robots-Tag':'noindex, nofollow'});
  if(!store.consumeLimit(`miniapp-ip:${req.ip}`,180,60000)){fail(res,new RegistryError(429,'Please try again later'));return;}
  if(req.method==='POST'&&!req.is('application/json')){fail(res,new RegistryError(415,'Use application/json'));return;}
  next();
 });
 router.use(express.json({limit:'12kb',strict:true}));
 const identity=(req:Request)=>{
  const match=/^Bearer ([A-Za-z0-9_-]{43})$/.exec(req.get('authorization')??'');
  const session=match?store.customerIdentity.session(match[1]):null;
  if(!session||!session.provider)throw new RegistryError(401,'Sign in through the mini-program');
  return {...session,token:match![1]!};
 };
 const handle=(operation:(req:Request,res:Response)=>unknown)=>async(req:Request,res:Response)=>{try{await operation(req,res);}catch(error){fail(res,error);}};
 router.get('/config',handle((_req,res)=>res.json({providers:{wechat:auth.configured('wechat'),alipay:auth.configured('alipay')},paymentMode:'simulation'})));
 router.post('/login',handle(async(req,res)=>{
  const input=body(req,['provider','code']);
  if(input.provider!=='wechat'&&input.provider!=='alipay')throw new RegistryError(422,'Invalid login provider');
  const provider=input.provider as MiniappProvider,code=required(input.code,'login code');
  if(!auth.configured(provider))throw new MiniappAuthError(503,'login_unconfigured');
  if(!store.consumeLimit(`miniapp-login:${req.ip}`,20,60000))throw new RegistryError(429,'Please try again later');
  // Reserve before awaiting the upstream: concurrent attempts/restarts cannot reuse a code.
  const digest=createHash('sha256').update(code).digest('hex');
  if(!store.consumeLimit(`miniapp-code:${provider}:${digest}`,1,10*60000))throw new RegistryError(409,'Login code already used; start login again');
  const verified=await auth.exchange(provider,code);
  if(verified.provider!==provider)throw new MiniappAuthError(503,'login_unavailable');
  const session=store.customerIdentity.login(verified);
  res.json({token:session.token,customerId:session.id,expiresAt:session.expiresAt,provider:session.provider});
 }));
 router.use((req,res,next)=>{try{const session=identity(req);if(!store.consumeLimit(`miniapp-session:${session.id}`,180,60000))throw new RegistryError(429,'Please try again later');next();}catch(error){fail(res,error);}});
 router.get('/me',handle((req,res)=>{const session=identity(req);res.json({customerId:session.id,provider:session.provider});}));
 router.post('/logout',handle((req,res)=>{body(req,[]);store.customerIdentity.revoke(identity(req).token);res.status(204).end();}));
 router.get('/albums',handle((req,res)=>{const token=req.query.printerToken;if(token!==undefined&&typeof token!=='string')throw new RegistryError(422,'Invalid printer code');res.json({albums:store.customerPrint.albums(identity(req).id,token as string|undefined)});}));
 router.get('/albums/:id',handle((req,res)=>res.json({album:store.customerPrint.album(identity(req).id,parameter(req,'id'))})));
 router.get('/albums/:id/photos/:index',handle(async(req,res)=>{
  const session=identity(req),id=parameter(req,'id'),index=Number(req.params.index);
  if(!Number.isSafeInteger(index)||index<0)throw new RegistryError(404,'Photo unavailable');
  const before=store.customerPrint.photo(session.id,id,index);
  if(!signPhoto)throw new RegistryError(503,'Photo delivery is not configured');
  const url=await signPhoto(before.key,60),parsed=new URL(url);
  if(parsed.protocol!=='https:'||parsed.username||parsed.password)throw new RegistryError(503,'Photo unavailable');
  const current=identity(req);
  if(current.id!==session.id||store.customerPrint.photo(current.id,id,index).key!==before.key)throw new RegistryError(403,'Photo unavailable');
  res.json({url,expiresInSeconds:60});
 }));
 router.post('/claims',handle((req,res)=>{const input=body(req,['token']);const result=store.customerPrint.claimAlbum(identity(req).id,required(input.token,'album code'));res.json({orderId:result.orderId});}));
 router.get('/printers/:token',handle((req,res)=>res.json({printer:store.customerPrint.printer(parameter(req,'token'))})));
 router.post('/printers/:token/print',handle((req,res)=>{
  const input=body(req,['orderId','requestKey']),session=identity(req);
  if(!store.consumeLimit(`miniapp-print:${session.id}`,20,60000))throw new RegistryError(429,'Please try again later');
  const result=store.customerPrint.requestPrint(session.id,required(input.orderId,'order'),parameter(req,'token'),required(input.requestKey,'request key'));
  res.json({attemptId:result.id,state:result.state});
 }));
 router.post('/albums/:id/payment',handle((req,res)=>{
  const input=body(req,['requestKey']),session=identity(req);
  if(!store.consumeLimit(`miniapp-payment:${session.id}`,20,60000))throw new RegistryError(429,'Please try again later');
  res.json(store.customerPrint.requestPayment(session.id,parameter(req,'id'),session.provider,required(input.requestKey,'request key')));
 }));
 router.post('/links',handle((req,res)=>{body(req,[]);const session=identity(req);if(!store.consumeLimit(`miniapp-link:${session.id}`,10,60000))throw new RegistryError(429,'Please try again later');res.json(store.customerIdentity.createLink(session.id));}));
 router.post('/links/join',handle((req,res)=>{const input=body(req,['token']);res.json(store.customerIdentity.joinLink(identity(req).id,required(input.token,'account link')));}));
 router.get('/links/:id',handle((req,res)=>res.json(store.customerIdentity.link(identity(req).id,parameter(req,'id')))));
 router.post('/links/:id/confirm',handle((req,res)=>{body(req,[]);res.json(store.customerIdentity.confirmLink(identity(req).id,parameter(req,'id')));}));
 router.use((_req,res)=>fail(res,new RegistryError(404,'API endpoint unavailable')));
 const parseFailure:ErrorRequestHandler=(error,_req,res,_next)=>{const status=(error as {status?:number})?.status;fail(res,new RegistryError(status===413?413:422,'Invalid JSON request'));};
 router.use(parseFailure);
 app.use('/api/customer',router);
}
