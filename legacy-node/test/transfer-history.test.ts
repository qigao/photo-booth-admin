import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { DatabaseSync } from 'node:sqlite';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';

function fixture() {
  const store = new PlatformStore(':memory:');
  const db = (store as unknown as {db: DatabaseSync}).db;
  const owners = ['A','B'].map(name => {
    const ws = store.createWorkspace(name);
    const actor = store.createUser({email:`${name}@history.test`,passwordHash:'test',role:'admin',workspaceId:ws.id});
    const site = store.devices.addLocation(actor,{name:`${name} site`});
    return {ws,actor,site};
  });
  const [a,b] = owners;
  const device = store.devices.register(a.actor,{name:'Original booth',serial:'HISTORY-1',model:'Mini',locationId:a.site.id});
  const now=Date.now()+120000, paidAt=now-120000, transferAt=now-60000;
  db.prepare('UPDATE devices SET created_at=? WHERE id=?').run(paidAt-10000,device.id);
  const orderId='old-order',transactionId='old-payment',key=`${a.ws.id}/${device.id}/${orderId}/private.jpg`;
  store.orders.ingest(device,{orderId,transactionId,amountMinor:1000,currency:'CNY',paidAt,photoCount:1,photos:[key]},'device',paidAt);
  store.analytics.refund(device,{transactionId:'old-refund',paymentTransactionId:transactionId,amountMinor:200,currency:'CNY',occurredAt:paidAt+1000},'device',paidAt+1000);
  store.analytics.beginObservation(paidAt);
  store.analytics.observe(now);
  db.prepare("UPDATE analytics_coverage SET end_at=? WHERE source='runtime'").run(now);
  store.analytics.heartbeat(device,'healthy','device',paidAt);
  return {store,db,a,b,device,now,paidAt,transferAt,orderId,key};
}
function transfer(f: ReturnType<typeof fixture>) {
  const {db,a,b,device,paidAt,transferAt}=f;
  if(db.prepare("SELECT 1 FROM sqlite_master WHERE name='device_ownership_history'").get()) {
    if (!db.prepare('SELECT 1 FROM device_ownership_history WHERE device_id=? AND workspace_id=?').get(device.id,a.ws.id)) db.prepare('INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES (?,?,?,?,?,?)').run(device.id,a.ws.id,a.site.id,'Original booth',device.serial,paidAt-10000);
    db.prepare('UPDATE device_ownership_history SET end_at=? WHERE device_id=? AND workspace_id=?').run(transferAt,device.id,a.ws.id);
    db.prepare('INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES (?,?,?,?,?,?)').run(device.id,b.ws.id,b.site.id,'Buyer secret name',device.serial,transferAt);
  }
  db.prepare('UPDATE devices SET workspace_id=?,location_id=?,name=? WHERE id=?').run(b.ws.id,b.site.id,'Buyer secret name',device.id);
}

test('transferred orders and photos retain immutable dealer identity and scope',()=>{
  const f=fixture();try {
    transfer(f);
    const order=f.store.orders.get(f.a.ws.id,f.orderId,[f.a.site.id]);
    assert.equal(order.deviceName,'Original booth');assert.equal(order.serial,'HISTORY-1');
    assert.equal(f.store.orders.photo(f.a.ws.id,f.orderId,0,false,[f.a.site.id]).key,f.key);
    assert.equal(f.store.orders.list(f.a.ws.id,{source:'device',q:'Original booth'},f.now,[f.a.site.id]).total,1);
    assert.equal(f.store.orders.list(f.a.ws.id,{source:'device',q:'Buyer secret'},f.now).total,0);
    assert.equal(f.store.orders.list(f.b.ws.id,{source:'device'},f.now).total,0);
    assert.throws(()=>f.store.orders.get(f.b.ws.id,f.orderId),/not found/);
    assert.throws(()=>f.store.orders.get(f.a.ws.id,f.orderId,[f.b.site.id]),/not found/);
  }finally{f.store.close();}
});

test('historical analytics retain payments refunds online spans and former identity after transfer',()=>{
  const f=fixture();try {
    transfer(f);
    const history=f.store.analytics.history(f.a.ws.id,f.device.id,{},f.now,[f.a.site.id]);
    assert.equal(history.device.name,'Original booth');assert.equal(history.total,2);
    const report=f.store.analytics.report(f.a.ws.id,{source:'device'},f.now,[f.a.site.id]);
    assert.equal(report.payments,1);assert.equal(report.revenueMinor,1000);assert.equal(report.refundMinor,200);
    assert.equal(report.rows[0].name,'Original booth (archived)');assert.equal(report.rows[0].onlineMs,30000);
    assert.equal(f.store.analytics.devices(f.a.ws.id,[f.a.site.id])[0].name,'Original booth');
    assert.equal(f.store.analytics.report(f.b.ws.id,{source:'device'},f.now).payments,0);
    assert.equal(f.store.analytics.history(f.b.ws.id,f.device.id,{},f.now).total,0);
    assert.throws(()=>f.store.analytics.history(f.a.ws.id,f.device.id,{},f.now,[f.b.site.id]),/not found/);
    assert.equal(f.store.analytics.report(f.a.ws.id,{source:'device'},f.now,[f.b.site.id]).rows.length,0);
    assert.ok(!JSON.stringify(report).includes('Buyer secret'));
  }finally{f.store.close();}
});


test('online observations never merge across dealer ownership',()=>{
  const f=fixture();try {
    f.store.analytics.heartbeat(f.device,'healthy','device',f.transferAt-1000);
    transfer(f);
    f.store.analytics.heartbeat({...f.device,workspaceId:f.b.ws.id},'healthy','device',f.transferAt);
    const spans=f.db.prepare('SELECT workspace_id,start_at,end_at FROM device_online_spans WHERE device_id=? ORDER BY start_at').all(f.device.id);
    assert.equal(spans.length,3);
    assert.equal(spans[1].workspace_id,f.a.ws.id);assert.equal(spans[1].end_at,f.transferAt);
    assert.equal(spans[2].workspace_id,f.b.ws.id);assert.equal(spans[2].start_at,f.transferAt);
  }finally{f.store.close();}
});


test('order operations retain former dealer pending refunds and deny destination access after transfer',async()=>{
  const f=fixture();
  const approver=f.store.createUser({email:'approval@history.test',passwordHash:'test',role:'admin',workspaceId:f.a.ws.id});
  f.db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES (?,?,?,'confirmed',900,'CNY','confirmed','channel',?,?)").run('old-channel',f.a.ws.id,f.orderId,f.paidAt,f.paidAt);
  const refund=f.store.workflows.requestRefund(f.a.actor,f.orderId,{requestKey:'pending-refund',amountMinor:200,reason:'Former dealer private refund'},f.paidAt+2000);
  transfer(f);
  const server=createApp({store:f.store}).listen(0,'127.0.0.1');await once(server,'listening');
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const oldSession=f.store.createSession(approver.id),newSession=f.store.createSession(f.b.actor.id);
  const request=(path:string,destination=false,body?:Record<string,string>)=>{
    const session=destination?newSession:oldSession;
    return fetch(base+path,{redirect:'manual',method:body?'POST':'GET',headers:{Cookie:`frame_session=${session.token}`,...(body?{'Content-Type':'application/x-www-form-urlencoded'}:{})},body:body?new URLSearchParams({_csrf:session.csrf,...body}):undefined});
  };
  try {
    let response=await request('/orders/operations');assert.equal(response.status,200);
    const list=await response.text();assert.match(list,/old-order/);assert.match(list,/Original booth/);assert.doesNotMatch(list,/Buyer secret/);
    response=await request(`/orders/operations/${f.orderId}`);assert.equal(response.status,200);
    const detail=await response.text();assert.match(detail,/Former dealer private refund/);assert.match(detail,/Original booth/);assert.doesNotMatch(detail,/Buyer secret/);
    assert.deepEqual(f.store.workflows.selectors(f.a.ws.id,[f.a.site.id]).devices,[{id:f.device.id,name:'Original booth'}]);
    assert.equal(f.store.workflows.summary(f.a.ws.id,f.orderId).refunds[0].status,'requested');
    assert.equal(f.store.workflows.list(f.a.ws.id,{},[f.b.site.id]).total,0);
    assert.deepEqual(f.store.workflows.selectors(f.b.ws.id,null).devices,[]);
    response=await request('/orders/operations',true);assert.equal(response.status,200);assert.doesNotMatch(await response.text(),/old-order|Original booth|Former dealer private refund/);
    assert.equal((await request(`/orders/operations/${f.orderId}`,true)).status,404);
    assert.equal((await request(`/orders/operations/${f.orderId}/approve`,true,{refundId:refund.id,reason:'Unauthorized'})).status,404);
    assert.equal((await request(`/orders/operations/${f.orderId}/approve`,false,{refundId:refund.id,reason:'Verified former dealer refund'})).status,303);
    assert.equal(f.store.workflows.summary(f.a.ws.id,f.orderId).refunds[0].status,'approved');
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));f.store.close();}
});


test('transferred demo analytics preserve generated historical online duration without rewriting ownership',()=>{
  const f=fixture();try {
    f.transferAt=f.now;
    f.store.analytics.seedDemo(f.a.ws.id,[f.device],f.now);
    const before=f.store.analytics.report(f.a.ws.id,{source:'simulation'},f.now,[f.a.site.id]);
    transfer(f);
    const after=f.store.analytics.report(f.a.ws.id,{source:'simulation'},f.now,[f.a.site.id]);
    assert.ok(before.rows[0].onlineMs>0);
    assert.equal(after.rows[0].onlineMs,before.rows[0].onlineMs);
    assert.equal(after.revenueMinor,before.revenueMinor);
    assert.equal(f.store.analytics.report(f.b.ws.id,{source:'simulation'},f.now).revenueMinor,0);
  }finally{f.store.close();}
});
