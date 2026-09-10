import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openDatabase } from '../src/database.js';
import { OrderWorkflowStore } from '../src/order-workflows.js';
import { RegistryError, type Device } from '../src/devices/types.js';
import type { Permission } from '../src/permissions.js';
import type { User } from '../src/types.js';

const actor = (id: string, workspaceId = 'ws'): User => ({ id, email: `${id}@example.com`, workspaceId, workspaceName: workspaceId, role: 'admin' });

test('simulated channels bind dealer receipts and refund retries to their original route', () => {
  for (const provider of ['alipay','wechat','paypal'] as const) {
    const {db,store}=setup();
    try {
      const input={requestKey:'pay',provider};
      const paid=store.simulatePayment(actor('payer'),'order',input,2000);
      assert.equal(paid.provider,provider);
      assert.match(paid.merchantId!,/^sim-merchant:/);
      assert.match(paid.providerReference!,/^sim-payment:/);
      assert.deepEqual(store.simulatePayment(actor('payer'),'order',input,3000),paid);
      assert.throws(()=>store.simulatePayment(actor('payer'),'order',{...input,provider:provider==='alipay'?'paypal':'alipay'}),/Conflicting payment request/);
      assert.throws(()=>store.simulatePayment(actor('payer'),'order',{requestKey:'other',provider:provider==='alipay'?'paypal':'alipay'}),/one payment channel/);
      assert.throws(()=>store.simulatePayment(actor('payer','other-dealer'),'order',input),/Order not found/);
      const refund=store.requestRefund(actor('requester'),'order',{requestKey:'refund',amountMinor:1000,reason:'Partial print'},4000);
      assert.equal(refund.provider,provider);assert.equal(refund.merchantId,paid.merchantId);
      assert.deepEqual(refund.paymentIds,[paid.id]);
      store.approveRefund(actor('reviewer'),refund.id,true,'Checked',5000);
      const failed=store.processSimulatedRefund(actor('processor'),refund.id,'failure',6000);
      const succeeded=store.processSimulatedRefund(actor('processor'),refund.id,'success',7000);
      assert.equal(succeeded.providerReference,failed.providerReference);
      assert.match(succeeded.providerReference!,/^sim-refund:/);
      assert.equal(succeeded.provider,provider);assert.equal(succeeded.merchantId,paid.merchantId);
      assert.equal(succeeded.processorSource,'simulation');assert.equal(succeeded.attempts,2);
    } finally {db.close();}
  }
});

test('invalid provider and mixed real/simulated evidence cannot produce simulated refunds',()=>{
  const {db,store}=setup();
  try {
    assert.throws(()=>store.simulatePayment(actor('payer'),'order',{requestKey:'invalid',provider:'stripe'}),/Invalid payment provider/);
    assert.equal(store.summary('ws','order').channelPayments.length,0);
    store.simulatePayment(actor('payer'),'order',{requestKey:'sim',provider:'alipay',amountMinor:500},2000);
    db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES ('real','ws','order','real',2000,'CNY','confirmed','channel',2,2)").run();
    const refund=store.requestRefund(actor('requester'),'order',{requestKey:'refund',amountMinor:2500,reason:'All'},3000);
    store.approveRefund(actor('reviewer'),refund.id,true,'Checked',4000);
    assert.throws(()=>store.processSimulatedRefund(actor('processor'),refund.id,'success',5000),/configured payment adapter/);
    assert.equal(store.summary('ws','order').refunds[0].status,'approved');
  }finally{db.close();}
});

test('legacy receipts stay unattributed and remain refundable without inventing channel evidence',()=>{
  const {db,store}=setup();
  try {
    db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,actor_id,status,source,created_at,updated_at) VALUES ('old','ws','order','old',2500,'CNY','payer','confirmed','simulation',2,2)").run();
    assert.equal(store.simulatePayment(actor('payer'),'order',{requestKey:'old'}).provider,null);
    assert.throws(()=>store.simulatePayment(actor('payer'),'order',{requestKey:'new',provider:'paypal'}),/one payment channel/);
    const refund=store.requestRefund(actor('requester'),'order',{requestKey:'refund',amountMinor:2500,reason:'Legacy order'});
    assert.equal(refund.provider,null);
    store.approveRefund(actor('reviewer'),refund.id,true,'Checked');
    // An already-existing pre-migration refund has no payment ID snapshot.
    db.prepare("UPDATE refund_requests SET payment_ids_json='[]' WHERE id=?").run(refund.id);
    const processed=store.processSimulatedRefund(actor('processor'),refund.id,'success');
    assert.equal(processed.status,'succeeded');assert.equal(processed.providerReference,null);
  }finally{db.close();}
});

test('refund snapshots reject changed routes and foreign-dealer processing without changing state',()=>{
  const {db,store}=setup();
  try {
    const payment=store.simulatePayment(actor('payer'),'order',{requestKey:'payment',provider:'wechat'});
    const refund=store.requestRefund(actor('requester'),'order',{requestKey:'refund',amountMinor:2500,reason:'Full refund'});
    store.approveRefund(actor('reviewer'),refund.id,true,'Checked');
    assert.throws(()=>store.processSimulatedRefund(actor('processor','foreign'),refund.id,'success'),/Refund not found/);
    db.prepare('UPDATE channel_payments SET merchant_id=? WHERE id=?').run('foreign-merchant',payment.id);
    assert.throws(()=>store.processSimulatedRefund(actor('processor'),refund.id,'success'),/route no longer matches/);
    assert.equal(store.summary('ws','order').refunds[0].status,'approved');
    assert.equal(store.summary('ws','order').refunds[0].attempts,0);
  }finally{db.close();}
});

function setup(source: 'device' | 'simulation' = 'simulation') {
  const db = openDatabase(':memory:');
  db.prepare('INSERT INTO workspaces(id,name) VALUES (?,?)').run('ws', 'Workflow');
  db.prepare("INSERT INTO locations(id,workspace_id,name,address) VALUES ('loc','ws','Store','')").run();
  db.prepare("INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('dev','ws','loc','Booth','FLOW-1','Mini',1)").run();
  db.prepare('INSERT INTO reported_payments(workspace_id,transaction_id,device_id,amount_minor,currency,occurred_at,received_at,source,location_id) VALUES (?,?,?,?,?,?,?,?,?)').run('ws','txn','dev',2500,'CNY',1000,1000,source,'loc');
  db.prepare("INSERT INTO device_orders(workspace_id,order_id,device_id,transaction_id,photo_count,photos_json,received_at,updated_at,location_id,device_name,device_serial) VALUES ('ws','order','dev','txn',0,'[]',1000,1000,'loc','Booth','FLOW-1')").run();
  const permissions: Permission[] = [];
  const audits: string[] = [];
  const store = new OrderWorkflowStore(db, (_subject, permission, locationId) => {
    assert.equal(db.isTransaction, true);
    assert.equal(locationId, 'loc');
    permissions.push(permission);
  }, (_subject, action) => { assert.equal(db.isTransaction, true); audits.push(action); });
  return { db, store, permissions, audits, device: { id:'dev', workspaceId:'ws', locationId:'loc' } as Device };
}

test('migration 14 adds workflow and device command capability schema', () => {
  const db = openDatabase(':memory:');
  try {
    assert.equal(db.prepare('SELECT version FROM schema_migrations WHERE version=14').get()?.version, 14);
    const device = db.prepare("SELECT dflt_value FROM pragma_table_info('devices') WHERE name='capabilities_json'").get();
    assert.equal(device?.dflt_value, "'[]'");
    const command = db.prepare("SELECT COUNT(*) count FROM pragma_table_info('device_commands') WHERE name IN ('type','order_id','reason')").get();
    assert.equal(command?.count, 3);
    for (const table of ['payment_attempts','channel_payments','order_fulfillment_events','refund_requests','refund_events'])
      assert.equal(db.prepare("SELECT COUNT(*) count FROM sqlite_master WHERE type='table' AND name=?").get(table)?.count, 1);
  } finally { db.close(); }
});

test('simulated confirmation is idempotent by exact request and reserves refundable amount', () => {
  const {db,store,permissions,audits}=setup();
  try {
    const payment=store.simulatePayment(actor('payer'),'order',{requestKey:'pay-key',amountMinor:2500},2000);
    assert.deepEqual(store.simulatePayment(actor('payer'),'order',{requestKey:'pay-key',amountMinor:2500},3000),payment);
    assert.throws(()=>store.simulatePayment(actor('other-payer'),'order',{requestKey:'pay-key',amountMinor:2500},3000),e=>e instanceof RegistryError&&e.status===409);
    assert.throws(()=>store.simulatePayment(actor('payer'),'order',{requestKey:'pay-key',amountMinor:2400},3000),e=>e instanceof RegistryError&&e.status===409);
    const refund=store.requestRefund(actor('requester'),'order',{requestKey:'refund-key',amountMinor:2000,reason:'Customer request'},4000);
    assert.deepEqual(store.requestRefund(actor('requester'),'order',{requestKey:'refund-key',amountMinor:2000,reason:'Customer request'},5000),refund);
    assert.throws(()=>store.requestRefund(actor('other-requester'),'order',{requestKey:'refund-key',amountMinor:2000,reason:'Customer request'},5000),e=>e instanceof RegistryError&&e.status===409);
    assert.throws(()=>store.requestRefund(actor('requester'),'order',{requestKey:'refund-2',amountMinor:501,reason:'Too much'},5000),e=>e instanceof RegistryError&&e.status===409);
    assert.deepEqual(permissions,['order.manage','order.manage','order.manage','order.manage','refund.request','refund.request','refund.request','refund.request']);
    assert.deepEqual(audits,['order.payment.simulated','order.refund.requested']);
  } finally { db.close(); }
});

test('refund approval forbids self approval and simulated processing retries failures', () => {
  const {db,store,audits}=setup();
  try {
    store.simulatePayment(actor('payer'),'order',{requestKey:'pay'},2000);
    const refund=store.requestRefund(actor('same'),'order',{requestKey:'refund',amountMinor:2500,reason:'All'},3000);
    assert.throws(()=>store.approveRefund(actor('same'),refund.id,true,'ok',4000),e=>e instanceof RegistryError&&e.status===409);
    const approved=store.approveRefund(actor('approver'),refund.id,true,'Checked',4000);
    assert.equal(approved.status,'approved');
    assert.deepEqual(store.approveRefund(actor('approver'),refund.id,true,'Checked',4500),approved);
    assert.equal(store.processSimulatedRefund(actor('processor'),refund.id,'failure',5000).status,'failed');
    assert.equal(store.processSimulatedRefund(actor('processor'),refund.id,'success',6000).status,'succeeded');
    const summary=store.summary('ws','order');
    assert.equal(summary.confirmedAmountMinor,2500);
    assert.equal(summary.refunds[0].attempts,2);
    assert.equal(summary.refunds[0].status,'succeeded');
    assert.deepEqual(audits,['order.payment.simulated','order.refund.requested','order.refund.approved','order.refund.failed','order.refund.succeeded']);
  } finally { db.close(); }
});

test('real orders reject simulation and approvals remain adapter-ready', () => {
  const {db,store}=setup('device');
  try {
    assert.throws(()=>store.simulatePayment(actor('payer'),'order',{requestKey:'pay'},2000),e=>e instanceof RegistryError&&e.status===409);
    db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES ('channel','ws','order','provider-key',2500,'CNY','confirmed','channel',2,2)").run();
    const refund=store.requestRefund(actor('requester'),'order',{requestKey:'refund',amountMinor:2500,reason:'All'},3000);
    assert.equal(store.approveRefund(actor('approver'),refund.id,true,'Checked',4000).status,'approved');
    assert.throws(()=>store.processSimulatedRefund(actor('processor'),refund.id,'success',5000),e=>e instanceof RegistryError&&e.status===409);
  } finally { db.close(); }
});

test('money aggregation rejects values beyond safe integer currency arithmetic', () => {
  const {db,store}=setup();
  try {
    store.simulatePayment(actor('payer'),'order',{requestKey:'large-1',amountMinor:Number.MAX_SAFE_INTEGER},2000);
    store.simulatePayment(actor('payer'),'order',{requestKey:'large-2',amountMinor:Number.MAX_SAFE_INTEGER},2001);
    assert.throws(()=>store.summary('ws','order'),e=>e instanceof RegistryError&&e.status===422);
  } finally { db.close(); }
});

test('retrying a failed refund rechecks funds released to another request', () => {
  const {db,store}=setup();
  try {
    store.simulatePayment(actor('payer'),'order',{requestKey:'pay'},2000);
    const first=store.requestRefund(actor('first'),'order',{requestKey:'first',amountMinor:2500,reason:'First'},3000);
    store.approveRefund(actor('approver'),first.id,true,'Checked',4000);
    store.processSimulatedRefund(actor('processor'),first.id,'failure',5000);
    store.requestRefund(actor('second'),'order',{requestKey:'second',amountMinor:2500,reason:'Second'},6000);
    assert.throws(()=>store.processSimulatedRefund(actor('processor'),first.id,'success',7000),e=>e instanceof RegistryError&&e.status===409);
  } finally { db.close(); }
});

test('fulfillment ingestion deduplicates, ignores stale regressions and rejects unknown orders for retry', () => {
  const {db,store,device}=setup();
  try {
    const event={id:'event-1',orderId:'order',operationId:'print-1',stage:'print' as const,status:'succeeded' as const,sequence:2,occurredAt:2000,message:'done'};
    assert.equal(store.ingestFulfillment(device,event,2100),true);
    assert.equal(store.ingestFulfillment(device,event,2200),false);
    assert.equal(store.ingestFulfillment(device,{...event,id:'event-2',status:'failed',sequence:1,occurredAt:1500},2300),false);
    assert.equal(store.ingestFulfillment(device,{...event,id:'event-3',status:'running',sequence:3},2300),false);
    assert.throws(()=>store.ingestFulfillment(device,{...event,id:'event-4',stage:'upload',sequence:4},2400),e=>e instanceof RegistryError&&e.status===409);
    const summary=store.summary('ws','order');
    assert.equal(summary.stages[0].status,'succeeded');
    assert.deepEqual(summary.timeline.filter(item=>item.kind==='fulfillment').map(item=>[item.id,item.accepted]),[['event-2',0],['event-1',1],['event-3',0]]);
    assert.throws(()=>store.ingestFulfillment(device,{...event,id:'event-x',orderId:'missing'},2300),e=>e instanceof RegistryError&&e.status===409);
  } finally { db.close(); }
});

test('exception list scopes before counts and separates mismatch, unconfirmed and fulfillment failure', () => {
  const {db,store}=setup();
  try {
    store.simulatePayment(actor('payer'),'order',{requestKey:'pay',amountMinor:2400},2000);
    db.prepare("INSERT INTO order_fulfillment_events(id,workspace_id,order_id,device_id,operation_id,stage,status,sequence,occurred_at,received_at,message) VALUES ('failed','ws','order','dev','upload-1','upload','failed',1,2100,2100,'offline')").run();
    const rows=store.list('ws',{type:'payment_mismatch',page:'1'},['loc']);
    assert.equal(rows.total,1); assert.equal(rows.rows[0].reportedAmountMinor,2500); assert.equal(rows.rows[0].confirmedAmountMinor,2400);
    assert.equal(store.list('ws',{type:'stage_failed'},[]).total,0);
    assert.equal(store.list('ws',{type:'stage_failed',deviceId:'dev',source:'simulation',from:'1',to:'3000'},['loc']).total,1);
  } finally { db.close(); }
});

test('paid without uploaded photos uses actual photo keys after the grace period', () => {
  const {db,store}=setup();
  try {
    db.prepare('UPDATE device_orders SET photo_count=2 WHERE workspace_id=? AND order_id=?').run('ws','order');
    store.simulatePayment(actor('payer'),'order',{requestKey:'pay'},2000);
    assert.ok(store.summary('ws','order',122001).exceptions.includes('paid_no_photos'));
  } finally { db.close(); }
});

test('unconfirmed simulation orders retain simulation source and scoped selectors', () => {
  const {db,store}=setup();
  try {
    db.prepare("INSERT INTO locations(id,workspace_id,name,address) VALUES ('other-loc','ws','Other','')").run();
    db.prepare("INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('other-dev','ws','other-loc','Other booth','FLOW-2','Mini',1)").run();
    assert.equal(store.list('ws',{source:'simulation',type:'unconfirmed_payment'},['loc']).total,1);
    assert.deepEqual(store.selectors('ws',['loc']),{locations:[{id:'loc',name:'Store'}],devices:[{id:'dev',name:'Booth'}]});
    assert.deepEqual(store.selectors('ws',[]),{locations:[],devices:[]});
  } finally { db.close(); }
});

test('summary timeline combines payment, refund and fulfillment histories in time order', () => {
  const {db,store,device}=setup();
  try {
    store.simulatePayment(actor('payer'),'order',{requestKey:'pay'},2000);
    const refund=store.requestRefund(actor('requester'),'order',{requestKey:'refund',amountMinor:500,reason:'Partial'},3000);
    store.approveRefund(actor('approver'),refund.id,false,'Denied',4000);
    store.ingestFulfillment(device,{id:'capture',orderId:'order',operationId:'capture-1',stage:'capture',status:'succeeded',sequence:1,occurredAt:2500,message:'done'},2600);
    assert.deepEqual(store.summary('ws','order').timeline.map(item=>[item.kind,item.status,item.at]),[
      ['payment','confirmed',2000],['fulfillment','succeeded',2500],['refund','requested',3000],['refund','rejected',4000]
    ]);
  } finally { db.close(); }
});
