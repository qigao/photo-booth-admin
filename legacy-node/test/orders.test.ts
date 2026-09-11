import sharp from 'sharp';
import { Thumbnails } from '../src/thumbnails.js';
import { spawnSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { configuredPhotoSigner } from '../src/order-photos.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { connectAsync } from 'mqtt';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';
function setup(file=':memory:') {
 const store=new PlatformStore(file);const workspace=store.createWorkspace('Orders');
 const actor=store.createUser({email:'admin@example.com',passwordHash:'test',workspaceId:workspace.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Store'});
 const device=store.devices.register(actor,{name:'=Machine <script>bad</script>',serial:'ORDERS',model:'Mini',locationId:location.id});
 const event={v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:Date.now()-1000,photoCount:2,photos:[] as string[]};
 const key=(name:string)=>`${workspace.id}/${device.id}/${event.orderId}/${name}.jpg`;
 return {store,actor,device,event,key};
}
test('MQTT order snapshots deduplicate revenue and append photos atomically',()=>{
 const {store,actor,device,event,key}=setup();
 try {
  assert.equal(store.telemetry.ingest(device,event),true);assert.equal(store.telemetry.ingest(device,event),false);
  assert.equal(store.telemetry.ingest(device,{...event,id:randomUUID()}),false);
  assert.equal(store.telemetry.ingest(device,{...event,id:randomUUID(),photos:[key('1')]}),true);
  assert.equal(store.telemetry.ingest(device,{...event,id:randomUUID(),photos:[key('1'),key('2')]}),true);
  assert.equal(store.telemetry.ingest(device,{...event,id:randomUUID(),photos:[key('1')]}),false);
  assert.equal(store.orders.get(actor.workspaceId,event.orderId).photos.length,2);
  assert.equal(store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'payment',transactionId:event.transactionId,amountMinor:event.amountMinor,currency:event.currency,occurredAt:event.paidAt}),false);
  assert.equal(store.analytics.report(actor.workspaceId,{source:'device'}).revenueMinor,2500);
  const retry=randomUUID();assert.throws(()=>store.telemetry.ingest(device,{...event,id:retry,amountMinor:3000}),/Conflicting/);
  assert.equal(store.telemetry.ingest(device,{...event,id:retry}),false);
  assert.throws(()=>store.telemetry.ingest(device,{...event,id:randomUUID(),photos:[key('other')]}),/Conflicting/);
  assert.throws(()=>store.telemetry.ingest(device,{...event,id:randomUUID(),orderId:randomUUID()}));
  assert.equal(store.orders.list(actor.workspaceId,{}).total,1);
  for(const patch of [{photoCount:21},{photoCount:-1},{photoCount:1.5},{amountMinor:'2500'},{paidAt:Date.now()+400000},{photos:['https://evil.example/x']},{photos:[key('../bad')]},{photos:[key('1'),key('1')]},{deviceId:randomUUID()},{photos:[key('1'),key('2'),key('3')]}]) assert.throws(()=>store.telemetry.ingest(device,{...event,id:randomUUID(),...patch}));
  assert.throws(()=>store.telemetry.ingest(device,{...event,id:randomUUID(),photos:[`${randomUUID()}/${device.id}/${event.orderId}/a.jpg`]}),/belong/);
  assert.throws(()=>store.orders.get('foreign',event.orderId),/not found/);
  assert.equal(store.orders.list(actor.workspaceId,{source:'simulation'}).total,0);assert.equal(store.orders.list(actor.workspaceId,{currency:'USD'}).total,0);
  store.devices.deleteDevice(actor,device.id);assert.equal(store.orders.get(actor.workspaceId,event.orderId).amountMinor,2500);
 } finally {store.close();}
});
test('orders arrive over MQTT WS and photos require scoped session before signing',{timeout:10000},async()=>{
 const {store,actor,device,event,key}=setup();const signed:string[]=[];
 const server=createServer(createApp({store,photoSigner:async key=>{signed.push(key);return 'https://example.s3.amazonaws.com/photo?test-signature=hidden';}}));
 const runtime=await attachRuntime(server,store,{tickMs:20});await new Promise<void>(resolve=>server.listen(0,'127.0.0.1',resolve));
 const port=(server.address() as AddressInfo).port;const base=`http://127.0.0.1:${port}`;
 const credential=store.devices.issueCredential(actor,device.id);
 const client=await connectAsync(`ws://127.0.0.1:${port}/mqtt`,{username:device.id,clientId:device.id,password:credential,protocolVersion:4,keepalive:10,clean:true,reconnectPeriod:0});
 try {
  const topic=`v1/${actor.workspaceId}/devices/${device.id}/events`;
  await client.publishAsync(topic,JSON.stringify({...event,photos:[key('1'),key('2')]}),{qos:1});
  assert.equal(store.orders.list(actor.workspaceId,{}).total,1);
  assert.ok(store.telemetry.traffic(actor.workspaceId).some(e=>e.type==='order'));
  assert.ok(store.telemetry.traffic(actor.workspaceId).every(e=>!e.summary.includes('.jpg')));
  const viewer=store.createUser({email:'viewer@example.com',passwordHash:'test',role:'viewer',workspaceId:actor.workspaceId});const session=store.createSession(viewer.id);const headers={Cookie:`frame_session=${session.token}`};
  const photo=`/bookings/${event.orderId}/photos/0`;
  assert.equal((await fetch(base+photo,{redirect:'manual'})).status,303);assert.equal(signed.length,0);
  const page=await(await fetch(base+'/bookings',{headers})).text();assert.match(page,/&lt;script&gt;/);assert.doesNotMatch(page,/New booking|Event \/ Client|Booth models/);
  const detail=await(await fetch(base+`/bookings/${event.orderId}`,{headers})).text();assert.match(detail,/<dialog/);assert.ok(detail.includes(key('1')));assert.doesNotMatch(detail,/test-signature/);
  const response=await fetch(base+photo,{headers,redirect:'manual'});assert.equal(response.status,303);assert.equal(response.headers.get('cache-control'),'no-store');assert.equal(response.headers.get('referrer-policy'),'no-referrer');assert.deepEqual(signed,[key('1')]);
  const foreign=store.createUser({email:'foreign@example.com',passwordHash:'test',role:'viewer',workspaceId:store.createWorkspace('Other').id});const other=store.createSession(foreign.id);
  assert.equal((await fetch(base+photo,{headers:{Cookie:`frame_session=${other.token}`},redirect:'manual'})).status,404);assert.equal(signed.length,1);
  assert.equal((await fetch(base+`/bookings/${event.orderId}/photos/99`,{headers})).status,404);
  const csv=await(await fetch(base+'/export.csv',{headers})).text();assert.ok(csv.includes(event.orderId));assert.ok(csv.includes(device.id));assert.ok(!csv.includes('hidden'));
  const noPhotos={...event,id:randomUUID(),orderId:randomUUID(),transactionId:randomUUID(),photoCount:0,photos:[]};store.telemetry.ingest(device,noPhotos);
  const photoExport=await(await fetch(base+'/export.csv?origin=photos',{headers})).text();assert.ok(photoExport.includes(event.orderId));assert.ok(!photoExport.includes(noPhotos.orderId));
  const contextual=await(await fetch(base+`/bookings/${event.orderId}?origin=photos&q=Machine&source=device`,{headers})).text();assert.match(contextual,/data-return-url="\/photos\?/);assert.match(contextual,/q=Machine/);
  assert.equal((await fetch(base+'/booths',{headers,redirect:'manual'})).headers.get('location'),'/photos');
 }finally{await client.endAsync(true);await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('orders survive database restart with stable pages and no legacy booking conversion',async()=>{
 const directory=await mkdtemp(join(tmpdir(),'order-persist-'));const file=join(directory,'db.sqlite');const {store,actor,device,event}=setup(file);
 try {
  store.addBooking(actor,{name:'Legacy event',email:'legacy@example.com',date:'2026-09-09',booth:'Mini',amount:900});
  for(let i=0;i<53;i++)store.telemetry.ingest(device,{...event,id:randomUUID(),orderId:randomUUID(),transactionId:randomUUID()});
  store.close();const restarted=new PlatformStore(file);
  try {
   const first=restarted.orders.list(actor.workspaceId,{}),second=restarted.orders.list(actor.workspaceId,{page:'2'});
   assert.equal(first.total,53);assert.equal(first.rows.length,50);assert.equal(second.rows.length,3);
   assert.equal(new Set([...first.rows,...second.rows].map(r=>r.orderId)).size,53);
   assert.equal(restarted.bookings(actor.workspaceId).length,1);
   assert.equal(restarted.orders.list('foreign',{}).total,0);
   assert.throws(()=>restarted.orders.list(actor.workspaceId,{page:'3'}),/out of range/);
  } finally {restarted.close();}
 } finally {await rm(directory,{recursive:true,force:true});}
});
test('RustFS signing uses configured HTTPS path-style endpoint and 60-second expiry',async()=>{
 const config={FRAME_S3_ENDPOINT:'https://files.my-photo.xyz',FRAME_S3_FORCE_PATH_STYLE:'true',FRAME_PHOTO_BUCKET:'test-bucket',AWS_REGION:'us-east-1',AWS_ACCESS_KEY_ID:'test-access',AWS_SECRET_ACCESS_KEY:'test-secret'};
 const old=Object.fromEntries(Object.keys(config).map(k=>[k,process.env[k]]));Object.assign(process.env,config);
 try {
  const signer=configuredPhotoSigner()!;const url=new URL(await signer('workspace/device/order/photo.jpg'));
  assert.equal(url.origin,config.FRAME_S3_ENDPOINT);assert.equal(url.pathname,'/test-bucket/workspace/device/order/photo.jpg');assert.equal(url.searchParams.get('X-Amz-Expires'),'60');
  assert.equal(url.searchParams.get('response-content-disposition'),'attachment');
  process.env.FRAME_S3_ENDPOINT='http://files.my-photo.xyz';assert.throws(configuredPhotoSigner,/HTTPS/);
 }finally{for(const [k,v] of Object.entries(old)){if(v===undefined)delete process.env[k];else process.env[k]=v;}}
});

test('order demo rejects remote plaintext MQTT before database or credential changes',async()=>{
 const directory=await mkdtemp(join(tmpdir(),'order-cli-'));const file=join(directory,'never-created.sqlite');
 try {
  const result=spawnSync(process.execPath,['--import','tsx','legacy-node/src/order-demo.ts','admin@example.com'],{encoding:'utf8',env:{...process.env,FRAME_DATABASE:file,FRAME_MQTT_URL:'ws://example.com/mqtt'}});
  assert.notEqual(result.status,0);assert.match(result.stderr,/Use WSS/);assert.equal(existsSync(file),false);
 }finally{await rm(directory,{recursive:true,force:true});}
});

test('gallery previews and deletion enforce roles, confirmation and durable replay-safe state',async()=>{
 const {store,actor,device,event,key}=setup();store.telemetry.ingest(device,{...event,photos:[key('1'),key('2')]});
 let fail=true,calls=0,signHook=()=>{};
 const app=createApp({store,photoSigner:async()=>{signHook();return 'https://example.com/photo';},photoReader:async()=>({body:Buffer.from('<svg/>'),contentType:'image/svg+xml'}),photoDeleter:async()=>{calls++;if(fail)throw new Error('Storage unavailable');}});
 const server=app.listen(0,'127.0.0.1');await new Promise<void>(resolve=>server.once('listening',resolve));const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 const admin=store.createSession(actor.id);const viewer=store.createUser({email:'photo-viewer@example.com',passwordHash:'test',role:'viewer',workspaceId:actor.workspaceId});const read=store.createSession(viewer.id);
 const path=`/bookings/${event.orderId}/photos/0`;
 const request=(url:string,session:typeof admin,body?:Record<string,string>)=>fetch(base+url,{headers:{Cookie:`frame_session=${session.token}`},redirect:'manual',...(body?{method:'POST',body:new URLSearchParams(body)}:{})});
 try {
  const gallery=await(await request('/photos',read)).text();assert.match(gallery,/booth-grid photo-gallery/);assert.match(gallery,/class="card booth-card"/);assert.match(gallery,/\/thumbnail/);
  const preview=await request(path+'/preview',read);assert.equal(preview.status,200);assert.match(preview.headers.get('content-security-policy')!,/sandbox/);assert.equal(preview.headers.get('cache-control'),'no-store');
  const view=await(await request(`/bookings/${event.orderId}`,read)).text();assert.doesNotMatch(view,/Confirm delete/);
  assert.equal((await request(path+'/delete',read,{_csrf:read.csrf,confirm:'delete'})).status,403);
  assert.equal((await request(path+'/delete',admin,{confirm:'delete'})).status,403);
  assert.equal((await request(path+'/delete',admin,{_csrf:admin.csrf})).status,422);assert.equal(calls,0);
  assert.equal((await request(path+'/delete',admin,{_csrf:admin.csrf,confirm:'delete',origin:'photos'})).status,303);
  assert.equal(store.orders.get(actor.workspaceId,event.orderId).photoStates[0],'pending');assert.equal((await request(path,read)).status,410);assert.equal((await request(path+'/preview',read)).status,410);
  fail=false;assert.equal((await request(path+'/delete',admin,{_csrf:admin.csrf,confirm:'delete'})).status,303);
  assert.equal(store.orders.get(actor.workspaceId,event.orderId).photoStates[0],'deleted');assert.equal(calls,2);
  await request(path+'/delete',admin,{_csrf:admin.csrf,confirm:'delete'});assert.equal(calls,2);
  store.telemetry.ingest(device,{...event,id:randomUUID(),photos:[key('1'),key('2')]});assert.equal(store.orders.get(actor.workspaceId,event.orderId).photoStates[0],'deleted');
  assert.equal(store.analytics.report(actor.workspaceId,{source:'device'}).revenueMinor,event.amountMinor);assert.equal(store.orders.get(actor.workspaceId,event.orderId).photoCount,2);
  assert.equal(store.audit(actor.workspaceId).filter(e=>e.action==='order.photo.deleted').length,1);
  signHook=()=>{store.orders.beginDelete(actor,event.orderId,1);};assert.equal((await request(`/bookings/${event.orderId}/photos/1`,read)).status,410);
  const foreign=store.createUser({email:'photo-foreign@example.com',passwordHash:'test',role:'admin',workspaceId:store.createWorkspace('Photo foreign').id});const other=store.createSession(foreign.id);
  assert.equal((await request(path+'/delete',other,{_csrf:other.csrf,confirm:'delete'})).status,404);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
test('pending photo deletion survives restart and failed audit blocks external deletion admission',async()=>{
 const directory=await mkdtemp(join(tmpdir(),'photo-state-'));const file=join(directory,'db.sqlite');const {store,actor,device,event,key}=setup(file);
 try {
  store.telemetry.ingest(device,{...event,photos:[key('1'),key('2')]});
  const audit=store.recordAudit.bind(store);store.recordAudit=()=>{throw new Error('Audit unavailable');};
  assert.throws(()=>store.orders.beginDelete(actor,event.orderId,0),/Audit unavailable/);assert.equal(store.orders.photo(actor.workspaceId,event.orderId,0).status,undefined);
  store.recordAudit=audit;store.orders.beginDelete(actor,event.orderId,0);store.close();
  const restarted=new PlatformStore(file);try {assert.equal(restarted.orders.get(actor.workspaceId,event.orderId).photoStates[0],'pending');restarted.orders.finishDelete(actor,event.orderId,0);assert.throws(()=>restarted.orders.photo(actor.workspaceId,event.orderId,0),/removed/);}finally{restarted.close();}
 }finally{await rm(directory,{recursive:true,force:true});}
});

test('collection deletion retries partially completed storage work and blocks late MQTT photos',async()=>{
 const {store,actor,device,event,key}=setup();store.telemetry.ingest(device,{...event,photos:[key('1'),key('2')]});
 let fail=true;const calls:string[]=[];
 const server=createApp({store,photoDeleter:async object=>{calls.push(object);if(object===key('2')&&fail)throw new Error('unavailable');}}).listen(0,'127.0.0.1');await new Promise<void>(resolve=>server.once('listening',resolve));const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
 const session=store.createSession(actor.id);const headers={Cookie:`frame_session=${session.token}`};const path=`/bookings/${event.orderId}/collection/delete`;
 const remove=(confirm?:string)=>fetch(base+path,{headers,method:'POST',body:new URLSearchParams({_csrf:session.csrf,origin:'photos',page:'99',...(confirm?{confirm}:{})}),redirect:'manual'});
 try {
  assert.equal((await remove()).status,422);assert.equal(calls.length,0);
  assert.equal((await remove('delete-collection')).status,303);
  let order=store.orders.get(actor.workspaceId,event.orderId);assert.equal(order.collectionState,'pending');assert.equal(order.photoStates[0],'deleted');assert.equal(order.photoStates[1],'pending');
  assert.throws(()=>store.orders.photo(actor.workspaceId,event.orderId,1),/removed/);
  fail=false;const finished=await remove('delete-collection');assert.equal(finished.status,303);assert.match(finished.headers.get('location')!,/origin=photos/);assert.doesNotMatch(finished.headers.get('location')!,/page=99/);assert.deepEqual(calls,[key('1'),key('2'),key('2')]);
  assert.equal(store.orders.get(actor.workspaceId,event.orderId).collectionState,'deleted');assert.equal(store.orders.list(actor.workspaceId,{photosOnly:true}).total,0);assert.equal(store.orders.list(actor.workspaceId,{}).total,1);
  await remove('delete-collection');assert.equal(calls.length,3);
  assert.equal(store.telemetry.ingest(device,{...event,id:randomUUID(),photos:[key('1'),key('2')]}),false);
  assert.equal(store.analytics.report(actor.workspaceId,{source:'device'}).revenueMinor,event.amountMinor);
  assert.equal(store.audit(actor.workspaceId).filter(e=>e.action==='order.collection.deleted').length,1);
  const next={...event,id:randomUUID(),orderId:randomUUID(),transactionId:randomUUID(),photos:[]};store.telemetry.ingest(device,next);
  store.orders.beginCollectionDelete(actor,next.orderId);store.orders.finishCollectionDelete(actor,next.orderId);
  assert.equal(store.telemetry.ingest(device,{...next,id:randomUUID(),photos:[`${actor.workspaceId}/${device.id}/${next.orderId}/late.jpg`]}),false);
  assert.equal(store.orders.get(actor.workspaceId,next.orderId).photos.length,0);
  const viewer=store.createUser({email:'collection-reader@example.com',passwordHash:'test',role:'viewer',workspaceId:actor.workspaceId}),read=store.createSession(viewer.id);
  assert.equal((await fetch(base+path,{method:'POST',headers:{Cookie:`frame_session=${read.token}`},body:new URLSearchParams({_csrf:read.csrf,confirm:'delete-collection'})})).status,403);
 }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('independent thumbnails are resized WebP with bounded cache and deletion checks',async()=>{
 const {store,actor,device,event,key}=setup();store.telemetry.ingest(device,{...event,photos:[key('1'),key('2')]});
 const png=await sharp({create:{width:1600,height:1200,channels:3,background:'#527044'}}).png().toBuffer();let reads=0,now=0;
 const reader=async()=>{reads++;return {body:png,contentType:'image/png'};};const thumbnails=new Thumbnails(reader,()=>now);
 try {
  const [first,duplicate]=await Promise.all([thumbnails.get('one'),thumbnails.get('one')]);assert.equal(reads,1);assert.deepEqual(first,duplicate);
  const metadata=await sharp(first).metadata();assert.equal(metadata.format,'webp');assert.equal(metadata.width,640);assert.equal(metadata.height,480);assert.ok(first.length<png.length);
  await thumbnails.get('one');assert.equal(reads,1);now=61000;await thumbnails.get('one');assert.equal(reads,2);
  const invalid=new Thumbnails(async()=>({body:Buffer.from('<svg><image href="file:///secret"/></svg>'),contentType:'image/svg+xml'}));await assert.rejects(invalid.get('unsafe'),/External SVG/);
  const server=createApp({store,photoReader:reader}).listen(0,'127.0.0.1');await new Promise<void>(resolve=>server.once('listening',resolve));const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const session=store.createSession(actor.id),headers={Cookie:`frame_session=${session.token}`};const path=`/bookings/${event.orderId}/photos/0/thumbnail`;
  try {
   assert.equal((await fetch(base+path,{redirect:'manual'})).status,303);
   const response=await fetch(base+path,{headers});assert.equal(response.status,200);assert.equal(response.headers.get('content-type'),'image/webp');assert.equal(response.headers.get('cache-control'),'no-store');
   const viewer=await(await fetch(base+`/bookings/${event.orderId}`,{headers})).text();assert.match(viewer,/collectionViewer\(\[0,1\]\)/);assert.match(viewer,/Collection thumbnails/);assert.match(viewer,/Previous photo/);assert.match(viewer,/Next photo/);assert.match(viewer,/Zoom in/);assert.match(viewer,/data-full-src=/);
   store.orders.beginDelete(actor,event.orderId,0);const before=reads;assert.equal((await fetch(base+path,{headers})).status,410);assert.equal(reads,before);
   const foreign=store.createUser({email:'thumb-other@example.com',passwordHash:'test',role:'viewer',workspaceId:store.createWorkspace('Thumb other').id});const other=store.createSession(foreign.id);
   assert.equal((await fetch(base+path,{headers:{Cookie:`frame_session=${other.token}`}})).status,404);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));}
 }finally{store.close();}
});
