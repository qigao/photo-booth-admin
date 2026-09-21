import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';
import { startSimulator } from './fixtures/simulator.js';

test('MQTT partial attempt debits actual supplies and successful refund does not restore paper',{timeout:15000},async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Print MQTT');
 const actor=store.createUser({email:'print-mqtt@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
 const approver=store.createUser({email:'print-review@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:randomUUID(),model:'Mini',locationId:location.id});
 store.supplies.configure(actor,{model:'Mini',source:'simulation',paperCapacity:100,ribbonCapacity:100,paperPerCopy:1,ribbonPerCopy:1,lowThresholdPercent:20,reason:'Profile'});
 store.supplies.adjustStock(actor,{locationId:location.id,model:'Mini',source:'simulation',paperDelta:100,ribbonDelta:100,reason:'Stock'});
 store.supplies.replace(actor,{deviceId:device.id,source:'simulation',paper:100,ribbon:100,reason:'Load'},Date.now()-10);
 const credential=store.devices.issueCredential(actor,device.id),server=createServer(createApp({store})),runtime=await attachRuntime(server,store,{tickMs:20});
 await new Promise<void>(resolve=>server.listen(0,'127.0.0.1',resolve));
 let simulator:Awaited<ReturnType<typeof startSimulator>>|undefined;
 try{
  simulator=await startSimulator({url:`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`,deviceId:device.id,workspaceId:ws.id,credential,stateFile:':memory:',printMode:'partial'});
  const orderId=randomUUID(),now=Date.now();store.telemetry.ingest(device,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:now,photoCount:0,photos:[]},now,'simulation');
  store.workflows.simulatePayment(actor,orderId,{requestKey:randomUUID()});store.printJobs.plan(actor,orderId,2,'Two-copy package');
  assert.equal(store.supplies.detail(actor,device.id,'simulation').paperRemaining,100);
  const deadline=Date.now()+5000;while(store.printJobs.summary(ws.id,orderId)?.state!=='partial'&&Date.now()<deadline)await new Promise(r=>setTimeout(r,25));
  const job=store.printJobs.summary(ws.id,orderId)!;assert.equal(job.state,'partial');assert.equal(job.printedCopies,1);assert.equal(job.remainingCopies,1);assert.equal(job.wastedCopies,1);
  assert.equal(store.supplies.detail(actor,device.id,'simulation').paperRemaining,98);
  assert.equal(job.consumables[0]?.paperBefore,100);assert.equal(job.consumables[0]?.paperAfter,98);
  const refund=store.workflows.requestRefund(actor,orderId,{requestKey:randomUUID(),amountMinor:1000,reason:'Missing copy'});store.workflows.approveRefund(approver,refund.id,true,'Checked');store.workflows.processSimulatedRefund(actor,refund.id,'success');
  assert.equal(store.supplies.detail(actor,device.id,'simulation').paperRemaining,98);
  assert.throws(()=>store.printJobs.retry(actor,orderId,randomUUID(),'Retry after refund'),/refund/i);
 }finally{await simulator?.close();await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
