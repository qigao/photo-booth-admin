import { setTimeout as delay } from 'node:timers/promises';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { connectAsync } from 'mqtt';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';
import { parseEvent } from '../src/devices/telemetry.js';

const heartbeat=()=>({v:1,id:randomUUID(),type:'heartbeat',availability:'available',health:'healthy',firmware:'1',config:'1'});

test('component observations accept only explicit known states and reset omitted observations to unknown',()=>{
  const value={...heartbeat(),components:{printer:'healthy',camera:'fault',paper:'empty',upload:'unknown'}};
  const parsed=parseEvent(value);assert.equal(parsed.type,'heartbeat');
  if(parsed.type!=='heartbeat')throw new Error('Expected heartbeat');
  assert.deepEqual(parsed.components,value.components);
  for(const components of [{printer:'ready'},{paper:'healthy'},{upload:'green'},{camera:'fault',secret:'value'},[],null])assert.throws(()=>parseEvent({...heartbeat(),components}));
  const store=new PlatformStore(':memory:');
  try {
    const workspace=store.createWorkspace('Components');
    const actor=store.createUser({email:'component@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
    const location=store.devices.addLocation(actor,{name:'Shop'});
    const device=store.devices.register(actor,{name:'Booth',serial:'COMPONENTS',model:'Mini',locationId:location.id});
    store.telemetry.ingest(device,value,1000,'simulation');
    const read=store.devices.get(workspace.id,device.id)!;
    assert.deepEqual(read.components,value.components);assert.equal(read.componentsSeenAt,1000);assert.equal(read.observationSource,'simulation');
    store.telemetry.ingest(device,heartbeat(),2000,'device');
    assert.deepEqual(store.devices.get(workspace.id,device.id)!.components,{});
    assert.equal(store.devices.get(workspace.id,device.id)!.observationSource,'device');
  }finally{store.close();}
});


test('MQTT observations drive readiness and runtime shutdown makes component evidence unknown', {timeout:10000}, async()=>{
  const store=new PlatformStore(':memory:');
  const ws=store.createWorkspace('Readiness over MQTT');
  const actor=store.createUser({email:'readiness@example.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
  const location=store.devices.addLocation(actor,{name:'Shop'});
  const device=store.devices.register(actor,{name:'Booth',serial:'MQTT-READINESS',model:'Mini',locationId:location.id});
  const credential=store.devices.issueCredential(actor,device.id);
  const server=createServer(createApp({store}));
  const runtime=await attachRuntime(server,store,{tickMs:20});
  await new Promise<void>(resolve=>server.listen(0,'127.0.0.1',resolve));
  let closed=false;
  const client=await connectAsync(`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`,{username:device.id,clientId:device.id,password:credential,protocolVersion:4,clean:true,keepalive:10,reconnectPeriod:0});
  try {
    const topic=`v1/${ws.id}/devices/${device.id}/events`;
    const evaluate=store.operations.evaluate.bind(store.operations);
    let injected=0,retried=false;
    store.operations.evaluate=(now?:number)=>{if(injected++<2)throw new Error('Injected outbox failure');retried=true;evaluate(now);};
    await client.publishAsync(topic,JSON.stringify({...heartbeat(),components:{printer:'healthy',camera:'healthy',paper:'ready',upload:'healthy'}}),{qos:1});
    for(let i=0;i<100&&!retried;i++)await delay(10);
    assert.equal(retried,true,'runtime survives evaluation failure and retries without rejecting committed heartbeat');
    assert.equal(store.operations.deviceStatus(ws.id,device.id,null).readiness,'blocked');
    store.lifecycle.activate(actor,device.id,'Physical heartbeat received');
    assert.equal(store.operations.deviceStatus(ws.id,device.id,null).readiness,'available');
    await client.publishAsync(topic,JSON.stringify({...heartbeat(),components:{printer:'fault',camera:'healthy',paper:'ready',upload:'healthy'}}),{qos:1});
    assert.equal(store.operations.deviceStatus(ws.id,device.id,null).readiness,'blocked');
    assert.equal(store.operations.deviceStatus(ws.id,device.id,null).source,'device');
    assert.equal(runtime.health(),'healthy');
    await client.endAsync(true);await runtime.close();closed=true;
    assert.equal(runtime.health(),'unavailable');
    const status=store.operations.deviceStatus(ws.id,device.id,null);
    assert.equal(status.connectivity,'unknown');assert.equal(status.readiness,'unknown');assert.equal(status.components.printer,'unknown');
  } finally {
    await client.endAsync(true);if(!closed)await runtime.close();
    await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();
  }
});
