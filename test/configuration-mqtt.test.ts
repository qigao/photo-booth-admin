import { SimulationService } from '../src/devices/simulation.js';
import { startSimulator } from '../src/simulator.js';
import { mkdtempSync,rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { connectAsync } from 'mqtt';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';
import type { ConfigurationCommand } from '../src/configuration.js';
const config={currency:'CNY' as const,packages:[{id:'standard',name:'Standard',priceMinor:2500,copies:2}],timezone:'Asia/Shanghai',weeklyHours:Array(7).fill(null),captureCountdownSeconds:3,printEnabled:true};
const eventually=async(fn:()=>boolean)=>{const until=Date.now()+3000;while(!fn()){if(Date.now()>until)throw new Error('Condition timed out');await new Promise(r=>setTimeout(r,10));}};
test('real MQTT configuration separates forwarding from activation and preserves sold prices',async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Config MQTT'),actor=store.createUser({email:'config-mqtt@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:'CONFIG-MQTT',model:'Mini',locationId:location.id});
 const credential=store.devices.issueCredential(actor,device.id);const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const runtime=await attachRuntime(server,store,{tickMs:20});
 const client=await connectAsync(`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`,{username:device.id,clientId:device.id,password:credential,protocolVersion:4,clean:true,keepalive:10,reconnectPeriod:0});
 const send=(event:unknown)=>new Promise<void>((resolve,reject)=>{const timer=setTimeout(()=>reject(new Error('MQTT timeout')),2000);client.publish(`v1/${ws.id}/devices/${device.id}/events`,JSON.stringify(event),{qos:1},error=>{clearTimeout(timer);error?reject(error):resolve();});});
 const commands:ConfigurationCommand[]=[];client.on('message',(_topic,payload)=>commands.push(JSON.parse(payload.toString()) as ConfigurationCommand));
 const publish=(price=2500)=>{const draft=store.configuration.saveDraft(actor,{locationId:null,source:'simulation',config:{...config,packages:[{...config.packages[0],priceMinor:price}]},reason:'Test publication'});return store.configuration.publish(actor,draft.id,draft.revision,store.configuration.preview(actor,draft.id).expectedVersionId);};
 const state=(id:string)=>store.configuration.report(actor,null,'simulation').deployments.find(d=>d.id===id)!;
 try {
  await send({v:1,id:randomUUID(),type:'heartbeat',firmware:'sim-1',config:'1',availability:'available',health:'healthy',configCapabilities:['config-apply','config-rollback']});
  await client.subscribeAsync(`v1/${ws.id}/devices/${device.id}/commands`,{qos:1});
  const first=publish(),deployment=first.deployments[0];await eventually(()=>commands.some(c=>c.deploymentId===deployment.id));
  assert.equal(state(deployment.id).status,'sent');assert.equal(store.configuration.report(actor,null,'simulation').devices[0].confirmedVersionId,null);
  const receipt=(status:string,sequence:number)=>({v:1,id:randomUUID(),type:'configuration',deploymentId:deployment.id,versionId:first.version.id,expectedVersionId:'1',status,sequence,occurredAt:Date.now(),message:'Simulated result'});
  await send(receipt('acknowledged',0));assert.equal(state(deployment.id).status,'acknowledged');
  await send(receipt('applied',1));assert.equal(state(deployment.id).status,'applied');
  await send(receipt('acknowledged',0));assert.equal(state(deployment.id).status,'applied');
  const order={v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId:randomUUID(),paidAt:Date.now(),amountMinor:2500,currency:'CNY',photoCount:0,photos:[],pricing:{versionId:first.version.id,packageId:'standard'}};
  await send(order);assert.equal(store.orders.get(ws.id,order.orderId).pricingSnapshot?.priceMinor,2500);
  await send({...order,id:randomUUID(),pricing:{packageId:order.pricing.packageId,versionId:order.pricing.versionId}});
  const second=publish(3000);await eventually(()=>commands.some(c=>c.deploymentId===second.deployments[0].id));
  await send({...receipt('failed',1),deploymentId:second.deployments[0].id,versionId:second.version.id,expectedVersionId:first.version.id});
  assert.equal(state(second.deployments[0].id).status,'failed');assert.equal(store.orders.get(ws.id,order.orderId).pricingSnapshot?.priceMinor,2500);
  assert.equal(store.configuration.report(actor,null,'device').deployments.length,0);
 }finally{await client.endAsync(true);await runtime.close();await new Promise<void>(r=>server.close(()=>r()));store.close();}
});


test('simulator MQTT applies rollback and never revives an expired offline deployment on reconnect',async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Config simulator'),actor=store.createUser({email:'config-simulator@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:'CONFIG-SIM',model:'Mini',locationId:location.id}),credential=store.devices.issueCredential(actor,device.id);
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const runtime=await attachRuntime(server,store,{tickMs:20});
 const dir=mkdtempSync(join(tmpdir(),'configuration-sim-'));const options={url:`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`,deviceId:device.id,workspaceId:ws.id,credential,stateFile:join(dir,'state.sqlite')};
 let sim=await startSimulator(options);
 const state=(id:string)=>store.configuration.report(actor,null,'simulation').deployments.find(d=>d.id===id)!;
 const publish=(price:number)=>{const draft=store.configuration.saveDraft(actor,{locationId:null,source:'simulation',config:{...config,packages:[{...config.packages[0],priceMinor:price}]},reason:'Simulated pricing'});return store.configuration.publish(actor,draft.id,draft.revision,store.configuration.preview(actor,draft.id).expectedVersionId);};
 try{
  await eventually(()=>store.devices.get(ws.id,device.id)!.configCapabilities.length===2);
  const first=publish(2500);await eventually(()=>state(first.deployments[0].id).status==='applied');
  const second=publish(3000);await eventually(()=>state(second.deployments[0].id).status==='applied');
  const rollback=store.configuration.rollback(actor,second.deployments[0].id,first.version.id);await eventually(()=>state(rollback.id).status==='applied');
  assert.equal(store.configuration.report(actor,null,'simulation').devices[0].confirmedVersionId,first.version.id);
  await sim.close();const offline=publish(3500);store.configuration.expire(offline.deployments[0].expiresAt+1);
  sim=await startSimulator(options);await eventually(()=>store.devices.get(ws.id,device.id)!.connectionState==='online');
  assert.equal(state(offline.deployments[0].id).status,'expired');assert.equal(store.devices.get(ws.id,device.id)!.configVersion,first.version.id);
 }finally{await sim.close();await runtime.close();await new Promise<void>(r=>server.close(()=>r()));store.close();rmSync(dir,{recursive:true,force:true});}
});


test('UI ephemeral simulation can apply configuration and restart with explicit observed-version retry',async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('UI simulator'),actor=store.createUser({email:'ui-config@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'UI simulator',serial:'UI-CONFIG',model:'Mini',locationId:location.id});
 const server=createApp({store}).listen(0,'127.0.0.1');await once(server,'listening');const simulation=new SimulationService(store,()=>`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`);const runtime=await attachRuntime(server,store,{tickMs:20,simulation});
 const publish=()=>{const draft=store.configuration.saveDraft(actor,{locationId:null,source:'simulation',config,reason:'UI simulation'});return store.configuration.publish(actor,draft.id,draft.revision,store.configuration.preview(actor,draft.id).expectedVersionId);};
 const state=(id:string)=>store.configuration.report(actor,null,'simulation').deployments.find(d=>d.id===id)!;
 try{
  await simulation.start(actor,device.id,'success');await eventually(()=>store.devices.get(ws.id,device.id)!.configCapabilities.length===2);
  assert.equal(store.devices.get(ws.id,device.id)!.credentialStatus,'not-issued');
  const first=publish();await eventually(()=>state(first.deployments[0].id).status==='applied');
  await simulation.stop(actor,device.id);await simulation.start(actor,device.id,'success');await eventually(()=>store.devices.get(ws.id,device.id)!.configVersion==='1'&&store.devices.get(ws.id,device.id)!.connectionState==='online');
  const retry=store.configuration.retry(actor,first.deployments[0].id);await eventually(()=>state(retry.id).status==='applied');assert.equal(retry.expectedVersionId,'1');
  await simulation.stop(actor,device.id);const next=publish();assert.equal(store.configuration.command(device,'simulation',next.deployments[0].id),null);
 }finally{await runtime.close();await new Promise<void>(r=>server.close(()=>r()));store.close();}
});
