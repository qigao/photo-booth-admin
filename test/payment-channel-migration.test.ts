import {test} from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {DatabaseSync} from 'node:sqlite';
import {PlatformStore} from '../src/store.js';
import {removePaymentChannelMigration} from './schema-fixtures.js';

test('migration 28 preserves historical payment/refund facts and leaves channel attribution unknown',()=>{
  const dir=mkdtempSync(join(tmpdir(),'payment-migration-')),file=join(dir,'db.sqlite');
  let store:PlatformStore|undefined=new PlatformStore(file);
  try{
    const workspace=store.createWorkspace('Dealer');
    const actor=store.createUser({email:'migration@test.com',passwordHash:'unused',workspaceId:workspace.id,role:'admin'});
    const location=store.devices.addLocation(actor,{name:'Shop'});
    const device=store.devices.register(actor,{name:'Booth',serial:'MIGRATE-PAY',model:'Mini',locationId:location.id});
    store.orders.ingest(device,{orderId:'order',transactionId:'txn',amountMinor:2500,currency:'CNY',paidAt:1,photoCount:0,photos:[]},'simulation',1);
    const payment=store.workflows.simulatePayment(actor,'order',{requestKey:'original'},2);
    const refund=store.workflows.requestRefund(actor,'order',{requestKey:'refund',amountMinor:1000,reason:'Original reason'},3);
    store.close();store=undefined;
    const old=new DatabaseSync(file);removePaymentChannelMigration(old);
    const tables=['channel_payments','payment_attempts','refund_requests','refund_events'];
    const snapshots=tables.map(table=>({table,columns:old.prepare(`PRAGMA table_info(${table})`).all().map(row=>String(row.name)),rows:old.prepare(`SELECT * FROM ${table} ORDER BY id`).all()}));old.close();
    store=new PlatformStore(file);
    const migrated=new DatabaseSync(file,{readOnly:true});
    try{
      assert.equal(migrated.prepare('SELECT MAX(version) version FROM schema_migrations').get()!.version,30);
      for(const snapshot of snapshots)assert.deepEqual(migrated.prepare(`SELECT ${snapshot.columns.join(',')} FROM ${snapshot.table} ORDER BY id`).all(),snapshot.rows);
      assert.deepEqual(migrated.prepare('PRAGMA foreign_key_check').all(),[]);
    }finally{migrated.close();}
    const summary=store.workflows.summary(workspace.id,'order');
    assert.equal(summary.channelPayments[0]!.id,payment.id);assert.equal(summary.channelPayments[0]!.provider,null);
    assert.equal(summary.refunds[0]!.id,refund.id);assert.equal(summary.refunds[0]!.provider,null);assert.deepEqual(summary.refunds[0]!.paymentIds,[]);
    assert.equal(summary.remainingRefundableMinor,1500);
  }finally{store?.close();rmSync(dir,{recursive:true,force:true});}
});
