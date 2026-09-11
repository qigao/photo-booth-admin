import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { join } from 'node:path';
import express from 'express';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { installCustomerPrintRoutes } from '../src/customer-print-routes.js';
import { RegistryError } from '../src/devices/types.js';
import { legacyRoot } from '../src/paths.js';

function fixture(){
 const store=new PlatformStore(':memory:'),workspace=store.createWorkspace('Customer HTTP'),actor=store.createUser({email:'customer-http@example.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'}),location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Printer',serial:randomUUID(),model:'Mini',locationId:location.id});
 store.customerPrint.saveSettings(actor,device.id,{mode:'deferred',copies:2,enabledPrinter:true,expectedRevision:store.customerPrint.settings(actor,device.id).revision});
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1',printProtocol:1},Date.now(),'simulation');
 const orderId=randomUUID();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`${workspace.id}/${device.id}/${orderId}/one.png`]},Date.now(),'simulation');
 const customer=store.customerPrint.createCustomer(),claim=store.customerPrint.issueAlbumClaim(actor,orderId);store.customerPrint.claimAlbum(customer.id,claim.token);
 return {store,actor,device,orderId,customer};
}
test('customer routes isolate sessions, reject CSRF and cross-origin requests, and recheck session after photo reads',async()=>{
 const f=fixture();let reads=0,revoke=false;const app=createApp({store:f.store,photoReader:async()=>{reads++;if(revoke)f.store.customerPrint.revokeCustomer(f.customer.token);return {body:Buffer.from('private-photo'),contentType:'image/png'};}}),server=app.listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,album=`${base}/customer/albums/${f.orderId}`,headers={Cookie:`customer_session=${f.customer.token}`};
 try{
  const landing=await fetch(base+'/customer');assert.equal(landing.status,200);assert.ok(!landing.headers.get('set-cookie')?.includes('customer_session='));
  assert.equal((await fetch(album)).status,401);assert.equal(reads,0);
  const stranger=f.store.customerPrint.createCustomer();assert.equal((await fetch(album,{headers:{Cookie:`customer_session=${stranger.token}`}})).status,404);
  assert.equal((await fetch(album+'/photos/0',{headers:{Cookie:`frame_session=${f.store.createSession(f.actor.id).token}`}})).status,401);
  const body=new URLSearchParams({_csrf:f.customer.csrf,provider:'paypal',requestKey:randomUUID()});
  assert.equal((await fetch(album+'/payment',{method:'POST',headers:{...headers,Origin:'https://attacker.example'},body})).status,403);
  assert.equal((await fetch(album+'/payment',{method:'POST',headers,body:new URLSearchParams({provider:'paypal',requestKey:randomUUID()})})).status,403);
  assert.equal((await fetch(album+'/payment',{method:'POST',headers:{...headers,'Sec-Fetch-Site':'cross-site'},body})).status,403);
  assert.equal(f.store.customerPrint.pendingPayments().length,0);
  const photo=await fetch(album+'/photos/0',{headers});assert.equal(photo.status,200);assert.equal(await photo.text(),'private-photo');assert.equal(photo.headers.get('cache-control'),'no-store');
  revoke=true;const revoked=await fetch(album+'/photos/0',{headers});assert.equal(revoked.status,401);assert.ok(!(await revoked.text()).includes('private-photo'));
  assert.equal((await fetch(base+`/device-print/${f.orderId}/unknown/materials`)).status,401);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));f.store.close();}
});

test('device materials reauthenticate after asynchronous signing and never leak URLs after revocation',async()=>{
 const f=fixture(),credential=f.store.devices.issueCredential(f.actor,f.device.id),payment=f.store.customerPrint.requestPayment(f.customer.id,f.orderId,'paypal',randomUUID());f.store.customerPrint.processPayment(payment.id);
 const printer=f.store.customerPrint.issuePrinterCode(f.actor,f.device.id),attempt=f.store.customerPrint.requestPrint(f.customer.id,f.orderId,printer.token,randomUUID());
 const command=f.store.printJobs.commands(f.device,'simulation')[0]!;assert.ok(command);assert.equal(f.store.printJobs.forwarded(f.device,'simulation',command),true);
 const app=express();app.set('view engine','ejs');app.set('views',join(legacyRoot,'views'));app.use(express.urlencoded({extended:false}));let signed=0;
 installCustomerPrintRoutes(app,f.store,async()=>{signed++;f.store.devices.revokeCredential(f.actor,f.device.id);return 'https://private.example/photo?signature=secret';},undefined,false,()=>{const device=f.store.devices.authenticate(f.device.id,credential);if(!device)throw new RegistryError(401,'Unavailable');return {device,source:'simulation'};});
 const server=app.listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 try{const result=await fetch(`${base}/device-print/${f.orderId}/${attempt.id}/materials`);assert.equal(signed,1);assert.equal(result.status,401);assert.doesNotMatch(await result.text(),/signature|private\.example/);}finally{await new Promise<void>(resolve=>server.close(()=>resolve()));f.store.close();}
});

test('application material endpoint accepts only the current target Basic credential',async()=>{
 const f=fixture(),credential=f.store.devices.issueCredential(f.actor,f.device.id),payment=f.store.customerPrint.requestPayment(f.customer.id,f.orderId,'paypal',randomUUID());f.store.customerPrint.processPayment(payment.id);
 const printer=f.store.customerPrint.issuePrinterCode(f.actor,f.device.id),attempt=f.store.customerPrint.requestPrint(f.customer.id,f.orderId,printer.token,randomUUID());
 const command=f.store.printJobs.commands(f.device,'simulation')[0]!;assert.ok(command);assert.equal(f.store.printJobs.forwarded(f.device,'simulation',command),true);
 let signed=0;const server=createApp({store:f.store,photoSigner:async()=>{signed++;return 'https://private.example/photo?signature=short-lived';}}).listen(0,'127.0.0.1');await once(server,'listening');const url=`http://127.0.0.1:${(server.address() as AddressInfo).port}/device-print/${f.orderId}/${attempt.id}/materials`;
 const headers=(secret:string)=>({Authorization:`Basic ${Buffer.from(`${f.device.id}:${secret}`).toString('base64')}`});
 try{
  assert.equal((await fetch(url)).status,401);assert.equal((await fetch(url,{headers:headers('wrong')})).status,401);assert.equal(signed,0);
  const response=await fetch(url,{headers:headers(credential)});assert.equal(response.status,200);const data=await response.json() as {expiresInSeconds:number;materials:{index:number;url:string}[]};assert.equal(data.expiresInSeconds,60);assert.deepEqual(data.materials,[{index:0,url:'https://private.example/photo?signature=short-lived'}]);assert.equal(signed,1);
  f.store.devices.revokeCredential(f.actor,f.device.id);assert.equal((await fetch(url,{headers:headers(credential)})).status,401);assert.equal(signed,1);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));f.store.close();}
});
