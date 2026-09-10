import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdtempSync, readFileSync, appendFileSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { PlatformStore } from '../src/store.js';
import { DatabaseSync } from 'node:sqlite';
import { backupDatabase, restoreDatabase, inspectDatabase } from '../src/recovery.js';

test('inspection uses one read snapshot across concurrent atomic WAL commits', () => {
  const dir=mkdtempSync(join(tmpdir(),'frame-inspection-')),file=join(dir,'live.sqlite');
  const writer=new DatabaseSync(file);
  writer.exec('PRAGMA journal_mode=WAL; CREATE TABLE schema_migrations(version INTEGER); INSERT INTO schema_migrations VALUES(1); CREATE TABLE a(v INTEGER); CREATE TABLE z(v INTEGER); INSERT INTO a VALUES(0); INSERT INTO z VALUES(0)');
  const prepare=DatabaseSync.prototype.prepare;let changed=false;
  DatabaseSync.prototype.prepare=function(sql:string){
    if(sql.startsWith('SELECT * FROM "z"')&&!changed){changed=true;writer.exec('BEGIN IMMEDIATE; UPDATE a SET v=1; UPDATE z SET v=1; COMMIT');}
    return prepare.call(this,sql);
  };
  try {const result=inspectDatabase(file);assert.ok(changed);assert.equal(result.tables.a!.sha256,result.tables.z!.sha256,'both table hashes must describe the same committed state');}
  finally {DatabaseSync.prototype.prepare=prepare;writer.close();}
});

test('consistent WAL backup restores actual orders, settlement bills, permissions and photo tombstones', async () => {
  const dir=mkdtempSync(join(tmpdir(),'frame-recovery-')),file=join(dir,'live.sqlite'),bundle=join(dir,'bundle'),target=join(dir,'restored.sqlite');
  const store=new PlatformStore(file);
  try {
    const workspace=store.createWorkspace('Recovery'),actor=store.createUser({email:'restore@example.test',passwordHash:'test',workspaceId:workspace.id,role:'admin'});
    const location=store.devices.addLocation(actor,{name:'Restore location'}),device=store.devices.register(actor,{name:'Restore booth',serial:'RESTORE-BOOTH',model:'Mini',locationId:location.id});
    const orderId=randomUUID(),now=Date.now();
    store.orders.ingest(device,{orderId,transactionId:randomUUID(),amountMinor:1000,currency:'CNY',paidAt:now,photoCount:1,photos:[`${workspace.id}/${device.id}/${orderId}/a.jpg`]},'simulation',now);
    store.workflows.simulatePayment(actor,orderId,{requestKey:'restore-payment'},now);
    store.printJobs.plan(actor,orderId,2,'Restore print plan');
    const printAttemptId=store.printJobs.summary(workspace.id,orderId)!.attempts[0]!.id;
    const reconciliationCase=store.settlements.cases.open(actor,{locationId:location.id,orderId,source:'simulation',currency:'CNY',type:'missing_rule'});
    store.settlements.cases.change(actor,reconciliationCase.id,'claim',{revision:reconciliationCase.revision});
    store.settlements.addRule(actor,{locationId:location.id,currency:'CNY',effectiveAt:0,feeBps:100,fixedFeeMinor:0,platformBps:0});
    store.settlements.sync(actor,location.id);
    const bill=store.settlements.createBill(actor,{locationId:location.id,currency:'CNY',source:'simulation',from:now-1,to:now+1,requestKey:'restore-bill'});
    store.orders.beginCollectionDelete(actor,orderId);
    const stockInput={locationId:location.id,model:'Mini',source:'device',paperDelta:100,ribbonDelta:80,reason:'Recovery stock',requestKey:randomUUID()};
    const stockForm={...stockInput,expectedState:store.supplies.manualState(actor,'stock',stockInput)};store.supplies.applyManual(actor,'stock',stockForm);
    const manifest=await backupDatabase(file,bundle);
    assert.equal(manifest.tables.order_collection_deletions!.rows,1);
    assert.equal(manifest.schema,28);assert.ok(manifest.tables.device_orders);assert.ok(manifest.tables.settlement_bills);assert.ok(manifest.tables.memberships);assert.ok(manifest.tables.print_jobs);assert.ok(manifest.tables.print_attempts);
    store.devices.addLocation(actor,{name:'After backup'});
    await restoreDatabase(bundle,target);
    assert.deepEqual(inspectDatabase(target),{schema:manifest.schema,tables:manifest.tables});
    const restored=new PlatformStore(target);
    assert.equal(manifest.tables.supplies_manual_operations!.rows,1);restored.supplies.applyManual(actor,'stock',stockForm);assert.equal(restored.supplies.report(workspace.id,{source:'device'},null).inventory[0]!.paper,100);
    const restoredCase=restored.settlements.cases.get(workspace.id,reconciliationCase.id,null);
    assert.equal(restoredCase.ownerId,actor.id);assert.equal(restoredCase.history.length,2);assert.equal(restoredCase.status,'open');
    try {assert.equal(restored.devices.locations(workspace.id).length,1);restored.authorize(actor,'member.manage');assert.equal(restored.settlements.bill(workspace.id,bill.id,null).totals.dueMinor,990);assert.equal(restored.printJobs.summary(workspace.id,orderId)!.attempts[0]!.id,printAttemptId);assert.equal(restored.printJobs.summary(workspace.id,orderId)!.remainingCopies,2);}
    finally {restored.close();}
    await assert.rejects(()=>restoreDatabase(bundle,target),/exist/i);
    await assert.rejects(()=>backupDatabase(file,bundle),/exist/i);
    const original=readFileSync(join(bundle,'database.sqlite'));appendFileSync(join(bundle,'database.sqlite'),Buffer.from('corruption'));
    await assert.rejects(()=>restoreDatabase(bundle,join(dir,'corrupt.sqlite')),/checksum/i);
    assert.ok(original.length>0);
  } finally {store.close();}
});
