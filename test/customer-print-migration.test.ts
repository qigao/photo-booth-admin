import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {DatabaseSync} from 'node:sqlite';
import {PlatformStore} from '../src/store.js';
import {removeCustomerPrintMigration} from './schema-fixtures.js';

test('migration 29 preserves historical orders and immediate print jobs without guessing quantities',()=>{
 const dir=mkdtempSync(join(tmpdir(),'customer-print-migration-')),file=join(dir,'db.sqlite');
 let store:PlatformStore|undefined=new PlatformStore(file);
 try {
  const ws=store.createWorkspace('Migration shop'),actor=store.createUser({email:'customer-migration@test.com',passwordHash:'test',workspaceId:ws.id,role:'admin'});
  const location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:'CUSTOMER-MIGRATION',model:'Mini',locationId:location.id});
  store.orders.ingest(device,{orderId:'legacy-order',transactionId:'legacy-txn',amountMinor:1700,currency:'CNY',paidAt:1,photoCount:0,photos:[]},'simulation',1);
  store.workflows.simulatePayment(actor,'legacy-order',{requestKey:'legacy-pay'},2);
  const before=store.printJobs.summary(ws.id,'legacy-order');
  store.close();store=undefined;
  const previous=new DatabaseSync(file);removeCustomerPrintMigration(previous);
  const columns=previous.prepare('PRAGMA table_info(device_orders)').all().map(row=>String(row.name));
  const orders=previous.prepare(`SELECT ${columns.join(',')} FROM device_orders`).all();previous.close();
  store=new PlatformStore(file);
  const db=new DatabaseSync(file,{readOnly:true});
  try {
   assert.equal(db.prepare('SELECT MAX(version) version FROM schema_migrations').get()!.version,29);
   assert.deepEqual(db.prepare(`SELECT ${columns.join(',')} FROM device_orders`).all(),orders);
   assert.equal(db.prepare('SELECT print_snapshot_json snapshot FROM device_orders').get()!.snapshot,'null');
   assert.deepEqual(db.prepare('PRAGMA foreign_key_check').all(),[]);
  } finally {db.close();}
  assert.deepEqual(store.printJobs.summary(ws.id,'legacy-order'),before);
  assert.equal(before!.expectedCopies,null);assert.equal(before!.state,'awaiting_plan');
  store.customerPrint.saveSettings(actor,device.id,{mode:'deferred',copies:2,enabledPrinter:true,expectedRevision:0});
  assert.equal(store.printJobs.summary(ws.id,'legacy-order')!.state,'awaiting_plan');
 } finally {store?.close();rmSync(dir,{recursive:true,force:true});}
});
