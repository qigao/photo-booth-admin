import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import {DatabaseSync} from 'node:sqlite';
import {createServer} from 'node:http';
import type {AddressInfo} from 'node:net';
import {SimulatorPrint} from '../src/simulator-print.js';
import {PlatformStore} from '../src/store.js';
import {SimulationService} from '../src/devices/simulation.js';
import {attachRuntime} from '../src/devices/runtime.js';

test('simulated deferred print validates manifest identity and persists its fingerprint for replay',()=>{
 const db=new DatabaseSync(':memory:');try {
  const printer=new SimulatorPrint(db),now=Date.now();
  const command={v:1,type:'print.execute',id:randomUUID(),jobId:randomUUID(),orderId:randomUUID(),copies:2,expiresAt:now+30000};
  const manifestPath=`/device-print/${command.orderId}/${command.id}/materials`;
  const first=printer.receive({...command,manifestPath},'success',now);
  assert.ok(first);assert.equal(JSON.parse(first[1]!).printedCopies,2);
  assert.match(JSON.parse(first[1]!).message,/simulated/i);
  assert.match(JSON.parse(first[1]!).message,/no.*fetch/i);
  assert.deepEqual(new SimulatorPrint(db).receive({...command,manifestPath,type:'print.query'},'failure',now+1),first);
  assert.equal(printer.receive(command,'success',now+1),null,'manifest cannot be removed from an existing attempt');
  for(const invalid of [`https://example.com${manifestPath}`,`//example.com${manifestPath}`,`${manifestPath}?override=1`,manifestPath.replace(command.orderId,randomUUID()),manifestPath.replace(command.id,randomUUID()),null]) {
   assert.equal(printer.receive({...command,manifestPath:invalid},'success',now),null);
  }
 }finally{db.close();}
});

test('backend simulator completes a deferred album at another printer through actual MQTT', {timeout:15000},async()=>{
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Deferred simulator');
 const actor=store.createUser({email:'deferred-simulator@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'});
 const source=store.devices.register(actor,{name:'Camera',serial:randomUUID(),model:'Mini',locationId:location.id});
 const target=store.devices.register(actor,{name:'Printer',serial:randomUUID(),model:'Mini',locationId:location.id});
 store.customerPrint.saveSettings(actor,source.id,{mode:'deferred',copies:2,enabledPrinter:false,expectedRevision:0});
 store.customerPrint.saveSettings(actor,target.id,{mode:'immediate',copies:1,enabledPrinter:true,expectedRevision:0});
 const server=createServer();
 const simulation=new SimulationService(store,()=>`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`);
 const runtime=await attachRuntime(server,store,{simulation,tickMs:20});
 await new Promise<void>(resolve=>server.listen(0,'127.0.0.1',resolve));
 const until=async(check:()=>boolean)=>{const deadline=Date.now()+3500;while(!check()){assert.ok(Date.now()<deadline,'Deferred simulator did not finish');await new Promise(resolve=>setTimeout(resolve,20));}};
 try {
  await simulation.start(actor,target.id,'success');
  await until(()=>store['db'].prepare('SELECT print_protocol FROM devices WHERE id=?').get(target.id)?.print_protocol===1);
  const orderId=randomUUID(),now=Date.now();
  store.telemetry.ingest(source,{v:1,id:randomUUID(),type:'order',orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:now,photoCount:1,photos:[`${ws.id}/${source.id}/${orderId}/photo.jpg`]},now,'simulation');
  const customer=store.customerPrint.createCustomer();
  store.customerPrint.claimAlbum(customer.id,store.customerPrint.issueAlbumClaim(actor,orderId).token);
  const payment=store.customerPrint.requestPayment(customer.id,orderId,'alipay',randomUUID());
  store.customerPrint.processPayment(payment.id);
  const attempt=store.customerPrint.requestPrint(customer.id,orderId,store.customerPrint.issuePrinterCode(actor,target.id).token,randomUUID());
  await until(()=>store.printJobs.summary(ws.id,orderId)?.state==='completed');
  const summary=store.printJobs.summary(ws.id,orderId)!;
  assert.equal(summary.printedCopies,2);assert.equal(summary.attempts.length,1);assert.equal(summary.attempts[0]!.id,attempt.id);
  assert.equal(store.devices.get(ws.id,target.id)?.credentialStatus,'not-issued');
  assert.equal(store['db'].prepare('SELECT device_id FROM order_fulfillment_events WHERE operation_id=? AND status=?').get(attempt.id,'succeeded')?.device_id,target.id);
 }finally{await runtime.close();await new Promise<void>(resolve=>server.close(()=>resolve()));store.close();}
});
