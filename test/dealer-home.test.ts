import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openDatabase } from '../src/database.js';
import { DealerHomeStore, normalizeDealerHomeFilter } from '../src/dealer-home.js';
import { OperationsStore } from '../src/operations.js';
import { SettlementStore } from '../src/settlements.js';
import { OrderWorkflowStore } from '../src/order-workflows.js';
import type { User } from '../src/types.js';
import type { Permission } from '../src/permissions.js';
const actor: User = { id: 'u', workspaceId: 'w', workspaceName: 'W', email: 'u@x.test', role: 'admin' };
const now = Date.parse('2026-09-09T12:00:00Z');
const input = { from: '2026-09-01', to: '2026-09-09', timezone: 'UTC', source: 'channel' };

test('today workload reconciles scoped exception cohorts and omits revoked metrics without writes',()=>{
 const {db,store,permissions}=setup();try{
  const start=Date.parse('2026-09-09T00:00:00+08:00');
  order(db,'before',start-1);order(db,'today',start);order(db,'demo',start,'simulation');order(db,'hidden',start);
  db.exec("UPDATE device_orders SET location_id='b' WHERE order_id='hidden'");
  permissions.set('order.read',['a']);permissions.delete('settlement.read');
  const before=db.prepare('SELECT total_changes() n').get()!.n;
  const workload=store.todayWorkload(actor,'channel',now);
  assert.equal(workload.exceptions?.count,1);assert.equal(workload.settlements,undefined);
  assert.equal(workload.exceptions?.count,store.details(actor,{from:'2026-09-09',to:'2026-09-09',source:'channel'},'exceptions',1,now).total);
  assert.equal(store.todayWorkload(actor,'simulation',now).exceptions?.count,1);
  permissions.set('order.read',['b']);assert.equal(store.todayWorkload(actor,'channel',now).exceptions?.count,1);
  permissions.delete('order.read');assert.deepEqual(store.todayWorkload(actor,'channel',now),{});
  assert.equal(db.prepare('SELECT total_changes() n').get()!.n,before);
 }finally{db.close();}
});
test('today finance uses recorded success time, exact as-of bounds and scoped detail totals',()=>{
 const {db,store,permissions}=setup();try{
  const start=Date.parse('2026-09-09T00:00:00+08:00');order(db,'old',start-86400000);
  const payment=db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES (?,'w','old',?,?,'CNY','confirmed','channel',?,?)");
  for(const [id,at,amount] of [['before',start-1,999],['first',start,2000],['last',now,300],['future',now+1,777]] as const)payment.run(id,id,amount,at,at);
  db.prepare("INSERT INTO refund_requests(id,workspace_id,order_id,request_key,requester_id,amount_minor,currency,reason,status,processor_source,created_at,updated_at) VALUES ('refund','w','old','refund','u',500,'CNY','reason','succeeded','channel',?,?)").run(start-1000,now);
  const result=store.todayFinance(actor,'channel',now)!;assert.equal(result.grossMinor,2300);assert.equal(result.refundMinor,500);assert.equal(result.netMinor,1800);
  const f={source:'channel',asOf:String(now)};
  assert.equal(store.details(actor,f,'today-payments',1,now).rows.reduce((n,r)=>n+Number(r.amountMinor),0),result.grossMinor);
  assert.equal(store.details(actor,f,'today-refunds',1,now).rows.reduce((n,r)=>n+Number(r.amountMinor),0),result.refundMinor);
  assert.equal(store.todayFinance(actor,'simulation',now)?.grossMinor,0);
  db.exec("UPDATE refund_requests SET status='failed'; UPDATE channel_payments SET currency='USD'");
  assert.equal(store.todayFinance(actor,'channel',now)?.netMinor,0);
  permissions.set('analytics.read',['b']);assert.equal(store.todayFinance(actor,'channel',now)?.grossMinor,0);
  permissions.delete('analytics.read');assert.equal(store.todayFinance(actor,'channel',now),null);
 }finally{db.close();}
});

test('today pending settlement uses the recorded ledger and reports missing fees as unknown',()=>{
 const {db,store,permissions,settlements}=setup();try{
  const start=Date.parse('2026-09-09T00:00:00+08:00');
  order(db,'payable',start);order(db,'yesterday',start-1);
  const insert=db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES (?,'w',?,?,?,'CNY','confirmed',?,?,?)");
  insert.run('payable','payable','payable',2000,'channel',start,start);
  insert.run('old','yesterday','old',9000,'channel',start-1,start-1);
  settlements.sync(actor,'a');
  assert.equal(store.todayWorkload(actor,'channel',now).settlements?.pendingMinor,null);
  settlements.addRule(actor,{locationId:'a',currency:'CNY',effectiveAt:0,feeBps:1000,fixedFeeMinor:0,platformBps:0},now);
  const before=db.prepare('SELECT total_changes() n').get()!.n;
  assert.equal(store.todayWorkload(actor,'channel',now).settlements?.pendingMinor,1800);
  const details=store.details(actor,{from:'2026-09-09',to:'2026-09-09',source:'channel'},'settlements',1,now);
  assert.equal(details.rows.reduce((n,row)=>n+Number(row.amountMinor),0),1800);
  assert.equal(store.todayWorkload(actor,'simulation',now).settlements?.pendingMinor,0);
  permissions.set('settlement.read',['b']);assert.equal(store.todayWorkload(actor,'channel',now).settlements?.pendingMinor,0);
  permissions.delete('settlement.read');assert.equal(store.todayWorkload(actor,'channel',now).settlements,undefined);
  assert.equal(db.prepare('SELECT total_changes() n').get()!.n,before);
 }finally{db.close();}
});
function setup() { const db = openDatabase(':memory:'); db.exec("INSERT INTO workspaces VALUES ('w','W'); INSERT INTO locations(id,workspace_id,name,address) VALUES ('a','w','A',''),('b','w','B',''); INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('d','w','a','D','serial','Mini',1)"); const permissions = new Map<Permission, readonly string[] | null>([['analytics.read', null], ['order.read', null], ['device.read', null], ['settlement.read', null]]); const authorize = () => { }; const operations = new OperationsStore(db, authorize, () => { }); const settlements = new SettlementStore(db, authorize, () => { }); const workflows = new OrderWorkflowStore(db, authorize, () => { }); const store = new DealerHomeStore(db, { scope: (_a, p) => permissions.has(p) ? permissions.get(p)! : [], authorize, operations, settlements, workflows }); return { db, store, permissions, operations, settlements }; }
function order(db: ReturnType<typeof openDatabase>, id: string, at: number, source = 'device') { db.prepare("INSERT INTO reported_payments(workspace_id,transaction_id,device_id,amount_minor,currency,occurred_at,received_at,source,location_id) VALUES ('w',?,'d',999999,'CNY',?,?,?,'a')").run(id, at, at, source); db.prepare("INSERT INTO device_orders(workspace_id,order_id,device_id,transaction_id,photo_count,photos_json,received_at,updated_at,location_id) VALUES ('w',?,'d',?,0,'[]',?,?,'a')").run(id, id, at, at); }
test('financial omission is fresh and each permission keeps its own location scope', () => { const { db, store, permissions } = setup(); try {
    permissions.set('analytics.read', ['b']);
    permissions.set('order.read', ['a']);
    order(db, 'o', now - 1000);
    assert.equal(store.report(actor, input, now).finance?.grossMinor, 0);
    permissions.delete('analytics.read');
    const r = store.report(actor, input, now);
    assert.equal('finance' in r, false);
    assert.equal(r.orders?.count, 1);
    assert.throws(() => store.details(actor, input, 'payments', 1, now), /permission/i);
    const detail=store.details(actor,{...input,locationId:'a'},'exceptions',1,now);
    assert.deepEqual(detail.locations.map(l=>l.id),['a']);
    permissions.set('order.read',['a','b']);
    assert.deepEqual(store.details(actor,{...input,locationId:'a'},'exceptions',1,now).locations.map(l=>l.id),['a','b'],'the selector may change to another permitted location');
}
finally {
    db.close();
} });
test('confirmed channel receipts, distinct cohort denominators, and readonly reconciled details', () => { const { db, store, permissions } = setup(); permissions.set('analytics.read', ['a']); permissions.set('order.read', ['a']); try {
    order(db, 'o', now - 1000);
    order(db, 'empty', now - 1000);
    db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES ('p','w','o','p',1200,'CNY','confirmed','channel',?,?),('p2','w','o','p2',800,'CNY','confirmed','channel',?,?)").run(now - 1000, now - 1000, now - 1000, now - 1000);
    db.prepare("INSERT INTO refund_requests(id,workspace_id,order_id,request_key,requester_id,amount_minor,currency,reason,status,processor_source,created_at,updated_at) VALUES ('r','w','o','r','u',100,'CNY','reason','succeeded','channel',?,?)").run(now - 500, now - 500);
    const before = db.prepare('SELECT total_changes() n').get()!.n;
    const r = store.report(actor, input, now);
    assert.equal(r.finance?.grossMinor, 2000);
    assert.equal(r.finance?.averageOrderMinor, 2000);
    assert.equal(r.finance?.refundRate, 1);
    const d = store.details(actor, input, 'payments', 1, now);
    assert.equal(d.total, 2);
    assert.equal(d.rows.reduce((s, r) => s + Number(r.amountMinor), 0), r.finance?.grossMinor);
    assert.equal(db.prepare('SELECT total_changes() n').get()!.n, before);
}
finally {
    db.close();
} });
test('timezone bounds and strict scalar/calendar filters', () => { const utc = normalizeDealerHomeFilter(input, now), sh = normalizeDealerHomeFilter({ ...input, timezone: 'Asia/Shanghai' }, now); assert.equal(utc.startAt - sh.startAt, 28800000); assert.equal(utc.endAt, Date.parse('2026-09-10T00:00:00Z')); for (const bad of [{ from: '2026-02-30' }, { period: ['day'] }, { to: '2026-09-10' }, { timezone: 'Europe/London' }])
    assert.throws(() => normalizeDealerHomeFilter({ ...input, ...bad }, now), /Invalid/i); });
test('readiness retains source and custody, clips coverage and never bridges stop gaps', () => { const { db, store, operations } = setup(); try {
    const t = Date.parse('2026-09-09T00:00:00Z');
    db.prepare("UPDATE devices SET created_at=?,connection_state='online',availability='busy',last_seen_at=?,components_seen_at=?,components_json=? WHERE id='d'").run(t, t, t, JSON.stringify({ printer: 'healthy', camera: 'healthy', paper: 'ready', upload: 'healthy' }));
    const tick = (at: number) => { db.prepare("UPDATE devices SET last_seen_at=?,components_seen_at=? WHERE id='d'").run(at, at); operations.observeRuntime(true, at); store.observe(at); };
    tick(t);
    tick(t + 1000);
    assert.equal(store.report(actor, { ...input, from: '2026-09-09' }, t + 1000).devices?.busyMs, 1000);
    operations.observeRuntime(false, t + 1500);
    tick(t + 2000);
    tick(t + 3000);
    const r = store.report(actor, { ...input, from: '2026-09-09' }, t + 3000).devices!;
    assert.equal(r.busyMs, 2000);
    assert.equal(r.eligibleMs, 3000);
    assert.equal(r.unknownMs, 1000);
    assert.equal(r.serviceability, 1);
    assert.equal(r.busy, 1);
    db.exec("UPDATE devices SET observation_source='simulation'");
    tick(t + 4000);
    tick(t + 5000);
    assert.equal(store.report(actor, { ...input, from: '2026-09-09' }, t + 5000).devices?.busyMs, 2000);
    assert.equal(store.report(actor, { ...input, from: '2026-09-09', source: 'simulation' }, t + 5000).devices?.busyMs, 1000);
    db.prepare("INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('d','w','a','D','serial',?)").run(t);
    db.prepare('UPDATE device_ownership_history SET end_at=?').run(t + 5500);
    db.prepare("INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES ('d','w','b','Renamed','serial',?)").run(t + 5500);
    db.prepare("UPDATE devices SET location_id='b',name='Renamed',ownership_started_at=?").run(t + 5500);
    tick(t + 6000);
    tick(t + 7000);
    const a = store.report(actor, { ...input, from: '2026-09-09', locationId: 'a', source: 'simulation' }, t + 7000).devices!;
    assert.equal(a.busyMs, 1000);
    assert.equal(a.eligibleMs, 5500);
    assert.equal(a.total, 0);
    const b = store.report(actor, { ...input, from: '2026-09-09', locationId: 'b', source: 'simulation' }, t + 7000).devices!;
    assert.equal(b.busyMs, 1000);
    assert.equal(b.eligibleMs, 1500);
}
finally {
    db.close();
} });
test('details paginate 50 and simulation cannot contribute channel money; buckets use selected local Monday', () => { const { db, store } = setup(); try {
    for (let i = 0; i < 53; i++) {
        order(db, 'o' + i, now - 1000);
        db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES (?,'w',?,?,100,'CNY','confirmed','simulation',?,?)").run('p' + i, 'o' + i, 'p' + i, now - 1000, now - 1000);
    }
    assert.equal(store.report(actor, input, now).finance?.grossMinor, 0);
    const d = store.details(actor, { ...input, source: 'simulation' }, 'payments', 2, now);
    assert.equal(d.total, 53);
    assert.equal(d.rows.length, 3);
    assert.equal(store.report(actor, { ...input, period: 'week' }, now).finance?.trend[0].period, '2026-08-31');
    assert.equal(store.report(actor, { ...input, period: 'month' }, now).finance?.trend[0].period, '2026-09');
}
finally {
    db.close();
} });
test('missing settlement fee rule yields null and never syncs evidence on GET', () => { const { db, store } = setup(); try {
    order(db, 'o', now - 1000);
    const entry = { id: 'ledger', workspaceId: 'w', locationId: 'a', orderId: 'o', source: 'channel', evidenceId: 'p', kind: 'payment', amountMinor: 100, currency: 'CNY', occurredAt: now - 1000, ruleAt: now - 1000 };
    db.prepare("INSERT INTO settlement_ledger(id,workspace_id,location_id,order_id,source,evidence_id,kind,amount_minor,currency,occurred_at,rule_at,payload) VALUES ('ledger','w','a','o','channel','p','payment',100,'CNY',?,?,?)").run(now - 1000, now - 1000, JSON.stringify(entry));
    const r = store.report(actor, input, now);
    assert.equal(r.settlements?.pendingMinor, null);
    assert.match(r.settlements!.note, /Missing settlement rule/);
}
finally {
    db.close();
} });
test('settlement detail pending amounts reconcile after fee calculation', () => { const { db, store } = setup(); try {
    order(db, 'o', now - 1000);
    const rule = { id: 'rule', workspaceId: 'w', locationId: 'a', currency: 'CNY', effectiveAt: 0, feeBps: 1000, fixedFeeMinor: 0, platformBps: 0, createdAt: 0 };
    db.prepare("INSERT INTO settlement_rules VALUES ('rule','w','a','CNY',0,?)").run(JSON.stringify(rule));
    const entry = { id: 'ledger', workspaceId: 'w', locationId: 'a', orderId: 'o', source: 'channel', evidenceId: 'p', kind: 'payment', amountMinor: 100, currency: 'CNY', occurredAt: now - 1000, ruleAt: now - 1000 };
    db.prepare("INSERT INTO settlement_ledger(id,workspace_id,location_id,order_id,source,evidence_id,kind,amount_minor,currency,occurred_at,rule_at,payload) VALUES ('ledger','w','a','o','channel','p','payment',100,'CNY',?,?,?)").run(now - 1000, now - 1000, JSON.stringify(entry));
    const r = store.report(actor, input, now);
    assert.equal(r.settlements?.pendingMinor, 90);
    assert.equal(store.details(actor, input, 'settlements', 1, now).rows.reduce((s, r) => s + Number(r.amountMinor), 0), 90);
}
finally {
    db.close();
} });
test('today drilldown anchors exact receipt cutoff and location readiness compares independently', () => { const { db, store, permissions } = setup(); try {
    order(db, 'o', now);
    db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES ('p','w','o','p',100,'CNY','confirmed','channel',?,?),('future','w','o','future',999,'CNY','confirmed','channel',?,?)").run(now, now, now + 1000, now + 1000);
    const r = store.report(actor, input, now);
    assert.equal(r.finance?.todayGrossMinor, 100);
    assert.equal(store.details(actor, { ...input, asOf: String(now) }, 'today-payments', 1, now + 2000).rows.reduce((s, r) => s + Number(r.amountMinor), 0), 100);
    permissions.set('analytics.read', ['b']);
    permissions.set('device.read', ['a']);
    const scoped = store.report(actor, input, now);
    assert.equal(scoped.devices?.locations[0].locationId, 'a');
    assert.equal(scoped.finance?.locations[0].locationId, 'b');
}
finally {
    db.close();
} });
test('paid simulation bill with fees reconciles zero pending and links exact numeric UTC bill list',()=>{const {db,store}=setup();try{order(db,'o',now-1000,'simulation');db.exec('UPDATE reported_payments SET amount_minor=1000');const settlements=new SettlementStore(db,()=>{},()=>{});settlements.addRule(actor,{locationId:'a',currency:'CNY',effectiveAt:0,feeBps:1000,fixedFeeMinor:0,platformBps:2000},0);db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES ('p','w','o','p',1000,'CNY','confirmed','simulation',?,?)").run(now-1000,now-1000);settlements.sync(actor,'a');const f=normalizeDealerHomeFilter(input,now);const bill=settlements.createBill(actor,{locationId:'a',from:f.startAt,to:f.endAt,currency:'CNY',source:'simulation',requestKey:'bill'},now);assert.equal(bill.totals.feesMinor,100);assert.equal(bill.totals.dueMinor,720);settlements.reviewBill({...actor,id:'independent'},bill.id,now);settlements.makePayable(actor,bill.id);settlements.recordPayment(actor,bill.id,{requestKey:'paid',reference:'proof',reason:'test',amountMinor:720,currency:'CNY',receivedAt:now},now);settlements.verifyPayment({...actor,id:'independent'},bill.id,{receiptRequestKey:'paid',reason:'Checked'},now);const report=store.report(actor,{...input,source:'simulation'},now);assert.equal(report.settlements?.pendingMinor,0);const details=store.details(actor,{...input,source:'simulation'},'settlements',1,now);assert.equal(details.rows[0].amountMinor,0);const url=new URL(details.rows[0].billUrl!,'https://example.test');assert.equal(url.pathname,'/settlements');assert.equal(url.searchParams.get('from'),String(f.startAt));assert.equal(url.searchParams.get('to'),String(f.endAt));assert.equal(settlements.list('w',Object.fromEntries(url.searchParams),['a']).rows[0].id,bill.id);}finally{db.close();}});
