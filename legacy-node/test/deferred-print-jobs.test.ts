import test from 'node:test';
import assert from 'node:assert/strict';
import {randomUUID} from 'node:crypto';
import {PlatformStore} from '../src/store.js';

function fixture() {
 const store=new PlatformStore(':memory:'),ws=store.createWorkspace('Deferred');
 const actor=store.createUser({email:'deferred@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'});
 const location=store.devices.addLocation(actor,{name:'Shop'});
 const source=store.devices.register(actor,{name:'Camera',serial:randomUUID(),model:'Mini',locationId:location.id});
 const target=store.devices.register(actor,{name:'Printer',serial:randomUUID(),model:'Mini',locationId:location.id});
 const db=store['db'],orderId=randomUUID(),now=Date.now(),photos=[`${ws.id}/${source.id}/${orderId}/one.jpg`];
 return {store,db,actor,source,target,orderId,now,photos};
}
function deferred() {
 const f=fixture();
 for(const device of [f.source,f.target]) {
  const row=f.db.prepare('SELECT ownership_started_at FROM devices WHERE id=?').get(device.id)!;
  f.db.prepare("INSERT INTO device_print_settings(workspace_id,device_id,mode,copies,enabled_printer,revision,operator_id,ownership_started_at,location_id) VALUES (?,?,'deferred',2,1,1,?,?,?)").run(f.actor.workspaceId,device.id,f.actor.id,row.ownership_started_at,device.locationId);
  f.db.prepare("UPDATE devices SET print_protocol=1,observation_source='simulation' WHERE id=?").run(device.id);
 }
 f.store.orders.ingest(f.source,{orderId:f.orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:f.now,photoCount:1,photos:f.photos},'simulation',f.now);
 f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:'paid'},f.now);
 return f;
}
test('payment workflow joins enclosing transaction and rolls back with its durable queue',()=>{
 const f=fixture();try {
  f.store.orders.ingest(f.source,{orderId:f.orderId,transactionId:randomUUID(),amountMinor:2000,currency:'CNY',paidAt:f.now,photoCount:1,photos:f.photos},'simulation',f.now);
  f.db.exec('BEGIN IMMEDIATE');
  f.store.workflows.simulatePayment(f.actor,f.orderId,{requestKey:'paid'},f.now);
  f.db.exec('ROLLBACK');
  assert.equal(f.store.workflows.summary(f.actor.workspaceId,f.orderId).confirmedAmountMinor,0);
 }finally{if(f.db.isTransaction)f.db.exec('ROLLBACK');f.store.close();}
});
test('deferred entitlement releases once to selected printer and authorizes target materials and receipts',()=>{
 const f=deferred();try {
  assert.equal(f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.state,'awaiting_scan');
  assert.deepEqual(f.store.printJobs.commands(f.source,'simulation'),[]);
  assert.throws(()=>f.store.printJobs.retry(f.actor,f.orderId,randomUUID(),'Bypass scan'),/customer|release|scan/i);
  const a=f.store.printJobs.releaseDeferred(f.actor,f.orderId,f.target.id,'scan',f.now);
  assert.equal(f.store.printJobs.releaseDeferred(f.actor,f.orderId,f.target.id,'scan',f.now).id,a.id);
  assert.throws(()=>f.store.printJobs.releaseDeferred(f.actor,f.orderId,f.source.id,'again'),/already|conflict/i);
  assert.deepEqual(f.store.printJobs.commands(f.source,'simulation'),[]);
  const command=f.store.printJobs.commands(f.target,'simulation',f.now)[0]!;
  assert.equal(command.manifestPath,`/device-print/${f.orderId}/${a.id}/materials`);
  assert.equal(f.store.printJobs.forwarded(f.target,'simulation',command,f.now),true);
  assert.deepEqual(f.store.printJobs.printMaterials(f.target,'simulation',f.orderId,a.id),[{key:f.photos[0],index:0}]);
  assert.throws(()=>f.store.printJobs.printMaterials(f.source,'simulation',f.orderId,a.id),/scope|target|authorized/i);
  const event={id:randomUUID(),orderId:f.orderId,operationId:a.id,stage:'print' as const,status:'succeeded' as const,sequence:1,occurredAt:f.now,message:'Done'};
  assert.throws(()=>f.store.workflows.ingestFulfillment(f.source,event,f.now),/scope|target|own/i);
  assert.equal(f.store.workflows.ingestFulfillment(f.target,event,f.now),true);
  f.store.printJobs.ingest(f.target,{...event,printedCopies:2,wastedCopies:0},'simulation',f.now);
  assert.equal(f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.state,'completed');
 }finally{f.store.close();}
});
test('deferred dispatch and materials recheck deletion and selected printer custody',()=>{
 const f=deferred();try {
  const a=f.store.printJobs.releaseDeferred(f.actor,f.orderId,f.target.id,'scan',f.now);
  f.store.orders.beginDelete(f.actor,f.orderId,0);
  assert.deepEqual(f.store.printJobs.commands(f.target,'simulation'),[]);
  assert.throws(()=>f.store.printJobs.printMaterials(f.target,'simulation',f.orderId,a.id),/photo|material|delet/i);
 }finally{f.store.close();}
 const g=deferred();try {
  const a=g.store.printJobs.releaseDeferred(g.actor,g.orderId,g.target.id,'scan',g.now);
  g.db.prepare('UPDATE devices SET ownership_started_at=ownership_started_at+1 WHERE id=?').run(g.target.id);
  assert.deepEqual(g.store.printJobs.commands(g.target,'simulation'),[]);
  assert.throws(()=>g.store.printJobs.printMaterials(g.target,'simulation',g.orderId,a.id),/ownership|settings|custody/i);
 }finally{g.store.close();}
});
test('deferred release rejects incomplete photos, refund holds and foreign or disabled printers',()=>{
 for(const scenario of ['incomplete','refund','disabled','source','foreign'] as const) {
  const f=deferred();try {
   let target=f.target.id;
   if(scenario==='incomplete')f.db.prepare("UPDATE device_orders SET photos_json='[]' WHERE workspace_id=? AND order_id=?").run(f.actor.workspaceId,f.orderId);
   if(scenario==='refund')f.store.workflows.requestRefund(f.actor,f.orderId,{requestKey:'refund',amountMinor:100,reason:'Cancel'});
   if(scenario==='disabled')f.db.prepare('UPDATE device_print_settings SET enabled_printer=0 WHERE device_id=?').run(target);
   if(scenario==='source')f.db.prepare("UPDATE devices SET observation_source='device' WHERE id=?").run(target);
   if(scenario==='foreign')target='outside-dealer';
   assert.throws(()=>f.store.printJobs.releaseDeferred(f.actor,f.orderId,target,'scan'),/photos|refund|disabled|source|dealer/i);
   assert.equal(f.store.printJobs.summary(f.actor.workspaceId,f.orderId)!.attempts.length,0);
  }finally{f.store.close();}
 }
});
test('partial deferred recovery retains selected target and frozen materials without a second customer release',()=>{
 const f=deferred();try {
  const initial=f.store.printJobs.releaseDeferred(f.actor,f.orderId,f.target.id,'scan',f.now);
  f.store.printJobs.ingest(f.target,{operationId:initial.id,orderId:f.orderId,status:'failed',occurredAt:f.now,printedCopies:1,wastedCopies:1},'simulation',f.now);
  const retry=f.store.printJobs.retry(f.actor,f.orderId,randomUUID(),'Remaining copy',f.now);
  assert.equal(retry.copies,1);assert.equal(retry.targetDeviceId,f.target.id);assert.deepEqual(retry.manifestKeys,f.photos);
  assert.deepEqual(f.store.printJobs.commands(f.source,'simulation'),[]);
  assert.equal(f.store.printJobs.commands(f.target,'simulation',f.now)[0]!.id,retry.id);
  assert.throws(()=>f.store.printJobs.releaseDeferred(f.actor,f.orderId,f.target.id,'another'),/already/i);
 }finally{f.store.close();}
});
test('sent deferred receipts survive printer disablement but reject changed custody',()=>{
 const f=deferred();try {
  const a=f.store.printJobs.releaseDeferred(f.actor,f.orderId,f.target.id,'scan',f.now);
  const command=f.store.printJobs.commands(f.target,'simulation',f.now)[0]!;
  assert.equal(f.store.printJobs.forwarded(f.target,'simulation',command,f.now),true);
  f.db.prepare('UPDATE device_print_settings SET enabled_printer=0 WHERE device_id=?').run(f.target.id);
  f.db.prepare("UPDATE devices SET print_protocol=0,lifecycle_state='disabled' WHERE id=?").run(f.target.id);
  assert.equal(f.store.printJobs.acceptsReceipt(f.target,f.orderId,a.id,'simulation'),true);
  f.db.prepare('UPDATE devices SET ownership_started_at=ownership_started_at+1 WHERE id=?').run(f.target.id);
  assert.equal(f.store.printJobs.acceptsReceipt(f.target,f.orderId,a.id,'simulation'),false);
 }finally{f.store.close();}
});
test('deferred materials reauthorize the original operator after dispatch',()=>{
 const f=deferred();try {
  const a=f.store.printJobs.releaseDeferred(f.actor,f.orderId,f.target.id,'scan',f.now);
  const command=f.store.printJobs.commands(f.target,'simulation',f.now)[0]!;
  f.store.printJobs.forwarded(f.target,'simulation',command,f.now);
  f.db.prepare('UPDATE users SET must_change_password=1 WHERE id=?').run(f.actor.id);
  assert.throws(()=>f.store.printJobs.printMaterials(f.target,'simulation',f.orderId,a.id),/authorized/i);
 }finally{f.store.close();}
});
