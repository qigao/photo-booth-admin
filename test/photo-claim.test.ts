import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import type { AddressInfo } from 'node:net';
import sharp from 'sharp';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { Thumbnails } from '../src/thumbnails.js';
import { photoHttpTimeout } from '../src/order-photos.js';
function fixture(){const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Photos'),actor=store.createUser({email:'claim-test@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'}),location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Private machine',serial:'CLAIM-TEST',model:'Mini',locationId:location.id}),orderId=randomUUID();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`${ws.id}/${device.id}/${orderId}/demo.png`]});return {store,actor,ws,orderId};}
test('anonymous order-only claim access signs on demand and blocks revocation during async work',async()=>{
 const {store,actor,ws,orderId}=fixture();let signed=0,ttl=0,release:(()=>void)|undefined;let pause=false;
 const png=await sharp({create:{width:2,height:2,channels:3,background:'red'}}).png().toBuffer();
 const server=createApp({store,photoSigner:async(_key,lifetime)=>{signed++;ttl=lifetime!;if(pause)await new Promise<void>(r=>{release=r;});return 'https://storage.example/photo?signature=PRIVATE-SIGNATURE';},photoReader:async()=>({body:png,contentType:'image/png'})}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 try{
  const issued=store.photoDelivery.issue(actor,orderId,{download:true});const url=base+'/claim/'+issued.token;
  const page=await fetch(url);assert.equal(page.status,200);const html=await page.text();assert.match(html,/<dialog/);assert.doesNotMatch(html,/Private machine|2500|claim-test@|PRIVATE-SIGNATURE/);assert.equal(signed,0);assert.equal(page.headers.get('cache-control'),'no-store');
  assert.equal((await fetch(url+'/photos/0/thumbnail')).status,200);assert.equal((await fetch(url+'/photos/0/preview')).status,200);assert.equal((await fetch(url+'/photos/1/preview')).status,404);
  const download=await fetch(url+'/photos/0/download',{redirect:'manual'});assert.equal(download.status,303);assert.equal(ttl,60);
  pause=true;const pending=fetch(url+'/photos/0/download',{redirect:'manual'});while(!release)await new Promise(r=>setTimeout(r,5));store.photoDelivery.revoke(actor,issued.claim.id);release();assert.equal((await pending).status,404);assert.equal((await fetch(url)).status,404);
  assert.doesNotMatch(JSON.stringify(store.audit(ws.id)),new RegExp(issued.token+'|PRIVATE-SIGNATURE'));
  const view=store.photoDelivery.issue(actor,orderId,{download:false});assert.equal((await fetch(base+'/claim/'+view.token+'/photos/0/download',{redirect:'manual'})).status,404);
  store.orders.beginCollectionDelete(actor,orderId);assert.equal((await fetch(base+'/claim/'+view.token+'/photos/0/thumbnail')).status,404);
 }finally{await new Promise<void>(r=>server.close(()=>r()));store.close();}
});

test('thumbnail invalidation prevents in-flight regeneration from entering cache',async()=>{
 const png=await sharp({create:{width:2,height:2,channels:3,background:'red'}}).png().toBuffer();let release:(()=>void)|undefined,calls=0;
 const thumbnails=new Thumbnails(async()=>{calls++;if(calls===1)await new Promise<void>(r=>{release=r;});return {body:png,contentType:'image/png'};});
 const first=thumbnails.get('key');while(!release)await new Promise(r=>setTimeout(r,1));thumbnails.invalidate('key');release();await first;await thumbnails.get('key');assert.equal(calls,2);thumbnails.invalidate('key');await thumbnails.get('key');assert.equal(calls,3);
});

test('photo HTTP timeout is bounded independently of claim and signature lifetime',()=>{const old=process.env.FRAME_PHOTO_HTTP_TIMEOUT_MS;try{delete process.env.FRAME_PHOTO_HTTP_TIMEOUT_MS;assert.equal(photoHttpTimeout(),15000);process.env.FRAME_PHOTO_HTTP_TIMEOUT_MS='30000';assert.equal(photoHttpTimeout(),30000);for(const value of ['0','999','120001','Infinity','1.5']){process.env.FRAME_PHOTO_HTTP_TIMEOUT_MS=value;assert.throws(()=>photoHttpTimeout());}}finally{if(old===undefined)delete process.env.FRAME_PHOTO_HTTP_TIMEOUT_MS;else process.env.FRAME_PHOTO_HTTP_TIMEOUT_MS=old;}});


test('public previews recheck issuer grants after async storage and guessed claims are rate limited',async()=>{
 const {store,actor,ws,orderId}=fixture();const staff=store.createUser({email:'claim-staff@test.com',passwordHash:'unused',workspaceId:ws.id,role:'viewer'});store.memberships.setMember(actor,staff.id,'manager',null);
 let release:(()=>void)|undefined;
 const server=createApp({store,photoReader:async()=>{await new Promise<void>(r=>{release=r;});return {body:new Uint8Array([1]),contentType:'image/png'};}}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 try{
  const {token}=store.photoDelivery.issue(staff,orderId,{download:false});const pending=fetch(base+'/claim/'+token+'/photos/0/preview');while(!release)await new Promise(r=>setTimeout(r,5));store.memberships.setMember(actor,staff.id,'viewer',null);release();assert.equal((await pending).status,404);
  let status=0;for(let i=0;i<240;i++)status=(await fetch(base+'/claim/'+String(i).padStart(43,'a'))).status;assert.equal(status,429);
  assert.doesNotMatch(JSON.stringify(store.audit(ws.id)),new RegExp(token));
 }finally{await new Promise<void>(r=>server.close(()=>r()));store.close();}
});

test('HTTP retention cleanup persists interrupted tombstones and retry does not delete twice',async()=>{
 const {store,actor,ws}=fixture(),device=store.devices.list(ws.id)[0],orderId=randomUUID(),old=Date.now()-2*86400000;
 store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:old,photoCount:2,photos:[`${ws.id}/${device.id}/${orderId}/one.png`,`${ws.id}/${device.id}/${orderId}/two.png`]},old);
 const policy=store.photoDelivery.setPolicy(actor,{revision:0,claimTTLSeconds:3600,signedTTLSeconds:30,retentionDays:1});const session=store.createSession(actor.id);const deleted:string[]=[];let fail=true;
 const server=createApp({store,photoDeleter:async key=>{if(fail&&key.endsWith('two.png'))throw new Error('Storage unavailable');deleted.push(key);}}).listen(0,'127.0.0.1');await once(server,'listening');const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 const cleanup=()=>fetch(base+`/bookings/${orderId}/delivery/cleanup`,{redirect:'manual',method:'POST',headers:{Cookie:`frame_session=${session.token}`,'Content-Type':'application/x-www-form-urlencoded'},body:new URLSearchParams({_csrf:session.csrf,confirm:'cleanup',revision:String(policy.revision)})});
 try{
  assert.equal((await cleanup()).status,503);assert.equal(store.orders.get(ws.id,orderId).collectionState,'pending');assert.equal(store.orders.get(ws.id,orderId).photoStates[0],'deleted');assert.throws(()=>store.photoDelivery.hold(actor,orderId,true,'Hold after deletion'));
  fail=false;assert.equal((await cleanup()).status,303);assert.equal(store.orders.get(ws.id,orderId).collectionState,'deleted');assert.equal(deleted.length,2);assert.equal(new Set(deleted).size,2);
 }finally{await new Promise<void>(r=>server.close(()=>r()));store.close();}
});


test('thumbnail deletion also invalidates work waiting for a generation slot',async()=>{
 const png=await sharp({create:{width:2,height:2,channels:3,background:'red'}}).png().toBuffer();let release!:()=>void;const gate=new Promise<void>(r=>{release=r;});const calls=new Map<string,number>();
 const thumbnails=new Thumbnails(async key=>{calls.set(key,(calls.get(key)??0)+1);if(key!=='queued')await gate;return {body:png,contentType:'image/png'};});
 const one=thumbnails.get('one'),two=thumbnails.get('two'),queued=thumbnails.get('queued');thumbnails.invalidate('queued');release();await Promise.all([one,two,queued]);await thumbnails.get('queued');assert.equal(calls.get('queued'),2);
});
