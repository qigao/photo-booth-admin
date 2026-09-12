import test from 'node:test';
import assert from 'node:assert/strict';
import {mkdtempSync,rmSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {DatabaseSync} from 'node:sqlite';
import {PlatformStore} from '../src/store.js';

test('migration30 preserves legacy customer cookies, claimed albums and pending payments',()=>{
 const dir=mkdtempSync(join(tmpdir(),'identity-migration-')),file=join(dir,'db.sqlite');let store:PlatformStore|undefined=new PlatformStore(file);
 try {
  const ws=store.createWorkspace('Old customer'),actor=store.createUser({email:'identity-migration@test.com',passwordHash:'unused',workspaceId:ws.id,role:'admin'}),location=store.devices.addLocation(actor,{name:'Shop'}),device=store.devices.register(actor,{name:'Booth',serial:'IDENTITY-MIGRATION',model:'Mini',locationId:location.id});
  store.orders.ingest(device,{orderId:'old-order',transactionId:'old-txn',amountMinor:2500,currency:'CNY',paidAt:1,photoCount:1,photos:[`${ws.id}/${device.id}/old-order/photo.jpg`]},'simulation',1);
  const customer=store.customerPrint.createCustomer(),claim=store.customerPrint.issueAlbumClaim(actor,'old-order');store.customerPrint.claimAlbum(customer.id,claim.token);const payment=store.customerPrint.requestPayment(customer.id,'old-order','alipay','old-payment');
  store.close();store=undefined;
  const old=new DatabaseSync(file);
  // Recreate the exact schema29 customer tables. The fixture has one session per account.
  old.exec(`DROP TABLE customer_account_links; DROP TABLE customer_platform_identities;
   CREATE TABLE sessions29(id TEXT PRIMARY KEY,token_hash TEXT NOT NULL UNIQUE,csrf TEXT NOT NULL,expires_at INTEGER NOT NULL,revoked_at INTEGER) STRICT;
   INSERT INTO sessions29 SELECT customer_id,token_hash,csrf,expires_at,revoked_at FROM customer_sessions;
   CREATE TABLE claims29(token_hash TEXT PRIMARY KEY,workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,issuer_id TEXT NOT NULL REFERENCES users(id),expires_at INTEGER NOT NULL,consumed_by TEXT REFERENCES sessions29(id),consumed_at INTEGER,FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   INSERT INTO claims29 SELECT * FROM customer_album_claims;
   CREATE TABLE albums29(workspace_id TEXT NOT NULL,order_id TEXT NOT NULL,customer_id TEXT NOT NULL REFERENCES sessions29(id),operator_id TEXT NOT NULL REFERENCES users(id),created_at INTEGER NOT NULL,PRIMARY KEY(workspace_id,order_id),FOREIGN KEY(workspace_id,order_id) REFERENCES device_orders(workspace_id,order_id)) STRICT;
   INSERT INTO albums29 SELECT * FROM customer_albums;
   DROP TABLE customer_album_claims; DROP TABLE customer_albums; DROP TABLE customer_sessions; DROP TABLE customer_accounts;
   ALTER TABLE sessions29 RENAME TO customer_sessions; ALTER TABLE claims29 RENAME TO customer_album_claims; ALTER TABLE albums29 RENAME TO customer_albums;
   CREATE INDEX customer_album_claim_order ON customer_album_claims(workspace_id,order_id); CREATE INDEX customer_album_owner ON customer_albums(customer_id,created_at);
   DROP TABLE IF EXISTS print_compensations; ALTER TABLE refund_requests DROP COLUMN early_refund;
   DELETE FROM schema_migrations WHERE version>=30;`);
  const snapshots=['device_orders','customer_album_claims','customer_albums','customer_payment_requests'].map(table=>({table,rows:old.prepare(`SELECT * FROM ${table}`).all()}));old.close();
  store=new PlatformStore(file);const db=new DatabaseSync(file,{readOnly:true});try {
   assert.equal(db.prepare('SELECT MAX(version) version FROM schema_migrations').get()!.version,31);
   assert.deepEqual(db.prepare('PRAGMA foreign_key_check').all(),[]);
   for(const {table,rows} of snapshots)assert.deepEqual(db.prepare(`SELECT * FROM ${table}`).all(),rows);
  }finally{db.close();}
  assert.equal(store.customerPrint.customer(customer.token)!.id,customer.id);assert.equal(store.customerPrint.album(customer.id,'old-order').orderId,'old-order');
  store.customerPrint.processPayment(payment.id);assert.equal(store.workflows.summary(ws.id,'old-order').confirmedAmountMinor,2500);
 }finally{store?.close();rmSync(dir,{recursive:true,force:true});}
});
