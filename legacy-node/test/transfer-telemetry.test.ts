import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { once } from 'node:events';
import { connectAsync } from 'mqtt';
import { WebSocket } from 'ws';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';
import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdtempSync,rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { PlatformStore } from '../src/store.js';

test('new ownership quarantines pre-cutoff and previous-owner references without creating financial facts',()=>{
 const dir=mkdtempSync(join(tmpdir(),'transfer-events-')),file=join(dir,'db.sqlite');
 const store=new PlatformStore(file),db=new DatabaseSync(file);
 try {
  const a=store.createWorkspace('Previous'),b=store.createWorkspace('Current');
  const owner=store.createUser({email:'previous@test.com',passwordHash:'test',workspaceId:a.id,role:'admin'});
  const next=store.createUser({email:'current@test.com',passwordHash:'test',workspaceId:b.id,role:'admin'});
  const first=store.devices.addLocation(owner,{name:'Original'}),second=store.devices.addLocation(next,{name:'Destination'});
  const device=store.devices.register(owner,{name:'Booth',serial:'TRANSFER-EVENTS',model:'Mini',locationId:first.id});
  const order={v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),amountMinor:2500,currency:'CNY',paidAt:1000,photoCount:1,photos:[]};
  store.telemetry.ingest(device,order,1100);
  db.prepare("UPDATE devices SET workspace_id=?,location_id=?,ownership_started_at=2000,lifecycle_state='delivered' WHERE id=?").run(b.id,second.id,device.id);
  const current=store.devices.get(b.id,device.id)!;
  const late={...order,id:randomUUID(),orderId:randomUUID(),transactionId:randomUUID()};
  assert.equal(store.telemetry.ingest(current,late,3000),false);
  assert.equal(store.telemetry.ingest(current,{...order,id:randomUUID(),paidAt:2500},3001),false);
  assert.equal(store.telemetry.ingest(current,{v:1,id:randomUUID(),type:'refund',transactionId:randomUUID(),paymentTransactionId:order.transactionId,amountMinor:100,currency:'CNY',occurredAt:2500},3002),false);
  assert.equal(db.prepare('SELECT COUNT(*) n FROM device_event_quarantine').get()!.n,3);
  assert.equal(db.prepare('SELECT COUNT(*) n FROM reported_payments WHERE workspace_id=?').get(b.id)!.n,0);
  assert.equal(db.prepare('SELECT COUNT(*) n FROM reported_payments WHERE workspace_id=?').get(a.id)!.n,1);
  assert.equal(store.telemetry.ingest(current,late,3100),false);
  assert.equal(db.prepare('SELECT COUNT(*) n FROM device_event_quarantine').get()!.n,3);
  const fresh={...order,id:randomUUID(),orderId:randomUUID(),transactionId:randomUUID(),paidAt:2500};
  assert.equal(store.telemetry.ingest(current,fresh,3200),true);
  assert.equal(db.prepare('SELECT COUNT(*) n FROM reported_payments WHERE workspace_id=?').get(b.id)!.n,1);
  assert.throws(()=>store.telemetry.ingest(device,{...fresh,id:randomUUID()},3201),/Invalid device/);
 }finally{db.close();store.close();rmSync(dir,{recursive:true,force:true});}
});


test('completed transfer closes old MQTT and browser sessions and requires a new credential and activation',{timeout:15000},async()=>{
 const store=new PlatformStore(':memory:');
 const a=store.createWorkspace('Source MQTT'),b=store.createWorkspace('Target MQTT');
 const owner=store.createUser({email:'source-mqtt@test.com',passwordHash:'test',workspaceId:a.id,role:'admin'});
 const next=store.createUser({email:'target-mqtt@test.com',passwordHash:'test',workspaceId:b.id,role:'admin'});
 const first=store.devices.addLocation(owner,{name:'Source'}),second=store.devices.addLocation(next,{name:'Target'});
 const device=store.devices.register(owner,{name:'Booth',serial:'TRANSFER-MQTT',model:'Mini',locationId:first.id});
 const credential=store.devices.issueCredential(owner,device.id),session=store.createSession(owner.id);
 const server=createServer(createApp({store})),runtime=await attachRuntime(server,store,{tickMs:20});
 await new Promise<void>(resolve=>server.listen(0,'127.0.0.1',resolve));
 const origin=`http://127.0.0.1:${(server.address() as AddressInfo).port}`,url=origin.replace('http:','ws:');
 const options={username:device.id,clientId:device.id,password:credential,protocolVersion:4 as const,clean:true,keepalive:10,reconnectPeriod:0,connectTimeout:2000};
 const client=await connectAsync(url+'/mqtt',options);
 const browser=new WebSocket(url+'/live?device='+device.id,{headers:{Cookie:`frame_session=${session.token}`,Origin:origin}});
 let target:Awaited<ReturnType<typeof connectAsync>>|undefined;
 try {
  await once(browser,'message');
  const heartbeat=()=>({v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'physical-1',config:'1',components:{printer:'healthy',camera:'healthy',paper:'ready',upload:'healthy'}});
  await client.publishAsync(`v1/${a.id}/devices/${device.id}/events`,JSON.stringify(heartbeat()),{qos:1});
  store.lifecycle.activate(owner,device.id,'Verified physical heartbeat');
  const oldOrder={v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),amountMinor:2300,currency:'CNY',paidAt:Date.now()-1000,photoCount:0,photos:[]};
  await client.publishAsync(`v1/${a.id}/devices/${device.id}/events`,JSON.stringify(oldOrder),{qos:1});
  const transfer=store.lifecycle.request(owner,{deviceId:device.id,targetWorkspaceId:b.id,targetLocationId:second.id,reason:'Hand over booth'});
  store.lifecycle.accept(next,transfer.id,'Received physical booth');
  const mqttClosed=new Promise<void>(resolve=>client.once('close',()=>resolve())),browserClosed=once(browser,'close');
  store.lifecycle.complete(owner,transfer.id,{reason:'Handover complete'});
  await Promise.all([mqttClosed,browserClosed]);
  assert.equal(store.devices.authenticate(device.id,credential),null);
  const newIdentity=store.devices.get(b.id,device.id)!;
  assert.equal(store.telemetry.ingest(newIdentity,oldOrder),false);
  store.telemetry.received(newIdentity,oldOrder,false);
  assert.doesNotMatch(store.telemetry.traffic(b.id)[0].summary,/CNY|23\.00|photos/);
  assert.equal(store.orders.get(a.id,oldOrder.orderId).amountMinor,2300);
  assert.throws(()=>store.orders.get(b.id,oldOrder.orderId),/not found/i);
  await assert.rejects(connectAsync(url+'/mqtt',options));
  const renewed=store.devices.issueCredential(next,device.id);
  target=await connectAsync(url+'/mqtt',{...options,password:renewed});
  await target.publishAsync(`v1/${b.id}/devices/${device.id}/events`,JSON.stringify(heartbeat()),{qos:1});
  assert.equal(store.operations.deviceStatus(b.id,device.id,null).readiness,'blocked');
  const rotated=store.devices.issueCredential(next,device.id);
  assert.throws(()=>store.lifecycle.activate(next,device.id,'Cannot use previous credential heartbeat'),/Fresh authenticated/);
  await target.endAsync(true);target=await connectAsync(url+'/mqtt',{...options,password:rotated});
  await target.publishAsync(`v1/${b.id}/devices/${device.id}/events`,JSON.stringify(heartbeat()),{qos:1});
  store.lifecycle.activate(next,device.id,'Activated under new credential');
  assert.equal(store.operations.deviceStatus(b.id,device.id,null).readiness,'available');
  assert.equal(store.devices.get(a.id,device.id),null);
 }finally{
  browser.terminate();await target?.endAsync(true);await client.endAsync(true);await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();
 }
});


test('returning to a former dealer does not reopen its previous ownership epoch',()=>{
 const store=new PlatformStore(':memory:');
 try {
  const a=store.createWorkspace('Return A'),b=store.createWorkspace('Return B');
  const owner=store.createUser({email:'return-a@test.com',passwordHash:'test',workspaceId:a.id,role:'admin'}),other=store.createUser({email:'return-b@test.com',passwordHash:'test',workspaceId:b.id,role:'admin'});
  const first=store.devices.addLocation(owner,{name:'A'}),second=store.devices.addLocation(other,{name:'B'});
  const device=store.devices.register(owner,{name:'Return booth',serial:'RETURN-EPOCH',model:'Mini',locationId:first.id}),now=Date.now()+100;
  const order={v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),amountMinor:87654,currency:'CNY',paidAt:now,photoCount:0,photos:[]};
  store.telemetry.ingest(device,order,now+1);
  const forward=store.lifecycle.request(owner,{deviceId:device.id,targetWorkspaceId:b.id,targetLocationId:second.id,reason:'Outbound'},now+10);store.lifecycle.accept(other,forward.id,'Accept',now+11);store.lifecycle.complete(owner,forward.id,{reason:'Complete'},now+12);
  const back=store.lifecycle.request(other,{deviceId:device.id,targetWorkspaceId:a.id,targetLocationId:first.id,reason:'Return'},now+20);store.lifecycle.accept(owner,back.id,'Accept',now+21);store.lifecycle.complete(other,back.id,{reason:'Complete'},now+22);
  const returned=store.devices.get(a.id,device.id)!;
  const refund={v:1,id:randomUUID(),type:'refund',transactionId:randomUUID(),paymentTransactionId:order.transactionId,amountMinor:54321,currency:'CNY',occurredAt:now+5};
  assert.equal(store.telemetry.ingest(returned,refund,now+30),false);
  store.telemetry.received(returned,refund,false);
  const traffic=store.telemetry.traffic(a.id);assert.equal(traffic.length,1);assert.match(traffic[0].summary,/quarantined/);assert.doesNotMatch(traffic[0].summary,/CNY|543|876|photos/);
  assert.equal(store.telemetry.ingest(returned,{...order,id:randomUUID()},now+31),false);
  assert.equal(store.lifecycle.details(owner,device.id).quarantine.reduce((n,row)=>n+row.count,0),2);
 }finally{store.close();}
});
