import { removeDealerMigrations } from './schema-fixtures.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';
import { RegistryError } from '../src/devices/types.js';
import { analyticsFilters } from '../src/devices/analytics.js';
import { createApp } from '../src/app.js';
import type { AddressInfo } from 'node:net';
import { createServer } from 'node:http';
import { connectAsync } from 'mqtt';
import { attachRuntime } from '../src/devices/runtime.js';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
const date = (at: number) => new Date(at + 8 * 3600000).toISOString().slice(0,10);
function fixture() {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Analytics');
  const actor = store.createUser({ email: 'a@example.com', passwordHash: 'test', role: 'admin', workspaceId: workspace.id });
  const site = store.devices.addLocation(actor, { name: 'Site' });
  const devices = ['First', 'Second', '</script><script>alert(1)</script>'].map((name,i) => store.devices.register(actor, { name, serial: `ANALYTICS-${i}`, model: 'Mini', locationId: site.id }));
  return { store, actor, devices };
}

test('45-day simulated analytics conserves totals across device/day/week/month and isolates source/currency', () => {
  const { store, actor, devices } = fixture(); const now = Date.now();
  try {
    assert.ok(store.analytics.seedDemo(actor.workspaceId, devices, now) > 500);
    assert.equal(store.analytics.seedDemo(actor.workspaceId, devices, now), 0);
    assert.ok(store.analytics.seedDemoRefunds(actor.workspaceId, now) > 0);
    assert.equal(store.analytics.seedDemoRefunds(actor.workspaceId, now), 0);
    const query = { from: date(now-44*86400000), to: date(now), source: 'simulation', currency: 'CNY' };
    const daily = store.analytics.report(actor.workspaceId, query, now);
    assert.equal(daily.rows.length, 3); assert.equal(daily.buckets.length,45);
    assert.ok(daily.rows.every(row => row.revenueMinor > 0 && row.faultMs > 0 && row.offlineMs > 0));
    for (const period of ['week','month']) {
      const report = store.analytics.report(actor.workspaceId, {...query,period}, now);
      assert.equal(report.revenueMinor,daily.revenueMinor);
      assert.equal(report.payments,daily.payments);
      assert.equal(report.refundMinor,daily.refundMinor); assert.equal(report.netMinor,daily.revenueMinor-daily.refundMinor);
      assert.equal(report.buckets.reduce((sum,b)=>sum+b.netMinor,0),report.netMinor);
      for (const key of ['onlineMs','offlineMs','unknownMs','faultMs'] as const) assert.equal(report.buckets.reduce((sum,b)=>sum+b[key],0),daily.buckets.reduce((sum,b)=>sum+b[key],0));
    }
    assert.equal(store.analytics.report(actor.workspaceId,{...query,source:'device'},now).revenueMinor,0);
    assert.equal(store.analytics.report(actor.workspaceId,{...query,source:'device'},now).rows.length,0);
    assert.equal(store.analytics.report(actor.workspaceId,{...query,currency:'USD'},now).revenueMinor,0);
    const one = store.analytics.report(actor.workspaceId,{...query,deviceId:devices[0].id},now);
    assert.equal(one.rows.length,1);assert.equal(one.revenueMinor,daily.rows.find(row=>row.id===devices[0].id)!.revenueMinor);
    assert.equal(store.analytics.report('foreign',query,now).revenueMinor,0);
    assert.throws(()=>store.analytics.report('foreign',{...query,deviceId:devices[0].id},now),/not found/);
    assert.throws(()=>analyticsFilters({from:'2026-02-30'},now),/valid dates/);
    assert.throws(()=>analyticsFilters({from:'2020-01-01',to:date(now)},now),/366 days/);
  } finally { store.close(); }
});

test('analytics migration preserves registrations and persists reports across restart',async()=>{
  const directory=await mkdtemp(join(tmpdir(),'analytics-'));const file=join(directory,'admin.sqlite');let store=new PlatformStore(file);
  try{
    const workspace=store.createWorkspace('Persist');const actor=store.createUser({email:'a@example.com',passwordHash:'test',role:'admin',workspaceId:workspace.id});
    const site=store.devices.addLocation(actor,{name:'Site'});const device=store.devices.register(actor,{name:'Device',serial:'PERSIST',model:'Mini',locationId:site.id});
    const credential=store.devices.issueCredential(actor,device.id);store.close();
    const previous=new DatabaseSync(file);removeDealerMigrations(previous); previous.exec('DROP TABLE order_collection_deletions; DROP TABLE order_photo_deletions; DROP TABLE device_orders; DROP TABLE reported_refunds; DROP TABLE reported_payments; DROP TABLE device_online_spans; DROP TABLE analytics_coverage; DROP TABLE analytics_demo_devices; DELETE FROM schema_migrations WHERE version>=6;');previous.close();
    store=new PlatformStore(file);assert.ok(store.devices.authenticate(device.id,credential));
    store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'payment',transactionId:randomUUID(),amountMinor:999,currency:'CNY',occurredAt:Date.now()-1000});
    store.close();store=new PlatformStore(file);
    assert.equal(store.analytics.report(actor.workspaceId,{source:'device'}).revenueMinor,999);assert.ok(store.devices.authenticate(device.id,credential));
  }finally{store.close();await rm(directory,{recursive:true,force:true});}
});

test('payment uplinks deduplicate transaction IDs, reject conflicts and respect Shanghai day/week/month boundaries', () => {
  const {store,actor,devices}=fixture();
  const now=Date.parse('2026-09-08T12:00:00+08:00');
  const payment={v:1,id:randomUUID(),type:'payment',transactionId:randomUUID(),amountMinor:1234,currency:'CNY',occurredAt:Date.parse('2026-09-07T00:00:00+08:00')};
  try {
    assert.equal(store.telemetry.ingest(devices[0],payment,now),true);
    assert.equal(store.telemetry.ingest(devices[0],payment,now),false);
    assert.equal(store.telemetry.ingest(devices[0],{...payment,id:randomUUID()},now),false);
    const retryId=randomUUID();
    assert.throws(()=>store.telemetry.ingest(devices[0],{...payment,id:retryId,amountMinor:9999},now),/Conflicting/);
    assert.equal(store.telemetry.ingest(devices[0],{...payment,id:retryId},now),false);
    assert.throws(()=>store.telemetry.ingest(devices[1],{...payment,id:randomUUID()},now),/Conflicting/);
    for(const amountMinor of [-1,0,1.1,Number.MAX_SAFE_INTEGER]) assert.throws(()=>store.telemetry.ingest(devices[0],{...payment,id:randomUUID(),amountMinor},now),/Invalid/);
    assert.throws(()=>store.telemetry.ingest(devices[0],{...payment,id:randomUUID(),occurredAt:now+300001},now),/future/);
    assert.throws(()=>store.telemetry.ingest(devices[0],{...payment,id:randomUUID(),cardNumber:'secret'},now),/Invalid/);
    const report=store.analytics.report(actor.workspaceId,{from:'2026-09-06',to:'2026-09-08',source:'device'},now);
    assert.deepEqual(report.buckets.map(b=>b.revenueMinor),[0,1234,0]);
    const weekly=store.analytics.report(actor.workspaceId,{from:'2026-09-06',to:'2026-09-08',source:'device',period:'week'},now);
    assert.deepEqual(weekly.buckets.map(b=>[b.label,b.revenueMinor]),[['2026-08-31',0],['2026-09-07',1234]]);
    assert.equal(store.analytics.report(actor.workspaceId,{from:'2026-09-01',to:'2026-09-08',source:'device',period:'month'},now).buckets[0].label,'2026-09');
  }finally{store.close();}
});

test('online/fault duration is clipped to heartbeats and observed server time, with gaps unknown',()=>{
  const {store,actor,devices}=fixture();const start=Date.now()+1000;
  const beat=(health:string,at:number)=>store.telemetry.ingest(devices[0],{v:1,id:randomUUID(),type:'heartbeat',availability:'available',health,firmware:'1',config:'1'},at);
  try{
    for(let at=start;at<=start+60000;at+=4000)store.analytics.observe(at);
    beat('healthy',start);beat('fault',start+20000);
    store.telemetry.ingest(devices[0],{v:1,id:randomUUID(),type:'offline'},start+35000);
    const report=store.analytics.report(actor.workspaceId,{from:date(start),to:date(start+120000),source:'device',deviceId:devices[0].id},start+120000);
    assert.equal(report.rows[0].onlineMs,35000);assert.equal(report.rows[0].offlineMs,25000);
    assert.equal(report.rows[0].faultMs,15000);assert.equal(report.rows[0].faultPeriods,1);assert.ok(report.rows[0].unknownMs>=60000);
  }finally{store.close();}
});

test('analytics HTTP access is workspace-scoped, supports viewers and escapes embedded chart data',async()=>{
  const {store,actor,devices}=fixture();store.analytics.seedDemo(actor.workspaceId,devices);
  const viewer=store.createUser({email:'v@example.com',passwordHash:'test',role:'viewer',workspaceId:actor.workspaceId});
  const foreign=store.createUser({email:'o@example.com',passwordHash:'test',role:'admin',workspaceId:store.createWorkspace('Other').id});
  const session=store.createSession(viewer.id),other=store.createSession(foreign.id);
  const server=createApp({store}).listen(0,'127.0.0.1');await new Promise<void>(resolve=>server.once('listening',resolve));
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  try{
    assert.equal((await fetch(base+'/analytics/data',{redirect:'manual'})).status,303);
    const response=await fetch(base+'/analytics?source=simulation',{headers:{Cookie:`frame_session=${session.token}`}});
    assert.equal(response.status,200);assert.equal(response.headers.get('cache-control'),'no-store');
    const html=await response.text();assert.doesNotMatch(html,/<script>alert\(1\)<\/script>/);
    const embedded=html.match(/id="analytics-data">([\s\S]*?)<\/script>/)![1];
    assert.equal(JSON.parse(embedded).rows.length,3);
    for (const period of ['day','week','month']) {
      const page=await (await fetch(base+'/analytics?period='+period,{headers:{Cookie:`frame_session=${session.token}`}})).text();
      const radios=page.match(/<input[^>]*data-period[^>]*>/g)!;
      assert.equal(radios.length,3);assert.equal(radios.filter(r=>/checked/.test(r)).length,1);
      assert.ok(radios.some(r=>r.includes(`value="${period}"`) && r.includes('checked') && r.includes('form="analytics-filters"')));
      assert.doesNotMatch(page,/<select[^>]*name="period"/);
    }assert.match(html,/aria-current="page"[^>]*>.*?<svg/s);
    assert.equal((await fetch(base+'/analytics/data?deviceId='+devices[0].id,{headers:{Cookie:`frame_session=${other.token}`}})).status,404);
    const report=await(await fetch(base+'/analytics/data?workspaceId='+actor.workspaceId,{headers:{Cookie:`frame_session=${other.token}`}})).json() as {rows:unknown[]};assert.equal(report.rows.length,0);
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});

test('real MQTT payment uploads persist and legacy CLI simulation stays separate from device data', {timeout:10000}, async()=>{
  const {store,actor,devices}=fixture();const credential=store.devices.issueCredential(actor,devices[0].id);
  const server=createServer(createApp({store}));const runtime=await attachRuntime(server,store,{tickMs:20});
  await new Promise<void>(resolve=>server.listen(0,'127.0.0.1',resolve));
  const client=await connectAsync(`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`,{username:devices[0].id,clientId:devices[0].id,password:credential,protocolVersion:4,clean:true,keepalive:10,reconnectPeriod:0});
  const topic=`v1/${actor.workspaceId}/devices/${devices[0].id}/events`;
  const publish=(value:object)=>client.publishAsync(topic,JSON.stringify(value),{qos:1});
  try{
    await publish({v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'sim-1',config:'1'});
    // Reports use a half-open interval. Keep the receipt strictly before its query cutoff,
    // even when a fast broker roundtrip completes within the same millisecond.
    const simulatedAt=Date.now();
    await publish({v:1,id:randomUUID(),type:'payment',transactionId:randomUUID(),amountMinor:2500,currency:'CNY',occurredAt:simulatedAt});
    assert.equal(store.analytics.report(actor.workspaceId,{source:'simulation'},Math.max(Date.now(),simulatedAt+1)).revenueMinor,2500);
    assert.equal(store.analytics.report(actor.workspaceId,{source:'device'}).revenueMinor,0);
    await publish({v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'device-1',config:'1'});
    const transactionId=randomUUID();
    await publish({v:1,id:randomUUID(),type:'payment',transactionId,amountMinor:3900,currency:'CNY',occurredAt:Date.now()-1000});
    await publish({v:1,id:randomUUID(),type:'refund',transactionId:randomUUID(),paymentTransactionId:transactionId,amountMinor:900,currency:'CNY',occurredAt:Date.now()-500});
    assert.equal(store.analytics.report(actor.workspaceId,{source:'device'}).refundMinor,900);
    assert.ok(store.telemetry.traffic(actor.workspaceId).some(entry=>entry.type==='refund'));
    assert.equal(store.analytics.report(actor.workspaceId,{source:'device'}).revenueMinor,3900);
    assert.ok(store.telemetry.traffic(actor.workspaceId).some(entry=>entry.type==='payment'));
  }finally{await client.endAsync(true);await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});


test('refund uplinks enforce original payment, retry atomically and cap cumulative refunds',()=>{
  const {store,actor,devices}=fixture(); const now=Date.now();
  const payment={v:1,id:randomUUID(),type:'payment',transactionId:randomUUID(),amountMinor:1000,currency:'CNY',occurredAt:now-2000};
  const refund={v:1,id:randomUUID(),type:'refund',transactionId:randomUUID(),paymentTransactionId:payment.transactionId,amountMinor:400,currency:'CNY',occurredAt:now-1000};
  try {
    assert.throws(()=>store.telemetry.ingest(devices[0],refund,now),/original payment/);
    store.telemetry.ingest(devices[0],payment,now);
    assert.equal(store.telemetry.ingest(devices[0],refund,now),true);
    assert.equal(store.telemetry.ingest(devices[0],refund,now),false);
    assert.equal(store.telemetry.ingest(devices[0],{...refund,id:randomUUID()},now),false);
    assert.throws(()=>store.telemetry.ingest(devices[0],{...refund,id:randomUUID(),amountMinor:401},now),/Conflicting/);
    for(const patch of [{currency:'USD'},{occurredAt:now-3000}]) assert.throws(()=>store.telemetry.ingest(devices[0],{...refund,...patch,id:randomUUID(),transactionId:randomUUID()},now),/match/);
    assert.throws(()=>store.telemetry.ingest(devices[1],{...refund,id:randomUUID(),transactionId:randomUUID()},now),/match/);
    assert.throws(()=>store.analytics.refund(devices[0],{...refund,transactionId:randomUUID()},'simulation',now),/match/);
    const foreign={...devices[0],workspaceId:store.createWorkspace('Foreign').id};
    assert.throws(()=>store.analytics.refund(foreign,refund,'device',now),/original payment/);
    for(const amountMinor of [0,-1,1.5]) assert.throws(()=>store.telemetry.ingest(devices[0],{...refund,id:randomUUID(),amountMinor},now),/Invalid/);
    assert.throws(()=>store.telemetry.ingest(devices[0],{...refund,id:randomUUID(),occurredAt:now+300001},now),/future/);
    const remaining={...refund,id:randomUUID(),transactionId:randomUUID(),amountMinor:601};
    assert.throws(()=>store.telemetry.ingest(devices[0],remaining,now),/exceeds/);
    assert.equal(store.telemetry.ingest(devices[0],{...remaining,amountMinor:600},now),true);
    const report=store.analytics.report(actor.workspaceId,{source:'device'},now);
    assert.equal(report.refundMinor,1000);assert.equal(report.refunds,2);assert.equal(report.netMinor,0);
  }finally{store.close();}
});

test('refunds use their own Shanghai date and can produce a negative net period',()=>{
  const {store,actor,devices}=fixture(); const now=Date.parse('2026-09-08T12:00:00+08:00');
  const payment={v:1,id:randomUUID(),type:'payment',transactionId:randomUUID(),amountMinor:1000,currency:'CNY',occurredAt:Date.parse('2026-08-31T23:59:00+08:00')};
  try {
    store.telemetry.ingest(devices[0],payment,now);
    store.telemetry.ingest(devices[0],{...payment,id:randomUUID(),type:'refund',transactionId:randomUUID(),paymentTransactionId:payment.transactionId,amountMinor:250,occurredAt:Date.parse('2026-09-07T00:00:00+08:00')},now);
    for(const period of ['day','week','month']) {
      const report=store.analytics.report(actor.workspaceId,{source:'device',from:'2026-09-01',to:'2026-09-08',period},now);
      assert.equal(report.revenueMinor,0);assert.equal(report.refundMinor,250);assert.equal(report.netMinor,-250);
      assert.equal(report.buckets.reduce((sum,b)=>sum+b.netMinor,0),-250);
      assert.equal(report.rows.find(r=>r.id===devices[0].id)!.netMinor,-250);
    }
    assert.equal(store.analytics.report(actor.workspaceId,{source:'device',currency:'USD'},now).refundMinor,0);
    assert.equal(store.analytics.report(actor.workspaceId,{source:'simulation'},now).refundMinor,0);
  }finally{store.close();}
});


test('device history paginates stable transaction rows and isolates source, device and workspace',()=>{
  const {store,actor,devices}=fixture(); const now=Date.now();
  try {
    const ids=[];
    for(let i=0;i<55;i++) {const transactionId=randomUUID();ids.push(transactionId);store.telemetry.ingest(devices[0],{v:1,id:randomUUID(),type:'payment',transactionId,amountMinor:100,currency:'CNY',occurredAt:now-1000},now);}
    store.telemetry.ingest(devices[1],{v:1,id:randomUUID(),type:'payment',transactionId:randomUUID(),amountMinor:777,currency:'CNY',occurredAt:now-1000},now);
    store.telemetry.ingest(devices[0],{v:1,id:randomUUID(),type:'refund',transactionId:randomUUID(),paymentTransactionId:ids[0],amountMinor:50,currency:'CNY',occurredAt:now-500},now);
    const first=store.analytics.history(actor.workspaceId,devices[0].id,{},now);
    const next=store.analytics.history(actor.workspaceId,devices[0].id,{page:'2'},now);
    assert.equal(first.filters.source,'device');assert.equal(first.total,56);assert.equal(first.entries.length,50);assert.equal(next.entries.length,6);
    assert.equal(first.entries[0].kind,'refund');assert.equal(first.entries[0].paymentTransactionId,ids[0]);
    assert.equal(new Set([...first.entries,...next.entries].map(e=>e.transactionId)).size,56);
    assert.equal(store.analytics.history(actor.workspaceId,devices[0].id,{source:'simulation'},now).total,0);
    assert.equal(store.analytics.history(actor.workspaceId,devices[0].id,{currency:'USD'},now).total,0);
    assert.throws(()=>store.analytics.history('foreign',devices[0].id,{},now),/not found/);
    for(const page of ['0','-1','3','1.2', ['1']]) assert.throws(()=>store.analytics.history(actor.workspaceId,devices[0].id,{page},now),/page/);
  }finally{store.close();}
});

test('device data page defaults to real reports and links from aggregate analysis and management',async()=>{
  const {store,actor,devices}=fixture();store.analytics.seedDemo(actor.workspaceId,[devices[2]]);store.analytics.seedDemoRefunds(actor.workspaceId);
  const viewer=store.createUser({email:'reader@example.com',passwordHash:'test',role:'viewer',workspaceId:actor.workspaceId});
  const session=store.createSession(viewer.id);
  const server=createApp({store}).listen(0,'127.0.0.1');await new Promise<void>(resolve=>server.once('listening',resolve));
  const base=`http://127.0.0.1:${(server.address() as AddressInfo).port}`;const headers={Cookie:`frame_session=${session.token}`};
  try {
    const path=`/devices/${devices[2].id}/data`;
    assert.equal((await fetch(base+path,{redirect:'manual'})).status,303);
    const response=await fetch(base+path,{headers});assert.equal(response.status,200);assert.equal(response.headers.get('cache-control'),'no-store');
    const html=await response.text();assert.match(html,/Device data/);assert.match(html,/No\s+transactions/);assert.doesNotMatch(html,/<script>alert/);
    const simulated=await (await fetch(base+path+'?source=simulation&period=week',{headers})).text();
    assert.match(simulated,/Device data/);assert.match(simulated,/Transaction history/);assert.match(simulated,/rel="next"/);assert.match(simulated,/href="\/devices" aria-current="page"/);
    const analysis=await(await fetch(base+'/analytics?source=simulation',{headers})).text();assert.doesNotMatch(analysis,/data-analysis-rows|data-analysis-periods|View period data/);assert.ok(!analysis.includes(path+'?'));
    const manage=await(await fetch(base+`/devices/${devices[2].id}`,{headers})).text();assert.ok(manage.includes(`href="${path}"`));
    const other=store.createUser({email:'foreign@example.com',passwordHash:'test',role:'viewer',workspaceId:store.createWorkspace('Other').id});const foreign=store.createSession(other.id);
    assert.equal((await fetch(base+path,{headers:{Cookie:`frame_session=${foreign.token}`}})).status,404);
    assert.equal((await fetch(base+'/devices/missing/data',{headers})).status,404);
    store.devices.deleteDevice(actor,devices[2].id);
    const archived=await(await fetch(base+path+'?source=simulation',{headers})).text();
    assert.match(archived,/ARCHIVED/);assert.match(archived,/Transaction history/);assert.doesNotMatch(archived,/>Manage device</);
    const originalReport=store.analytics.report.bind(store.analytics);
    store.analytics.report=()=>{throw new RegistryError(422,'Choose a shorter date range or one device');};
    const limited=await fetch(base+path+'?source=simulation',{headers});assert.equal(limited.status,200);
    const limitedHtml=await limited.text();assert.match(limitedHtml,/Period summary unavailable/);assert.match(limitedHtml,/rel="next"/);
    assert.doesNotMatch(limitedHtml,/aria-label="Device totals"/);
    store.analytics.report=originalReport;
  }finally{await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
