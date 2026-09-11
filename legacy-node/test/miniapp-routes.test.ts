import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import {once} from 'node:events';
import type {AddressInfo} from 'node:net';
import {PlatformStore} from '../src/store.js';
import {createApp} from '../src/app.js';
import type {MiniappAuth} from '../src/miniapp-auth.js';

const auth:MiniappAuth={configured:()=>true,exchange:async(provider,code)=>({provider,appId:`app-${provider}`,subject:code.split(':')[0]!})};
async function fixture(options:Partial<Parameters<typeof createApp>[0]>={}) {
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Miniapp HTTP'),actor=store.createUser({email:'miniapp-api@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:location.id});
 store.customerPrint.saveSettings(actor,device.id,{mode:'deferred',copies:2,enabledPrinter:true,expectedRevision:0});
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},Date.now(),'simulation');
 const orderId=randomUUID();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`${ws.id}/${device.id}/${orderId}/one.jpg`]},Date.now(),'simulation');
 const server=createApp({store,miniappAuth:auth,...options}).listen(0,'127.0.0.1');await once(server,'listening');
 const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}/api/customer`;
 const call=(path:string,token?:string,body?:unknown)=>fetch(base+path,{method:body===undefined?'GET':'POST',headers:{...(token?{Authorization:`Bearer ${token}`}:{ }),...(body===undefined?{}:{'Content-Type':'application/json'})},...(body===undefined?{}:{body:JSON.stringify(body)})});
 const login=async(provider='wechat',code=`alice:${randomUUID()}`)=>{const response=await call('/login',undefined,{provider,code});assert.equal(response.status,200);return await response.json() as {token:string;customerId:string;provider:string;expiresAt:number};};
 return {store,actor,device,orderId,base,call,login,close:async()=>{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}};
}

test('miniapp API accepts verified platform sessions only, rejects replay and restores permanent ownership after logout',async()=>{
 const f=await fixture();try {
  const config=await (await f.call('/config')).json() as {providers:{wechat:boolean};paymentMode:string};assert.equal(config.providers.wechat,true);assert.equal(config.paymentMode,'simulation');
  const browser=f.store.customerPrint.createCustomer();assert.equal((await fetch(f.base+'/me',{headers:{Cookie:`customer_session=${browser.token}`}})).status,401);
  assert.equal((await f.call('/me',browser.token)).status,401);
  assert.equal((await f.call('/login',undefined,{provider:'wechat',code:'alice:claim',subject:'victim'})).status,422);
  const user=await f.login('wechat','alice:code');assert.equal(user.provider,'wechat');
  assert.equal((await f.call('/login',undefined,{provider:'wechat',code:'alice:code'})).status,409);
  const claim=f.store.customerPrint.issueAlbumClaim(f.actor,f.orderId);assert.equal((await f.call('/claims',user.token,{token:claim.token})).status,200);
  const other=await f.login('alipay','alice:otherplatform');assert.notEqual(user.customerId,other.customerId);assert.equal((await f.call(`/albums/${f.orderId}`,other.token)).status,404);
  assert.equal((await f.call(`/albums/${f.orderId}/payment`,user.token,{requestKey:randomUUID(),provider:'alipay',amountMinor:1})).status,422);
  const paid=await f.call(`/albums/${f.orderId}/payment`,user.token,{requestKey:randomUUID()});assert.equal(paid.status,200);const request=await paid.json() as {id:string};f.store.customerPrint.processPayment(request.id);
  const payment=f.store.workflows.summary(f.actor.workspaceId,f.orderId).channelPayments[0]!;assert.equal(payment.provider,'wechat');assert.equal(payment.amountMinor,2500);
  assert.equal((await f.call('/logout',user.token,{})).status,204);assert.equal((await f.call('/me',user.token)).status,401);
  const again=await f.login('wechat','alice:newcode');assert.equal(again.customerId,user.customerId);assert.equal((await f.call(`/albums/${f.orderId}`,again.token)).status,200);
  const printer=f.store.customerPrint.issuePrinterCode(f.actor,f.device.id),key=randomUUID();assert.equal((await f.call(`/printers/${printer.token}/print`,again.token,{orderId:f.orderId,requestKey:key})).status,200);assert.equal((await f.call(`/printers/${printer.token}/print`,again.token,{orderId:f.orderId,requestKey:key})).status,200);assert.equal(f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.attempts.length,1);
 } finally {await f.close();}
});

test('miniapp photo signing rechecks exact Bearer session after await',async()=>{
 let revoke=()=>{};const f=await fixture({photoSigner:async()=>{revoke();return 'https://private.example/photo?signature=private';}});try{
  const user=await f.login();f.store.customerPrint.claimAlbum(user.customerId,f.store.customerPrint.issueAlbumClaim(f.actor,f.orderId).token);
  revoke=()=>f.store.customerIdentity.revoke(user.token);
  const response=await f.call(`/albums/${f.orderId}/photos/0`,user.token);assert.equal(response.status,401);assert.doesNotMatch(await response.text(),/signature|private.example/);
 }finally{await f.close();}
});

test('miniapp account linking needs both authenticated accounts and initiator confirmation',async()=>{
 const f=await fixture();try{
  const owner=await f.login('wechat','owner:1'),joining=await f.login('alipay','joining:1'),stranger=await f.login('wechat','stranger:1');
  f.store.customerPrint.claimAlbum(joining.customerId,f.store.customerPrint.issueAlbumClaim(f.actor,f.orderId).token);
  const ticket=await (await f.call('/links',owner.token,{})).json() as {id:string;token:string};
  assert.equal((await f.call('/links/join',undefined,{token:ticket.token})).status,401);
  assert.equal((await f.call('/links/join',joining.token,{token:ticket.token})).status,200);
  assert.equal((await f.call(`/albums/${f.orderId}`,owner.token)).status,404);
  assert.equal((await f.call(`/links/${ticket.id}/confirm`,stranger.token,{})).status,404);
  assert.equal((await f.call(`/links/${ticket.id}/confirm`,joining.token,{})).status,404);
  assert.equal((await f.call(`/links/${ticket.id}/confirm`,owner.token,{})).status,200);
  assert.equal((await f.call('/me',joining.token)).status,401);
  const relogin=await f.login('alipay','joining:2');assert.equal(relogin.customerId,owner.customerId);assert.equal((await f.call(`/albums/${f.orderId}`,relogin.token)).status,200);
 }finally{await f.close();}
});

test('miniapp login refuses unconfigured providers without creating sessions or exposing adapter errors',async()=>{
 const f=await fixture({miniappAuth:{configured:()=>false,exchange:async()=>{throw new Error('must not execute');}}});try{
  const result=await f.call('/login',undefined,{provider:'wechat',code:'code'});assert.equal(result.status,503);assert.doesNotMatch(await result.text(),/must not execute/);
 }finally{await f.close();}
});


test('miniapp login reserves a code before awaiting provider verification and rejects non-JSON bodies',async()=>{
 let release!:(value:{provider:'wechat';appId:string;subject:string})=>void,started!:()=>void;
 const ready=new Promise<void>(resolve=>{started=resolve;});
 const f=await fixture({miniappAuth:{configured:()=>true,exchange:async()=>{started();return await new Promise(resolve=>{release=resolve;});}}});
 try {
  const pending=f.call('/login',undefined,{provider:'wechat',code:'single-code'});await ready;
  const replay=await f.call('/login',undefined,{provider:'wechat',code:'single-code'});assert.equal(replay.status,409);
  release({provider:'wechat',appId:'app',subject:'verified-user'});assert.equal((await pending).status,200);
  const form=await fetch(f.base+'/login',{method:'POST',body:new URLSearchParams({provider:'wechat',code:'another-code'})});assert.equal(form.status,415);
 }finally{await f.close();}
});
