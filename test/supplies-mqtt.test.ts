import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { connectAsync } from 'mqtt';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';
import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { parseEvent } from '../src/devices/telemetry.js';

test('supplies reports and terminal print quantities use a strict bounded MQTT schema',()=>{
 const report={v:1,id:randomUUID(),type:'supplies',loadId:randomUUID(),sequence:1,paperRemaining:120,ribbonRemaining:150,printCounter:50,occurredAt:1000};
 assert.deepEqual(parseEvent(report),report);
 for(const patch of [{loadId:'wrong'},{sequence:-1},{sequence:1.5},{paperRemaining:-1},{ribbonRemaining:1000001},{printCounter:-1},{workspaceId:'forged'},{occurredAt:NaN}])assert.throws(()=>parseEvent({...report,...patch}));
 const print={v:1,id:randomUUID(),type:'fulfillment',orderId:randomUUID(),operationId:randomUUID(),stage:'print',status:'succeeded',sequence:2,occurredAt:1000,message:'Printed',printedCopies:2,wastedCopies:1,supplyLoadId:report.loadId};
 assert.deepEqual(parseEvent(print),print);
 for(const patch of [{printedCopies:-1},{printedCopies:0},{printedCopies:1001},{wastedCopies:1.5},{stage:'upload'},{status:'running'},{supplyLoadId:'bad'}])assert.throws(()=>parseEvent({...print,...patch}));
 assert.equal(parseEvent({...print,status:'failed',printedCopies:0,wastedCopies:1}).type,'fulfillment');
 const {printedCopies:_,wastedCopies:__,supplyLoadId:___,...legacy}=print;assert.deepEqual(parseEvent(legacy),legacy);
});


test('MQTT print results debit current supplies once and keep simulated and physical loads separate',{timeout:10000},async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Supplies MQTT');
 const actor=store.createUser({email:'supply-mqtt@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:'SUPPLY-MQTT',model:'Mini',locationId:location.id});
 store.supplies.configure(actor,{model:'Mini',source:'simulation',paperCapacity:100,ribbonCapacity:120,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20,reason:'Demo profile'});
 store.supplies.adjustStock(actor,{locationId:location.id,model:'Mini',source:'simulation',paperDelta:200,ribbonDelta:240,reason:'Demo stock'});
 const base=Date.now(),load=store.supplies.replace(actor,{deviceId:device.id,source:'simulation',paper:100,ribbon:120,reason:'Load supplies'},base);
 const credential=store.devices.issueCredential(actor,device.id),server=createServer(createApp({store})),runtime=await attachRuntime(server,store,{tickMs:20});
 await new Promise<void>(resolve=>server.listen(0,'127.0.0.1',resolve));
 const client=await connectAsync(`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`,{username:device.id,clientId:device.id,password:credential,protocolVersion:4,clean:true,keepalive:10,reconnectPeriod:0});
 const send=(event:unknown)=>new Promise<void>((resolve,reject)=>{
  const timer=setTimeout(()=>reject(new Error('MQTT receipt timeout')),2000);
  client.publish(`v1/${ws.id}/devices/${device.id}/events`,JSON.stringify(event),{qos:1},error=>{clearTimeout(timer);error?reject(error):resolve();});
 });
 try {
  await send({v:1,id:randomUUID(),type:'heartbeat',firmware:'sim-1',config:'1',health:'healthy',availability:'available'});
  const orderId=randomUUID();await send({v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:9999,currency:'CNY',paidAt:base+1,photoCount:0,photos:[]});
  assert.equal(store.supplies.detail(actor,device.id,'simulation').paperRemaining,100,'payment does not consume supplies');
  const report={v:1,id:randomUUID(),type:'supplies',loadId:load.id,sequence:1,paperRemaining:100,ribbonRemaining:120,printCounter:0,occurredAt:base+2};
  await send(report);
  const print={v:1,id:randomUUID(),type:'fulfillment',orderId,operationId:randomUUID(),stage:'print',status:'succeeded',sequence:1,occurredAt:base+3,message:'Simulated batch',printedCopies:85,wastedCopies:1,supplyLoadId:load.id};
  await send(print);await send(print);await send({...print,id:randomUUID(),sequence:2});
  let state=store.supplies.detail(actor,device.id,'simulation');assert.equal(state.paperRemaining,14);assert.equal(state.ribbonRemaining,34);assert.equal(state.availableCopies,14);assert.equal(state.low,true);
  assert.equal(store.supplies.detail(actor,device.id,'device').availableCopies,null);
  await send({...print,id:randomUUID(),operationId:randomUUID(),sequence:0,printedCopies:1,wastedCopies:0,occurredAt:base+4});
  assert.equal(store.supplies.detail(actor,device.id,'simulation').paperRemaining,13,'reprint new operation counts');
  store.supplies.replace(actor,{deviceId:device.id,source:'simulation',paper:100,ribbon:120,reason:'Replacement'},base+5);
  await send({...print,id:randomUUID(),operationId:randomUUID(),sequence:0,occurredAt:base+6});
  state=store.supplies.detail(actor,device.id,'simulation');assert.equal(state.paperRemaining,100,'old load does not debit replacement');
 }finally{await client.endAsync(true);await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});


test('delayed earlier print states cannot debit a replacement and make an already inferred debit uncertain',()=>{
 const store=new PlatformStore(':memory:');
 try {
  const ws=store.createWorkspace('Late print states'),actor=store.createUser({email:'late-print@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
  const loc=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Printer',serial:'LATE-PRINT',model:'Mini',locationId:loc.id}),t=Date.now();
  store.supplies.configure(actor,{model:'Mini',source:'device',paperCapacity:100,ribbonCapacity:100,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20});
  store.supplies.adjustStock(actor,{locationId:loc.id,model:'Mini',source:'device',paperDelta:100,ribbonDelta:100,reason:'Stock'});
  store.supplies.replace(actor,{deviceId:device.id,source:'device',paper:100,ribbon:100,reason:'Replacement'},t+20);
  const orderId=randomUUID();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),paidAt:t,amountMinor:2000,currency:'CNY',photoCount:0,photos:[]},t+21);
  const event=(operationId:string,status:string,sequence:number,occurredAt:number)=>({v:1,id:randomUUID(),type:'fulfillment',orderId,operationId,stage:'print',status,sequence,occurredAt,message:'Print state'});
  const first=randomUUID();store.telemetry.ingest(device,event(first,'running',1,t+30),t+31);
  assert.equal(store.telemetry.ingest(device,event(first,'queued',0,t+10),t+40),false);
  store.telemetry.ingest(device,event(first,'succeeded',2,t+50),t+51);
  assert.equal(store.supplies.detail(actor,device.id,'device').availableCopies,100);
  const second=randomUUID();store.telemetry.ingest(device,event(second,'succeeded',2,t+60),t+61);
  assert.equal(store.supplies.detail(actor,device.id,'device').availableCopies,99);
  store.telemetry.ingest(device,event(second,'queued',0,t+10),t+62);
  assert.equal(store.supplies.detail(actor,device.id,'device').availableCopies,null);
  assert.equal(store.supplies.detail(actor,device.id,'device').confidence,'uncertain');
 }finally{store.close();}
});
