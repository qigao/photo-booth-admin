import assert from 'node:assert/strict';
import { test } from 'node:test';
import { once } from 'node:events';
import { sharePhotoReads } from '../src/photo-reads.js';
import type { PhotoReader } from '../src/order-photos.js';

test('overlapping reads share one transfer, but completed photos are not retained', async () => {
  let calls = 0;
  let finish!: (value: Awaited<ReturnType<PhotoReader>>) => void;
  const reader = sharePhotoReads(async () => { calls++; return new Promise(resolve => { finish = resolve; }); });
  const first = reader('dealer/order/photo'), second = reader('dealer/order/photo');
  await Promise.resolve();
  assert.equal(calls, 1);
  finish({ body: Buffer.from('first'), contentType: 'image/png' });
  assert.deepEqual(await first, await second);
  const later = reader('dealer/order/photo');
  await Promise.resolve();
  assert.equal(calls, 2);
  finish({ body: Buffer.from('updated'), contentType: 'image/png' });
  assert.equal(Buffer.from((await later).body).toString(), 'updated');
});

test('failed reads can retry and unique pending reads have bounded admission', async () => {
  let fail = true;
  const retry = sharePhotoReads(async () => {
    if (fail) throw new Error('storage unavailable');
    return { body: Buffer.from('ok'), contentType: 'image/png' };
  });
  await assert.rejects(retry('key'), /storage unavailable/);
  fail = false;
  assert.equal(Buffer.from((await retry('key')).body).toString(), 'ok');
  const finishes: (() => void)[] = [];
  const bounded = sharePhotoReads(async () => {
    await new Promise<void>(resolve => finishes.push(resolve));
    return { body: Buffer.from('ok'), contentType: 'image/png' };
  });
  const pending = Array.from({ length: 16 }, (_, i) => bounded(String(i)));
  const same = bounded('0');
  await assert.rejects(bounded('overflow'), /Photo reads are busy/);
  finishes.forEach(finish => finish());
  await Promise.all([...pending, same]);
});


for (const revokedPath of ['thumbnail','preview']) test(`shared reads reject a revoked ${revokedPath} session independently`, async () => {
  const { PlatformStore } = await import('../src/store.js');
  const { createApp } = await import('../src/app.js');
  const { default: sharp } = await import('sharp');
  const store = new PlatformStore(':memory:');
  const actor = store.createUser({ email:'shared@test.com',passwordHash:'unused',role:'admin',workspaceId:store.createWorkspace('Shared reads').id });
  const location = store.devices.addLocation(actor,{name:'Shop'});
  const device = store.devices.register(actor,{name:'Booth',serial:'SHARED',model:'Mini',locationId:location.id});
  store.orders.ingest(device,{orderId:'shared',transactionId:'shared',amountMinor:100,currency:'CNY',paidAt:Date.now(),photoCount:1,photos:[`${actor.workspaceId}/${device.id}/shared/one.png`]},'device',Date.now());
  const png=await sharp({create:{width:8,height:8,channels:3,background:'red'}}).png().toBuffer();
  let finish!:()=>void, calls=0, seen=0, both!:()=>void;
  const arrived=new Promise<void>(resolve=>{both=resolve;});
  const gate=new Promise<void>(resolve=>{finish=resolve;});
  const server=createApp({store,photoReader:async()=>{calls++;await gate;return {body:png,contentType:'image/png'};}}).listen(0,'127.0.0.1');
  server.on('request',()=>{if(++seen===2)both();});
  await once(server,'listening');
  const address=server.address();assert.ok(address&&typeof address!=='string');
  const base=`http://127.0.0.1:${address.port}/bookings/shared/photos/0`;
  const keep=store.createSession(actor.id),revoke=store.createSession(actor.id);
  try {
    const original=fetch(base+(revokedPath==='thumbnail'?'/preview':'/thumbnail'),{headers:{Cookie:`frame_session=${keep.token}`}});
    const thumbnail=fetch(base+'/'+revokedPath,{headers:{Cookie:`frame_session=${revoke.token}`}});
    await arrived;
    assert.equal(calls,1);
    store.revokeSession(revoke.token);finish();
    const [a,b]=await Promise.all([original,thumbnail]);
    assert.equal(a.status,200);assert.equal(b.status,401);
    const content=Buffer.from(await a.arrayBuffer());
    if(revokedPath==='thumbnail')assert.deepEqual(content,png);else assert.equal((await sharp(content).metadata()).format,'webp');
    store.orders.beginDelete(actor,'shared',0);
    assert.equal((await fetch(base+'/preview',{headers:{Cookie:`frame_session=${keep.token}`}})).status,410);
    assert.equal(calls,1);
  } finally {finish();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
