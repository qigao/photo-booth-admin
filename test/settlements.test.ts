import { test } from 'node:test';
import assert from 'node:assert/strict';
import { openDatabase } from '../src/database.js';
import { SettlementStore } from '../src/settlements.js';
import type { User } from '../src/types.js';
const actor: User = { id: 'finance', email: 'f@example.com', workspaceId: 'ws', workspaceName: 'Shop', role: 'admin' };
const day = (s: string) => Date.parse(s + 'T00:00:00+08:00');
function setup() {
    const db = openDatabase(':memory:');
    db.exec(`INSERT INTO workspaces VALUES ('ws','Shop'); INSERT INTO locations(id,workspace_id,name,address) VALUES ('loc','ws','Shop',''); INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at) VALUES ('dev','ws','loc','Booth','S','Mini',1); INSERT INTO reported_payments(workspace_id,transaction_id,device_id,amount_minor,currency,occurred_at,received_at,source,location_id) VALUES ('ws','txn','dev',10005,'CNY',1,1,'simulation','loc'); INSERT INTO device_orders(workspace_id,order_id,device_id,transaction_id,photo_count,photos_json,received_at,updated_at,location_id) VALUES ('ws','order','dev','txn',0,'[]',1,1,'loc');`);
    let allowed = true;
    const store = new SettlementStore(db, (_a, p, l) => {
        assert.equal(db.isTransaction, true);
        assert.equal(p, 'settlement.review');
        assert.equal(l, 'loc');
        if (!allowed)
            throw new Error('revoked');
    }, () => { });
    const pay = (id = 'pay', amount = 10005, at = day('2026-01-10'), source = 'simulation') => db.prepare("INSERT INTO channel_payments(id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at) VALUES (?,'ws','order',?,?,'CNY','confirmed',?,?,?)").run(id, id, amount, source, at, at);
    const refund = (id = 'refund', amount = 2001) => db.prepare("INSERT INTO refund_requests(id,workspace_id,order_id,request_key,requester_id,amount_minor,currency,reason,status,processor_source,created_at,updated_at) VALUES (?,'ws','order',?,'r',?,'CNY','return','succeeded','simulation',?,?)").run(id, id, amount, day('2026-02-10'), day('2026-02-10'));
    const rule = () => store.addRule(actor, { locationId: 'loc', currency: 'CNY', effectiveAt: 0, feeBps: 100, fixedFeeMinor: 1, platformBps: 1000 }, 1);
    return { db, store, pay, refund, rule, revoke: () => { allowed = false; } };
}
const input = { locationId: 'loc', currency: 'CNY', source: 'simulation', from: '2026-01-01', to: '2026-01-31', requestKey: 'jan' };
const reviewer: User = { ...actor, id: 'reviewer' };
const receipt = { requestKey: 'receipt', reference: 'BANK-REF', reason: 'Statement checked', amountMinor: 8914, currency: 'CNY', receivedAt: day('2026-02-01') };
test('refund period validates original payment evidence without requiring its prior period bill assignment',()=>{
 const {db,store,pay,refund,rule}=setup();try{
  rule();pay();refund();store.sync(actor,'loc');const bill=store.createBill(actor,{...input,from:'2026-02-01',to:'2026-02-28'});store.reviewBill(reviewer,bill.id);
  assert.deepEqual(store.billEvidenceGaps(bill),[]);
  db.exec("UPDATE channel_payments SET updated_at="+day('2026-01-11'));
  assert.ok(store.billEvidenceGaps(bill).some(g=>g.type==='changed_evidence'&&g.evidenceId==='pay'));
  assert.throws(()=>store.makePayable(actor,bill.id),/evidence/);
 }finally{db.close();}
});
test('late same-period confirmed refunds require synchronization and a reviewed supplemental bill',()=>{
 const {db,store,pay,refund,rule}=setup();try{
  rule();pay();store.sync(actor,'loc');const bill=store.createBill(actor,input);store.reviewBill(reviewer,bill.id);
  refund();db.exec("UPDATE refund_requests SET updated_at="+day('2026-01-20'));
  assert.throws(()=>store.makePayable(actor,bill.id),/evidence/i);
  store.sync(actor,'loc');assert.throws(()=>store.makePayable(actor,bill.id),/evidence/i);
  const supplement=store.createBill(actor,{...input,requestKey:'supplement'});
  assert.throws(()=>store.makePayable(actor,bill.id),/evidence/i);
  store.reviewBill(reviewer,supplement.id);assert.equal(store.makePayable(actor,bill.id).status,'payable');
  db.exec("UPDATE channel_payments SET amount_minor=10006 WHERE id='pay'");
  assert.ok(store.billEvidenceGaps(bill).some(g=>g.type==='changed_evidence'));
 }finally{db.close();}
});
test('evidence completeness rechecks receipt verification and ignores other periods and sources',()=>{
 const {db,store,pay,refund,rule}=setup();try{
  rule();pay();store.sync(actor,'loc');const bill=store.createBill(actor,input);store.reviewBill(reviewer,bill.id);store.makePayable(actor,bill.id);store.recordPayment(actor,bill.id,receipt);
  refund();assert.deepEqual(store.billEvidenceGaps(bill),[],'February refund does not alter January coverage');
  pay('other-source',10005,day('2026-01-10'),'channel');assert.deepEqual(store.billEvidenceGaps(bill),[]);
  db.exec("UPDATE refund_requests SET updated_at="+day('2026-01-20'));
  assert.throws(()=>store.verifyPayment(reviewer,bill.id,{receiptRequestKey:receipt.requestKey,reason:'Checked'}),/evidence/);
  assert.equal(store.bill('ws',bill.id,null).status,'payable');
  const before=db.prepare('SELECT total_changes() n').get()!.n;store.billEvidenceGaps(bill);assert.equal(db.prepare('SELECT total_changes() n').get()!.n,before);
  db.exec("UPDATE channel_payments SET status='failed' WHERE id='pay'");
  assert.ok(store.billEvidenceGaps(bill).some(g=>g.type==='changed_evidence'&&g.evidenceId==='pay'));
 }finally{db.close();}
});
test('creator cannot approve own bill and receipt recording does not settle money', () => {
    const { db, store, pay, rule } = setup();
    try {
        rule(); pay(); store.sync(actor, 'loc'); const b = store.createBill(actor, input);
        assert.throws(() => store.reviewBill(actor, b.id), /creator/i);
        store.reviewBill(reviewer, b.id); store.makePayable(actor, b.id);
        const pending = store.recordPayment(actor, b.id, receipt);
        assert.equal(pending.status, 'payable');
        assert.equal(pending.totals.pendingMinor, 8914);
        assert.equal(pending.totals.simulatedPaidMinor, 0);
    } finally { db.close(); }
});
test('live reconciliation differences block payable bills', () => {
    const { db, store, pay, rule } = setup();
    try {
        rule(); pay(); store.sync(actor, 'loc'); const b = store.createBill(actor, input);
        store.reviewBill(reviewer, b.id); pay('duplicate');
        assert.throws(() => store.makePayable(actor, b.id), /reconciliation/i);
        assert.equal(store.bill('ws', b.id, null).status, 'reviewed');
    } finally { db.close(); }
});
test('receipt evidence requires exact money and independent verification with stale request protection', () => {
    const { db, store, pay, rule, revoke } = setup();
    try {
        rule(); pay(); store.sync(actor, 'loc'); const b = store.createBill(actor, input);
        store.reviewBill(reviewer, b.id); store.makePayable(actor, b.id);
        for (const bad of [{ amountMinor: 8913 }, { amountMinor: 8915 }, { currency: 'USD' }, { receivedAt: Date.now() + 86400000 }])
            assert.throws(() => store.recordPayment(actor, b.id, { ...receipt, ...bad }), /amount|currency|date/i);
        const pending = store.recordPayment(actor, b.id, receipt);
        assert.deepEqual(store.recordPayment(actor, b.id, receipt), pending);
        const check = { receiptRequestKey: receipt.requestKey, reason: 'Matched bank statement' };
        assert.throws(() => store.verifyPayment(actor, b.id, check), /recorder/i);
        assert.throws(() => store.verifyPayment(reviewer, b.id, { ...check, receiptRequestKey: 'stale' }), /receipt/i);
        const paid = store.verifyPayment(reviewer, b.id, check);
        assert.equal(paid.status, 'simulated_paid');
        assert.equal(paid.payment?.verifiedBy, reviewer.id);
        assert.equal(paid.totals.simulatedPaidMinor, 8914);
        assert.deepEqual(store.verifyPayment(reviewer, b.id, check), paid);
        revoke(); assert.throws(() => store.verifyPayment(reviewer, b.id, check), /revoked/);
    } finally { db.close(); }
});
test('rejected receipts retain evidence and cannot be reused; new discrepancies block verification', () => {
    const { db, store, pay, rule } = setup();
    try {
        rule(); pay(); store.sync(actor, 'loc'); const b = store.createBill(actor, input);
        store.reviewBill(reviewer, b.id); store.makePayable(actor, b.id); store.recordPayment(actor, b.id, receipt);
        const check = { receiptRequestKey: receipt.requestKey, reason: 'Wrong statement reference' };
        assert.throws(() => store.rejectPayment(actor, b.id, check), /recorder/i);
        const rejected = store.rejectPayment(reviewer, b.id, check);
        assert.equal(rejected.payment?.reference, receipt.reference);
        assert.equal(rejected.payment?.rejectedBy, reviewer.id);
        assert.deepEqual(store.rejectPayment(reviewer, b.id, check), rejected);
        assert.throws(() => store.recordPayment(actor, b.id, receipt), /used|rejected/i);
        store.recordPayment(actor, b.id, { ...receipt, requestKey: 'replacement', reference: 'BANK-NEW' });
        assert.equal(store.bill('ws', b.id, null).payment?.history?.[0].reference, receipt.reference);
        assert.throws(() => store.verifyPayment(reviewer, b.id, check), /receipt/i);
        pay('late-duplicate');
        assert.throws(() => store.verifyPayment(reviewer, b.id, { ...check, receiptRequestKey: 'replacement' }), /reconciliation/i);
        assert.equal(store.bill('ws', b.id, null).totals.pendingMinor, 8914);
    } finally { db.close(); }
});
function settle(store: SettlementStore, recorder: User, id: string, input: Record<string, unknown>) {
    const bill = store.bill(recorder.workspaceId, id, null);
    store.recordPayment(recorder, id, { amountMinor: Math.abs(bill.totals.dueMinor), currency: bill.currency, receivedAt: day('2026-03-01'), ...input });
    return store.verifyPayment(reviewer, id, { receiptRequestKey: input.requestKey, reason: 'Independently matched' });
}
test('receipt references cannot fund two bills, and historical finalized receipts remain unchanged', () => {
    const { db, store, pay, refund, rule } = setup();
    try {
        rule(); pay(); refund(); store.sync(actor, 'loc');
        const first = store.createBill(actor, input);
        store.reviewBill(reviewer, first.id); store.makePayable(actor, first.id); store.recordPayment(actor, first.id, receipt);
        const second = store.createBill(actor, { ...input, requestKey: 'feb-duplicate-proof', from: '2026-02-01', to: '2026-02-28' });
        store.reviewBill(reviewer, second.id); store.makePayable(actor, second.id);
        assert.throws(() => store.recordPayment(actor, second.id, { ...receipt, requestKey: 'new-key', amountMinor: Math.abs(second.totals.dueMinor) }), /already used/);
        // Preserve the pre-control payload shape and terminal state on an upgraded database.
        const legacy = { ...store.bill('ws', second.id, null), status: 'simulated_paid', payment: { direction: 'dealer_to_platform', requestKey: 'legacy', reference: 'OLD', reason: 'Imported historical record', actorId: actor.id, at: 1 } };
        db.prepare("UPDATE settlement_bills SET status='simulated_paid',payload=? WHERE id=?").run(JSON.stringify(legacy), second.id);
        const before = store.bill('ws', second.id, null);
        assert.throws(() => store.verifyPayment(reviewer, second.id, { receiptRequestKey: 'legacy', reason: 'Invent review' }), /not awaiting/);
        assert.deepEqual(store.bill('ws', second.id, null), before);
    } finally { db.close(); }
});
test('settlement confirms only real evidence, snapshots rounding, partial refund in actual later period with original rule', () => {
    const { db, store, pay, refund, rule } = setup();
    try {
        rule();
        pay();
        assert.equal(store.sync(actor, 'loc').inserted, 1);
        assert.equal(store.sync(actor, 'loc').inserted, 0);
        const jan = store.createBill(actor, input);
        assert.equal(jan.totals.grossMinor, 10005);
        assert.equal(jan.totals.feesMinor, 101);
        assert.equal(jan.totals.platformMinor, 990);
        assert.equal(jan.totals.dueMinor, 8914);
        store.reviewBill(reviewer, jan.id);
        store.addRule(actor, { locationId: 'loc', currency: 'CNY', effectiveAt: day('2026-02-01'), feeBps: 500, fixedFeeMinor: 50, platformBps: 5000 }, day('2026-01-20'));
        refund();
        store.sync(actor, 'loc');
        const feb = store.createBill(actor, { ...input, requestKey: 'feb', from: '2026-02-01', to: '2026-02-28' });
        assert.equal(feb.totals.refundMinor, 2001);
        assert.equal(feb.totals.feesMinor, 0);
        assert.equal(feb.totals.dueMinor, -1801);
        assert.throws(() => store.refreshBill(actor, jan.id), /draft/);
        assert.throws(() => db.exec("UPDATE settlement_ledger SET amount_minor=1"), /immutable/);
    }
    finally {
        db.close();
    }
});
test('bill transition idempotency, payment evidence and simulation separation', () => {
    const { db, store, pay, rule } = setup();
    try {
        rule();
        pay();
        store.sync(actor, 'loc');
        const bill = store.createBill(actor, input);
        assert.deepEqual(store.createBill(actor, input), bill);
        assert.throws(() => store.createBill(actor, { ...input, to: '2026-01-30' }), /Conflicting/);
        assert.throws(() => store.createBill(actor, { ...input, requestKey: 'overlap' }), /already|empty/i);
        store.reviewBill(reviewer, bill.id);
        store.makePayable(actor, bill.id);
        const paid = settle(store, actor, bill.id, { requestKey: 'paid', reference: 'simulation proof', reason: 'checked' });
        assert.equal(paid.status, 'simulated_paid');
        assert.equal(paid.totals.paidMinor, 0);
        assert.equal(paid.totals.simulatedPaidMinor, 8914);
        assert.deepEqual(settle(store, actor, bill.id, { requestKey: 'paid', reference: 'simulation proof', reason: 'checked' }), paid);
        assert.throws(() => settle(store, actor, bill.id, { requestKey: 'paid', reference: 'different', reason: 'checked' }), /Conflicting/);
    }
    finally {
        db.close();
    }
});
test('scope precedes counts, stale mutation authorization, ambiguous refunds and overflow rejected', () => {
    const { db, store, pay, refund, rule, revoke } = setup();
    try {
        rule();
        pay();
        store.sync(actor, 'loc');
        const bill = store.createBill(actor, input);
        assert.equal(store.list('ws', {}, []).total, 0);
        assert.equal(store.list('other', {}, null).total, 0);
        assert.throws(() => store.bill('ws', bill.id, []), /not found/);
        assert.equal(store.report('ws', {}, []).rows.length, 0);
        pay('pay2');
        refund();
        assert.throws(() => store.sync(actor, 'loc'), /ambiguous/i);
        assert.ok(store.reconciliation('ws', {}, null).rows.some(r => r.type === 'ambiguous_refund'));
        revoke();
        assert.throws(() => store.reviewBill(reviewer, bill.id), /revoked/);
    }
    finally {
        db.close();
    }
});
test('device reports never enter money ledger; excessive fees and unsafe totals are rejected atomically', () => {
    const { db, store, pay } = setup();
    try {
        assert.equal(store.sync(actor, 'loc').inserted, 0);
        pay('report', 10005, day('2026-01-10'), 'device_report');
        assert.equal(store.sync(actor, 'loc').inserted, 0);
        store.addRule(actor, { locationId: 'loc', currency: 'CNY', effectiveAt: 0, feeBps: 10000, fixedFeeMinor: 1, platformBps: 0 }, 1);
        pay();
        store.sync(actor, 'loc');
        assert.throws(() => store.createBill(actor, input), /fee exceeds/);
        assert.equal(store.list('ws', {}, null).total, 0);
        pay('huge', Number.MAX_SAFE_INTEGER);
        assert.throws(() => store.sync(actor, 'loc'), /safe integer/);
        assert.equal(db.prepare('SELECT count(*) count FROM settlement_ledger').get()!.count, 1);
    }
    finally {
        db.close();
    }
});
test('append corrections leave reviewed snapshots intact and real paid requires evidence', () => {
    const { db, store, pay, rule } = setup();
    try {
        rule();
        pay('real', 10005, day('2026-01-10'), 'channel');
        store.sync(actor, 'loc');
        const b = store.createBill(actor, { ...input, source: 'channel' });
        store.reviewBill(reviewer, b.id);
        const frozen = store.bill('ws', b.id, null);
        const adjustment = store.addAdjustment(actor, b.id, { amountMinor: -50, requestKey: 'correct', reason: 'Fee correction' }, day('2026-02-03'));
        assert.deepEqual(store.addAdjustment(actor, b.id, { amountMinor: -50, requestKey: 'correct', reason: 'Fee correction' }, day('2026-02-04')), adjustment);
        assert.deepEqual(store.bill('ws', b.id, null), frozen);
        assert.equal(store.adjustments('ws', b.id, null)[0].reason, 'Fee correction');
        assert.throws(() => store.adjustments('ws', b.id, []), /not found/);
        assert.throws(() => store.addAdjustment(actor, b.id, { amountMinor: -51, requestKey: 'correct', reason: 'Fee correction' }), /Conflicting/);
        const feb = store.createBill(actor, { ...input, source: 'channel', requestKey: 'feb', from: '2026-02-01', to: '2026-02-28' });
        assert.equal(feb.totals.adjustmentMinor, -50);
        assert.equal(feb.totals.dueMinor, -50);
        assert.equal(feb.entries[0].referenceBillId, b.id);
        store.makePayable(actor, b.id);
        assert.throws(() => settle(store, actor, b.id, { requestKey: 'p', reason: 'bank checked' }), /reference/);
        const paid = settle(store, actor, b.id, { requestKey: 'p', reason: 'bank checked', reference: 'BANK-100' });
        assert.equal(paid.status, 'paid');
        assert.equal(paid.totals.paidMinor, 8914);
        assert.equal(store.report('ws', {}, null).rows[0].paidMinor, 8914);
        assert.throws(() => db.prepare("UPDATE settlement_bills SET payload=json_set(payload,'$.entries[0].amountMinor',1) WHERE id=?").run(b.id), /immutable/);
    }
    finally {
        db.close();
    }
});
test('rule boundaries and minor-unit ties are exact and rules cannot be rewritten', () => {
    const { db, store, pay } = setup();
    try {
        store.addRule(actor, { locationId: 'loc', currency: 'CNY', effectiveAt: 0, feeBps: 0, fixedFeeMinor: 0, platformBps: 5000 }, 1);
        assert.throws(() => store.addRule(actor, { locationId: 'loc', currency: 'CNY', effectiveAt: 1, feeBps: 0, fixedFeeMinor: 0, platformBps: 0 }, 2), /future/);
        pay('tiny', 1); db.exec('UPDATE reported_payments SET amount_minor=1');
        store.sync(actor, 'loc');
        const bill = store.createBill(actor, input);
        assert.equal(bill.totals.platformMinor, 1);
        assert.equal(bill.totals.dueMinor, 0);
        store.reviewBill(reviewer, bill.id);
        store.makePayable(actor, bill.id);
        const zero = settle(store, actor, bill.id, { requestKey: 'zero', reference: 'zero review', reason: 'No balance' });
        assert.equal(zero.status, 'settled_zero');
        assert.equal(zero.payment?.direction, 'none');
        assert.equal(zero.totals.paidMinor, 0);
        assert.equal(zero.totals.pendingMinor, 0);
        assert.throws(() => db.exec('DELETE FROM settlement_rules'), /immutable/);
        assert.throws(() => store.createBill(actor, { ...input, from: '2026-02-30', requestKey: 'bad' }), /date/);
        assert.equal(store.report('ws', { currency: 'USD' }, null).rows.length, 0);
    }
    finally {
        db.close();
    }
});
test('reconciliation finds cross-period refund problems and respects currency and source filters', () => {
    const { db, store, pay, refund, rule } = setup();
    try {
        rule();
        pay();
        pay('second');
        refund();
        assert.ok(store.reconciliation('ws', { from: '2026-02-01', to: '2026-02-28' }, null).rows.some(r => r.type === 'ambiguous_refund'));
        assert.equal(store.reconciliation('ws', { currency: 'USD' }, null).total, 0);
        assert.equal(store.reconciliation('ws', { source: 'channel' }, null).total, 0);
    }
    finally {
        db.close();
    }
});
test('negative refund bill records dealer repayment and zero bill settles without a transfer', () => {
    const { db, store, pay, refund } = setup();
    try {
        store.addRule(actor, { locationId: 'loc', currency: 'CNY', effectiveAt: 0, feeBps: 0, fixedFeeMinor: 0, platformBps: 0 }, 1);
        pay();
        refund();
        store.sync(actor, 'loc');
        const b = store.createBill(actor, { ...input, requestKey: 'negative', from: '2026-02-01', to: '2026-02-28' });
        store.reviewBill(reviewer, b.id);
        store.makePayable(actor, b.id);
        assert.throws(() => settle(store, actor, b.id, { requestKey: 'repay', reference: 'proof', reason: 'repayment', direction: 'platform_to_dealer' }), /direction/);
        const paid = settle(store, actor, b.id, { requestKey: 'repay', reference: 'proof', reason: 'repayment', direction: 'dealer_to_platform' });
        assert.equal(paid.status, 'simulated_paid');
        assert.equal(paid.payment?.direction, 'dealer_to_platform');
        assert.equal(paid.totals.paidMinor, 0);
        assert.equal(paid.totals.pendingMinor, 0);
        assert.equal(paid.totals.simulatedPaidMinor, -2001);
    }
    finally {
        db.close();
    }
});
test('reconciliation never adds different currency amounts and ledger retains historical location', () => { const { db, store, pay, rule } = setup(); try {
    rule();
    pay();
    db.exec("INSERT INTO locations(id,workspace_id,name,address) VALUES ('newloc','ws','Moved',''); UPDATE devices SET location_id='newloc' WHERE id='dev';");
    store.sync(actor, 'loc');
    assert.equal(store.report('ws', {}, ['newloc']).rows.length, 0);
    assert.equal(store.report('ws', {}, ['loc']).rows[0].grossMinor, 10005);
    pay('usd', 1);
    db.exec("UPDATE channel_payments SET currency='USD' WHERE id='usd'");
    const mismatch = store.reconciliation('ws', {}, null).rows.find(r => r.type === 'payment_mismatch');
    assert.equal(mismatch?.currency, 'CNY');
    assert.equal(mismatch?.confirmedAmountMinor, 10005);
}
finally {
    db.close();
} });
test('partial refunds allocate cumulative rounding across periods without retaining a phantom balance', () => { const { db, store, pay, refund } = setup(); try {
    store.addRule(actor, { locationId: 'loc', currency: 'CNY', effectiveAt: 0, feeBps: 0, fixedFeeMinor: 0, platformBps: 5000 }, 1);
    pay('tiny', 2); db.exec('UPDATE reported_payments SET amount_minor=2');
    store.sync(actor, 'loc');
    const jan = store.createBill(actor, input);
    assert.equal(jan.totals.dueMinor, 1);
    refund('first', 1);
    store.sync(actor, 'loc');
    const feb = store.createBill(actor, { ...input, requestKey: 'feb', from: '2026-02-01', to: '2026-02-28' });
    assert.equal(feb.totals.platformMinor, -1);
    assert.equal(feb.totals.dueMinor, 0);
    store.reviewBill(reviewer, feb.id);
    refund('second', 1);
    db.exec("UPDATE refund_requests SET updated_at=" + day('2026-03-01') + " WHERE id='second'");
    store.sync(actor, 'loc');
    assert.equal(store.sync(actor, 'loc').inserted, 0);
    const march = store.createBill(actor, { ...input, requestKey: 'march', from: '2026-03-01', to: '2026-03-31' });
    assert.equal(march.totals.platformMinor, 0);
    assert.equal(march.totals.dueMinor, -1);
    assert.equal(store.report('ws', {}, null).rows[0].dueMinor, 0);
    assert.equal(store.report('ws', {}, null).rows[0].platformMinor, 0);
    assert.equal(store.bill('ws', feb.id, null).totals.platformMinor, -1);
}
finally {
    db.close();
} });
test('database prevents rollback of reviewed status, source forgery and replacement of final receipt', () => { const { db, store, pay, rule } = setup(); try {
    rule();
    pay();
    store.sync(actor, 'loc');
    const b = store.createBill(actor, input);
    assert.throws(() => db.prepare("UPDATE settlement_bills SET status='paid',payload=json_set(payload,'$.status','paid') WHERE id=?").run(b.id), /transition/);
    store.reviewBill(reviewer, b.id);
    assert.throws(() => db.prepare("UPDATE settlement_bills SET status='draft',payload=json_set(payload,'$.status','draft') WHERE id=?").run(b.id), /transition/);
    store.makePayable(actor, b.id);
    assert.throws(() => db.prepare("UPDATE settlement_bills SET status='paid',payload=json_set(payload,'$.status','paid') WHERE id=?").run(b.id), /source|transition/);
    settle(store, actor, b.id, { requestKey: 'p', reason: 'Checked', reference: 'Original receipt' });
    assert.throws(() => db.prepare("UPDATE settlement_bills SET payload=json_set(payload,'$.payment.reference','Replacement') WHERE id=?").run(b.id), /immutable/);
    assert.throws(() => db.prepare("UPDATE settlement_bills SET payload=json_set(payload,'$.id','forged') WHERE id=?").run(b.id), /immutable|consistent/);
}
finally {
    db.close();
} });
test('reconciliation targets confirmation currency and source event time rather than unrelated reports', () => { const { db, store, pay, rule } = setup(); try {
    rule();
    pay();
    pay('usd', 1, day('2026-02-02'), 'channel');
    db.exec("UPDATE channel_payments SET currency='USD' WHERE id='usd'");
    const usd = store.reconciliation('ws', { currency: 'USD', source: 'channel', from: '2026-02-01', to: '2026-02-28' }, null);
    assert.ok(usd.rows.some(r => r.type === 'payment_mismatch' && r.currency === 'USD' && r.confirmedAmountMinor === 1));
    assert.equal(store.reconciliation('ws', { source: 'simulation', from: '2026-02-01', to: '2026-02-28' }, null).total, 0);
    assert.equal(store.reconciliation('ws', { source: 'channel', from: '2026-01-01', to: '2026-01-31' }, null).total, 0);
}
finally {
    db.close();
} });
test('late refund evidence keeps frozen rounding allocation and zero settled bills have no pending entries', () => { const { db, store, pay, refund } = setup(); try {
    store.addRule(actor, { locationId: 'loc', currency: 'CNY', effectiveAt: 0, feeBps: 0, fixedFeeMinor: 0, platformBps: 5000 }, 1);
    pay('tiny', 2); db.exec('UPDATE reported_payments SET amount_minor=2');
    refund('first', 1);
    store.sync(actor, 'loc');
    const feb = store.createBill(actor, { ...input, requestKey: 'feb', from: '2026-02-01', to: '2026-02-28' });
    store.reviewBill(reviewer, feb.id);
    refund('late', 1);
    db.exec("UPDATE refund_requests SET updated_at=" + day('2026-01-20') + " WHERE id='late'");
    store.sync(actor, 'loc');
    assert.equal(store.bill('ws', feb.id, null).totals.platformMinor, -1);
    const jan = store.createBill(actor, input);
    assert.equal(jan.entries.find(e => e.kind === 'refund')?.platformMinor, 0);
    assert.equal(jan.totals.dueMinor, 0);
    store.reviewBill(reviewer, jan.id);
    store.makePayable(actor, jan.id);
    settle(store, actor, jan.id, { requestKey: 'zero', reference: 'Offset reviewed', reason: 'No net balance' });
    assert.equal(store.report('ws', { from: '2026-01-10', to: '2026-01-10' }, null).rows[0].pendingMinor, 0);
}
finally {
    db.close();
} });
