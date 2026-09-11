import { createHash, randomUUID } from 'node:crypto';
import { ReconciliationCaseStore, type CaseIdentity, type CaseEvidence } from './reconciliation-cases.js';
import type { DatabaseSync, SQLInputValue } from 'node:sqlite';
import type { Permission } from './permissions.js';
import type { User } from './types.js';
import { RegistryError } from './devices/types.js';
export type SettlementSource = 'channel' | 'simulation';
export interface SettlementRule {
    id: string;
    workspaceId: string;
    locationId: string;
    currency: string;
    effectiveAt: number;
    feeBps: number;
    fixedFeeMinor: number;
    platformBps: number;
    createdAt: number;
}
export interface SettlementEntry {
    id: string;
    workspaceId: string;
    locationId: string;
    orderId: string;
    source: SettlementSource;
    evidenceId: string;
    kind: 'payment' | 'refund' | 'adjustment';
    amountMinor: number;
    currency: string;
    occurredAt: number;
    ruleAt: number;
    originalPaymentId?: string;
    cumulativeRefundBeforeMinor?: number;
    referenceBillId?: string;
    reason?: string;
    actorId?: string;
    rule?: SettlementRule;
    feeMinor?: number;
    platformMinor?: number;
    dueMinor?: number;
}
export interface SettlementTotals {
    grossMinor: number;
    refundMinor: number;
    netMinor: number;
    feesMinor: number;
    platformMinor: number;
    adjustmentMinor: number;
    dueMinor: number;
    pendingMinor: number;
    paidMinor: number;
    simulatedPaidMinor: number;
}
export interface SettlementBill {
    id: string;
    workspaceId: string;
    locationId: string;
    currency: string;
    source: SettlementSource;
    from: number;
    to: number;
    requestKey: string;
    creatorId: string;
    status: 'draft' | 'reviewed' | 'payable' | 'paid' | 'simulated_paid' | 'settled_zero';
    createdAt: number;
    reviewerId?: string;
    reviewedAt?: number;
    payment?: {
        direction: 'platform_to_dealer' | 'dealer_to_platform' | 'none';
        requestKey: string;
        reference: string;
        reason: string;
        actorId: string;
        at: number;
        amountMinor?: number;
        currency?: string;
        receivedAt?: number;
        verifiedBy?: string;
        verifiedAt?: number;
        verificationReason?: string;
        rejectedBy?: string;
        rejectedAt?: number;
        rejectionReason?: string;
        history?: NonNullable<SettlementBill['payment']>[];
    };
    entries: SettlementEntry[];
    totals: SettlementTotals;
}
const fail = (message: string, status = 422): never => { throw new RegistryError(status, message); };
const text = (v: unknown, name: string, max = 128) => typeof v === 'string' && v.trim() && v.length <= max ? v.trim() : fail(`Invalid ${name}`);
const integer = (v: unknown, name: string, min = 0, max = Number.MAX_SAFE_INTEGER) => typeof v === 'number' && Number.isSafeInteger(v) && v >= min && v <= max ? v : fail(`Invalid ${name}`);
const safe = (v: bigint) => v > BigInt(Number.MAX_SAFE_INTEGER) || v < BigInt(Number.MIN_SAFE_INTEGER) ? fail('Currency total exceeds supported safe integer range') : Number(v);
const sum = (values: number[]) => safe(values.reduce((a, b) => a + BigInt(integer(b, 'amount', Number.MIN_SAFE_INTEGER)), 0n));
// Round half away from zero, including negative refund shares; all intermediates use BigInt.
const share = (amount: number, bps: number) => { const n = BigInt(amount) * BigInt(bps); return safe((n < 0n ? -1n : 1n) * ((n < 0n ? -n : n) + 5000n) / 10000n); };
const currency = (v: unknown) => typeof v === 'string' && /^[A-Z]{3}$/.test(v) ? v : fail('Invalid currency');
const source = (v: unknown): SettlementSource => v === 'channel' || v === 'simulation' ? v : fail('Invalid settlement source');
const scope = (ids: readonly string[] | null) => ids === null ? null : JSON.stringify(ids);
const date = (v: unknown, end = false) => {
    if (typeof v === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(v)) {
        const n = Date.parse(v + 'T00:00:00+08:00');
        if (!Number.isFinite(n) || new Date(n + 28800000).toISOString().slice(0, 10) !== v)
            fail('Invalid date');
        return n + (end ? 86400000 : 0);
    }
    return integer(typeof v === 'string' && /^\d+$/.test(v) ? Number(v) : v, 'date');
};
const period = (input: Record<string, unknown>) => {
    const from = date(input.from ?? 0), to = date(input.to ?? Date.now(), true);
    if (to <= from)
        fail('Invalid date window');
    return { from, to };
};
const parse = <T>(row: Record<string, unknown>): T => JSON.parse(String(row.payload)) as T;
const empty = (): SettlementTotals => ({ grossMinor: 0, refundMinor: 0, netMinor: 0, feesMinor: 0, platformMinor: 0, adjustmentMinor: 0, dueMinor: 0, pendingMinor: 0, paidMinor: 0, simulatedPaidMinor: 0 });
export class SettlementStore {
    readonly cases: ReconciliationCaseStore;
    constructor(private readonly db: DatabaseSync, private readonly authorize: (actor: User, permission: Permission, locationId?: string) => void, private readonly audit: (actor: User, action: string, target: string, outcome: string) => void) {
        this.cases = new ReconciliationCaseStore(db, authorize, audit, identity => this.caseEvidence(identity));
    }
    private caseEvidence(identity: CaseIdentity): CaseEvidence {
        const { workspaceId: ws, locationId, orderId } = identity;
        source(identity.source); currency(identity.currency);
        const order = this.db.prepare('SELECT p.* FROM device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id WHERE o.workspace_id=? AND o.order_id=? AND o.location_id=?').get(ws, orderId, locationId);
        if (!order) fail('Order not found', 404);
        const payments = this.db.prepare('SELECT id,amount_minor,currency,status,source,updated_at FROM channel_payments WHERE workspace_id=? AND order_id=? AND source=? ORDER BY id').all(ws, orderId, identity.source);
        const refunds = this.db.prepare('SELECT id,amount_minor,currency,status,processor_source,updated_at FROM refund_requests WHERE workspace_id=? AND order_id=? AND processor_source=? ORDER BY id').all(ws, orderId, identity.source);
        const rules = this.rules(ws, [locationId]).filter(r => r.currency === identity.currency && payments.some(p => p.status === 'confirmed' && r.effectiveAt <= Number(p.updated_at)));
        const differences = this.reconciliation(ws, { locationId, orderId, source: identity.source, currency: identity.currency, from: 0, to: Number.MAX_SAFE_INTEGER }, [locationId]);
        return { fingerprint: createHash('sha256').update(JSON.stringify({ order, payments, refunds, rules })).digest('hex'), types: differences.rows.map(r => r.type), eventTimes: [Number(order!.occurred_at), ...payments.map(p => Number(p.updated_at)), ...refunds.map(r => Number(r.updated_at))] };
    }
    private transaction<T>(fn: () => T): T {
        this.db.exec('BEGIN IMMEDIATE');
        try {
            const result = fn();
            this.db.exec('COMMIT');
            return result;
        }
        catch (e) {
            this.db.exec('ROLLBACK');
            throw e;
        }
    }
    private location(actor: User, id: string) {
        this.authorize(actor, 'settlement.review', id);
        if (!this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=?').get(actor.workspaceId, id))
            fail('Location not found', 404);
    }
    rules(ws: string, ids: readonly string[] | null): SettlementRule[] { const s = scope(ids); return this.db.prepare('SELECT payload FROM settlement_rules WHERE workspace_id=? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?))) ORDER BY location_id,currency,effective_at DESC').all(ws, s, s).map(r => parse<SettlementRule>(r)); }
    addRule(actor: User, input: Record<string, unknown>, now = Date.now()): SettlementRule {
        return this.transaction(() => {
            const locationId = text(input.locationId, 'location');
            this.location(actor, locationId);
            const rule: SettlementRule = { id: randomUUID(), workspaceId: actor.workspaceId, locationId, currency: currency(input.currency), effectiveAt: date(input.effectiveAt), feeBps: integer(input.feeBps, 'fee basis points', 0, 10000), fixedFeeMinor: integer(input.fixedFeeMinor, 'fixed fee'), platformBps: integer(input.platformBps, 'platform basis points', 0, 10000), createdAt: now };
            const last = this.rules(actor.workspaceId, [locationId]).find(r => r.currency === rule.currency);
            if (last && (rule.effectiveAt <= last.effectiveAt || rule.effectiveAt < now))
                fail('New rule versions must become effective in the future', 409);
            this.db.prepare('INSERT INTO settlement_rules(id,workspace_id,location_id,currency,effective_at,payload) VALUES (?,?,?,?,?,?)').run(rule.id, actor.workspaceId, locationId, rule.currency, rule.effectiveAt, JSON.stringify(rule));
            this.audit(actor, 'settlement.rule.created', rule.id, 'succeeded');
            return rule;
        });
    }
    private findRule(entry: SettlementEntry): SettlementRule {
        const row = this.db.prepare('SELECT payload FROM settlement_rules WHERE workspace_id=? AND location_id=? AND currency=? AND effective_at<=? ORDER BY effective_at DESC LIMIT 1').get(entry.workspaceId, entry.locationId, entry.currency, entry.ruleAt);
        if (!row)
            fail(`Missing settlement rule for ${entry.currency} at original payment time`, 409);
        return parse<SettlementRule>(row!);
    }
    private calculate(e: SettlementEntry): SettlementEntry {
        const rule = e.rule ?? this.findRule(e), feeMinor = e.kind === 'payment' ? sum([share(e.amountMinor, rule.feeBps), rule.fixedFeeMinor]) : 0;
        if (e.kind === 'payment' && feeMinor > e.amountMinor)
            fail('Payment fee exceeds confirmed payment amount', 409);
        const base = sum([e.amountMinor, -feeMinor]), platformMinor = e.kind === 'adjustment' ? 0 : e.kind === 'refund' ? sum([share(e.cumulativeRefundBeforeMinor ?? 0, rule.platformBps), -share(sum([e.cumulativeRefundBeforeMinor ?? 0, -e.amountMinor]), rule.platformBps)]) : share(base, rule.platformBps);
        return { ...e, rule, feeMinor, platformMinor, dueMinor: sum([base, -platformMinor]) };
    }
    private totals(entries: SettlementEntry[], status: SettlementBill['status'] = 'draft'): SettlementTotals { const t = empty(); t.grossMinor = sum(entries.filter(e => e.kind === 'payment').map(e => e.amountMinor)); t.refundMinor = sum(entries.filter(e => e.kind === 'refund').map(e => -e.amountMinor)); t.netMinor = sum([t.grossMinor, -t.refundMinor]); t.adjustmentMinor = sum(entries.filter(e => e.kind === 'adjustment').map(e => e.amountMinor)); t.feesMinor = sum(entries.map(e => e.feeMinor ?? 0)); t.platformMinor = sum(entries.map(e => e.platformMinor ?? 0)); t.dueMinor = sum(entries.map(e => e.dueMinor ?? 0)); t.pendingMinor = status === 'paid' || status === 'simulated_paid' || status === 'settled_zero' ? 0 : t.dueMinor; t.paidMinor = status === 'paid' ? t.dueMinor : 0; t.simulatedPaidMinor = status === 'simulated_paid' ? t.dueMinor : 0; return t; }
    private insertEntry(e: SettlementEntry): boolean {
        integer(e.amountMinor, 'ledger amount', Number.MIN_SAFE_INTEGER);
        integer(e.occurredAt, 'event time');
        const existing = this.db.prepare('SELECT payload FROM settlement_ledger WHERE workspace_id=? AND source=? AND evidence_id=? AND kind=?').get(e.workspaceId, e.source, e.evidenceId, e.kind);
        if (existing) {
            const original = parse<SettlementEntry>(existing);
            const { id: _a, ...a } = original, { id: _b, ...b } = e;
            if (JSON.stringify(a) !== JSON.stringify(b))
                fail('Confirmed evidence changed after ledger synchronization', 409);
            return false;
        }
        this.db.prepare('INSERT INTO settlement_ledger(id,workspace_id,location_id,order_id,source,evidence_id,kind,amount_minor,currency,occurred_at,rule_at,payload) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)').run(e.id, e.workspaceId, e.locationId, e.orderId, e.source, e.evidenceId, e.kind, e.amountMinor, e.currency, e.occurredAt, e.ruleAt, JSON.stringify(e));
        return true;
    }
    sync(actor: User, locationId: string) {
        return this.transaction(() => {
            this.location(actor, locationId);
            let inserted = 0;
            const ws = actor.workspaceId;
            const payments = this.db.prepare("SELECT p.*,o.location_id FROM channel_payments p JOIN device_orders o ON o.workspace_id=p.workspace_id AND o.order_id=p.order_id WHERE p.workspace_id=? AND o.location_id=? AND p.status='confirmed' AND p.source IN ('channel','simulation') ORDER BY p.updated_at,p.id").all(ws, locationId);
            for (const p of payments) {
                const at = Number(p.updated_at);
                if (this.insertEntry({ id: randomUUID(), workspaceId: ws, locationId, orderId: String(p.order_id), source: source(p.source), evidenceId: String(p.id), kind: 'payment', amountMinor: integer(Number(p.amount_minor), 'confirmed amount', 1), currency: currency(p.currency), occurredAt: at, ruleAt: at }))
                    inserted++;
            }
            const refunds = this.db.prepare("SELECT r.* FROM refund_requests r JOIN device_orders o ON o.workspace_id=r.workspace_id AND o.order_id=r.order_id WHERE r.workspace_id=? AND o.location_id=? AND r.status='succeeded' AND r.processor_source IN ('channel','simulation') ORDER BY r.updated_at,r.id").all(ws, locationId);
            for (const r of refunds) {
                const originals = payments.filter(p => p.order_id === r.order_id && p.source === r.processor_source && p.currency === r.currency);
                if (originals.length !== 1)
                    fail(`Ambiguous original payment for refund ${String(r.id)}; reconcile payment evidence first`, 409);
                const p = originals[0], total = sum(refunds.filter(x => x.order_id === r.order_id && x.processor_source === r.processor_source && x.currency === r.currency).map(x => Number(x.amount_minor)));
                if (total > Number(p.amount_minor))
                    fail('Successful refunds exceed original confirmed payment', 409);
                if (Number(r.updated_at) < Number(p.updated_at))
                    fail('Refund precedes original payment', 409);
                // Reserve each refund's cumulative rounding interval in immutable ledger ingestion order.
                // Late evidence keeps its actual event period but never reallocates already frozen refunds.
                const prior = this.db.prepare("SELECT payload FROM settlement_ledger WHERE workspace_id=? AND source=? AND evidence_id=? AND kind='refund'").get(ws, String(r.processor_source), String(r.id));
                const cumulativeRefundBeforeMinor = prior ? parse<SettlementEntry>(prior).cumulativeRefundBeforeMinor! : sum(this.db.prepare("SELECT amount_minor FROM settlement_ledger WHERE workspace_id=? AND source=? AND kind='refund' AND json_extract(payload,'$.originalPaymentId')=?").all(ws, String(r.processor_source), String(p.id)).map(x => -Number(x.amount_minor)));
                if (this.insertEntry({ id: randomUUID(), workspaceId: ws, locationId, orderId: String(r.order_id), source: source(r.processor_source), evidenceId: String(r.id), kind: 'refund', amountMinor: -integer(Number(r.amount_minor), 'refund amount', 1), currency: currency(r.currency), occurredAt: Number(r.updated_at), ruleAt: Number(p.updated_at), originalPaymentId: String(p.id), cumulativeRefundBeforeMinor }))
                    inserted++;
            }
            // Reject overflow before committing even if no bill is created yet.
            const groups = new Map<string, number[]>();
            for (const row of this.db.prepare('SELECT amount_minor,currency,source FROM settlement_ledger WHERE workspace_id=? AND location_id=?').all(ws, locationId)) {
                const key = `${row.currency}:${row.source}:${Number(row.amount_minor) < 0 ? 'negative' : 'positive'}`;
                groups.set(key, [...(groups.get(key) ?? []), Number(row.amount_minor)]);
            }
            for (const values of groups.values())
                sum(values);
            this.audit(actor, 'settlement.ledger.synced', locationId, `inserted:${inserted}`);
            return { inserted };
        });
    }
    bill(ws: string, id: string, ids: readonly string[] | null): SettlementBill {
        const s = scope(ids), row = this.db.prepare('SELECT payload FROM settlement_bills WHERE workspace_id=? AND id=? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))').get(ws, id, s, s);
        if (!row)
            fail('Settlement bill not found', 404);
        return parse<SettlementBill>(row!);
    }
    private save(b: SettlementBill) { b.totals = this.totals(b.entries, b.status); this.db.prepare('UPDATE settlement_bills SET status=?,payload=? WHERE workspace_id=? AND id=?').run(b.status, JSON.stringify(b), b.workspaceId, b.id); return b; }
    private entries(b: SettlementBill) { return this.db.prepare('SELECT l.payload FROM settlement_ledger l LEFT JOIN settlement_bill_entries e ON e.ledger_id=l.id WHERE l.workspace_id=? AND l.location_id=? AND l.currency=? AND l.source=? AND l.occurred_at>=? AND l.occurred_at<? AND (e.bill_id IS NULL OR e.bill_id=?) ORDER BY l.occurred_at,l.id').all(b.workspaceId, b.locationId, b.currency, b.source, b.from, b.to, b.id).map(r => this.calculate(parse<SettlementEntry>(r))); }
    private reserve(b: SettlementBill) {
        this.db.prepare('DELETE FROM settlement_bill_entries WHERE bill_id=?').run(b.id);
        for (const e of b.entries)
            this.db.prepare('INSERT INTO settlement_bill_entries(ledger_id,bill_id) VALUES (?,?)').run(e.id, b.id);
    }
    createBill(actor: User, input: Record<string, unknown>, now = Date.now()): SettlementBill {
        return this.transaction(() => {
            const locationId = text(input.locationId, 'location');
            this.location(actor, locationId);
            const key = text(input.requestKey, 'request key'), c = currency(input.currency), s = source(input.source), { from, to } = period(input);
            const existing = this.db.prepare('SELECT payload FROM settlement_bills WHERE workspace_id=? AND request_key=?').get(actor.workspaceId, key);
            if (existing) {
                const b = parse<SettlementBill>(existing);
                if (b.locationId !== locationId || b.currency !== c || b.source !== s || b.from !== from || b.to !== to || b.creatorId !== actor.id)
                    fail('Conflicting bill request', 409);
                return b;
            }
            const b: SettlementBill = { id: randomUUID(), workspaceId: actor.workspaceId, locationId, currency: c, source: s, from, to, requestKey: key, creatorId: actor.id, status: 'draft', createdAt: now, entries: [], totals: empty() };
            b.entries = this.entries(b);
            if (!b.entries.length)
                fail('Draft is empty or entries are already billed', 409);
            b.totals = this.totals(b.entries);
            this.db.prepare('INSERT INTO settlement_bills(id,workspace_id,location_id,currency,source,from_at,to_at,request_key,status,payload) VALUES (?,?,?,?,?,?,?,?,?,?)').run(b.id, b.workspaceId, locationId, c, s, from, to, key, b.status, JSON.stringify(b));
            this.reserve(b);
            this.audit(actor, 'settlement.bill.created', b.id, 'draft');
            return b;
        });
    }
    refreshBill(actor: User, id: string): SettlementBill {
        return this.transaction(() => {
            const b = this.bill(actor.workspaceId, id, null);
            this.location(actor, b.locationId);
            if (b.status !== 'draft')
                fail('Only draft bills can be refreshed', 409);
            b.entries = this.entries(b);
            if (!b.entries.length)
                fail('Draft is empty', 409);
            this.reserve(b);
            this.save(b);
            this.audit(actor, 'settlement.bill.refreshed', id, 'draft');
            return b;
        });
    }
    reviewBill(actor: User, id: string, now = Date.now()): SettlementBill {
        return this.transaction(() => {
            const b = this.bill(actor.workspaceId, id, null);
            this.location(actor, b.locationId);
            if (b.creatorId === actor.id)
                fail('Bill creator cannot review their own bill', 409);
            if (b.reviewerId === actor.id)
                return b;
            if (b.status !== 'draft')
                fail('Bill is not awaiting review', 409);
            b.status = 'reviewed';
            b.reviewerId = actor.id;
            b.reviewedAt = now;
            this.save(b);
            this.audit(actor, 'settlement.bill.reviewed', id, 'reviewed');
            return b;
        });
    }
    makePayable(actor: User, id: string): SettlementBill {
        return this.transaction(() => {
            const b = this.bill(actor.workspaceId, id, null);
            this.location(actor, b.locationId);
            if (['payable', 'paid', 'simulated_paid', 'settled_zero'].includes(b.status))
                return b;
            if (b.status !== 'reviewed')
                fail('Bill must be reviewed first', 409);
            this.assertReconciled(b);
            b.status = 'payable';
            this.save(b);
            this.audit(actor, 'settlement.bill.payable', id, 'payable');
            return b;
        });
    }
    recordPayment(actor: User, id: string, input: Record<string, unknown>, now = Date.now()): SettlementBill {
        return this.transaction(() => {
            const b = this.bill(actor.workspaceId, id, null);
            this.location(actor, b.locationId);
            const requestKey = text(input.requestKey, 'payment request key'), reference = text(input.reference, 'payment reference', 500), reason = text(input.reason, 'payment reason', 500);
            const direction = b.totals.dueMinor > 0 ? 'platform_to_dealer' : b.totals.dueMinor < 0 ? 'dealer_to_platform' : 'none';
            if (input.direction !== undefined && input.direction !== direction)
                fail('Invalid payment direction');
            const amountMinor = integer(input.amountMinor, 'receipt amount');
            const receiptCurrency = currency(input.currency), receivedAt = date(input.receivedAt);
            if (amountMinor !== Math.abs(b.totals.dueMinor)) fail('Receipt amount must equal the full bill balance');
            if (receiptCurrency !== b.currency) fail('Receipt currency must match bill currency');
            if (receivedAt > now) fail('Receipt date cannot be in the future');
            if (b.payment && !b.payment.rejectedBy) {
                if (b.payment.requestKey !== requestKey || b.payment.reference !== reference || b.payment.reason !== reason || b.payment.actorId !== actor.id || b.payment.amountMinor !== amountMinor || b.payment.currency !== receiptCurrency || b.payment.receivedAt !== receivedAt)
                    fail('Conflicting payment record', 409);
                return b;
            }
            if (b.status !== 'payable')
                fail('Bill must be payable first', 409);
            this.assertReconciled(b);
            const otherBills = this.db.prepare('SELECT payload FROM settlement_bills WHERE workspace_id=? AND source=?').all(b.workspaceId, b.source).map(r => parse<SettlementBill>(r));
            if (otherBills.some(other => [other.payment, ...(other.payment?.history ?? [])].some(p => p && (p.reference === reference || p.requestKey === requestKey))))
                fail('Receipt reference or request key already used, including rejected evidence', 409);
            const history = b.payment ? [...(b.payment.history ?? []), { ...b.payment, history: undefined }] : [];
            b.payment = { direction, requestKey, reference, reason, actorId: actor.id, at: now, amountMinor, currency: receiptCurrency, receivedAt, history };
            this.save(b);
            this.audit(actor, 'settlement.bill.payment_recorded', id, b.status);
            return b;
        });
    }
    private assertReconciled(b: SettlementBill): void {
        const differences = this.reconciliation(b.workspaceId, { locationId: b.locationId, source: b.source, currency: b.currency, from: b.from, to: b.to }, [b.locationId]);
        if (differences.total) fail(`Resolve ${differences.total} reconciliation differences before progressing this bill`, 409);
        if (this.billCases(b).length) fail('Resolve and independently review related reconciliation cases before progressing this bill', 409);
        if (this.billEvidenceGaps(b).length) fail('Settlement evidence is incomplete or changed; sync evidence and review supplemental bills before progressing', 409);
    }
    billEvidenceGaps(b: SettlementBill) {
        const gaps: { type: string; orderId: string; evidenceId: string; message: string }[] = [];
        const ledger = this.db.prepare(`SELECT l.payload,be.bill_id,b.status bill_status FROM settlement_ledger l LEFT JOIN settlement_bill_entries be ON be.ledger_id=l.id LEFT JOIN settlement_bills b ON b.id=be.bill_id WHERE l.workspace_id=? AND l.location_id=? AND l.source=? AND l.currency=? AND l.occurred_at>=? AND l.occurred_at<?`).all(b.workspaceId,b.locationId,b.source,b.currency,b.from,b.to);
        const originals=ledger.map(r=>parse<SettlementEntry>(r)).filter(e=>e.kind==='refund').map(e=>e.originalPaymentId);
        const dependencies=this.db.prepare("SELECT payload FROM settlement_ledger WHERE workspace_id=? AND source=? AND kind='payment' AND evidence_id IN (SELECT value FROM json_each(?)) AND id NOT IN (SELECT value FROM json_each(?))").all(b.workspaceId,b.source,JSON.stringify(originals),JSON.stringify(ledger.map(r=>parse<SettlementEntry>(r).id)));
        const inspectedLedger=[...ledger,...dependencies];
        const evidenceSql = `SELECT p.id,p.order_id,p.amount_minor,p.currency,p.source,p.updated_at occurred_at,o.location_id,'payment' kind,p.status FROM channel_payments p JOIN device_orders o ON o.workspace_id=p.workspace_id AND o.order_id=p.order_id WHERE p.workspace_id=?
            UNION ALL SELECT r.id,r.order_id,-r.amount_minor,r.currency,r.processor_source,r.updated_at,o.location_id,'refund',r.status FROM refund_requests r JOIN device_orders o ON o.workspace_id=r.workspace_id AND o.order_id=r.order_id WHERE r.workspace_id=?`;
        const evidence = this.db.prepare(`SELECT * FROM (${evidenceSql}) WHERE (location_id=? AND source=? AND currency=? AND occurred_at>=? AND occurred_at<? AND ((kind='payment' AND status='confirmed') OR (kind='refund' AND status='succeeded'))) OR (kind||':'||id) IN (SELECT value FROM json_each(?))`).all(b.workspaceId,b.workspaceId,b.locationId,b.source,b.currency,b.from,b.to,JSON.stringify(inspectedLedger.map(r=>{const e=parse<SettlementEntry>(r);return e.kind+':'+e.evidenceId;})));
        const byId = new Map(evidence.map(e=>[String(e.kind)+':'+String(e.id),e]));
        const ledgerIds = new Set<string>();
        for(const row of inspectedLedger) {
            const e=parse<SettlementEntry>(row);ledgerIds.add(e.kind+':'+e.evidenceId);
            if(e.kind!=='adjustment') {
                const live=byId.get(e.kind+':'+e.evidenceId);
                if(!live || live.status!==(e.kind==='payment'?'confirmed':'succeeded') || Number(live.amount_minor)!==e.amountMinor || live.currency!==e.currency || live.source!==e.source || live.location_id!==e.locationId || live.order_id!==e.orderId || Number(live.occurred_at)!==e.occurredAt)
                    gaps.push({type:'changed_evidence',orderId:e.orderId,evidenceId:e.evidenceId,message:'Confirmed evidence differs from the immutable ledger. Investigate the source; do not overwrite reviewed history.'});
            }
            if(ledger.includes(row) && (!row.bill_id || (row.bill_id!==b.id && row.bill_status==='draft')))
                gaps.push({type:'unreviewed_evidence',orderId:e.orderId,evidenceId:e.evidenceId,message:'Period evidence is not covered by a reviewed bill. Refresh a draft or review a supplemental bill.'});
        }
        for(const e of evidence) if(!ledgerIds.has(String(e.kind)+':'+String(e.id)))
            gaps.push({type:'unsynchronized_evidence',orderId:String(e.order_id),evidenceId:String(e.id),message:'Confirmed period evidence has not been synchronized into the ledger.'});
        return gaps;
    }
    billCases(b: SettlementBill) {
        return this.cases.list(b.workspaceId, [b.locationId], b).filter(c => c.status !== 'resolved' && (b.entries.some(e => e.orderId === c.orderId) || c.eventTimes.some(at => at >= b.from && at < b.to)));
    }
    verifyPayment(actor: User, id: string, input: Record<string, unknown>, now = Date.now()): SettlementBill {
        return this.decidePayment(actor, id, input, true, now);
    }
    rejectPayment(actor: User, id: string, input: Record<string, unknown>, now = Date.now()): SettlementBill {
        return this.decidePayment(actor, id, input, false, now);
    }
    private decidePayment(actor: User, id: string, input: Record<string, unknown>, verify: boolean, now: number): SettlementBill {
        return this.transaction(() => {
            const b = this.bill(actor.workspaceId, id, null);
            this.location(actor, b.locationId);
            const key = text(input.receiptRequestKey, 'receipt request key'), reason = text(input.reason, 'review reason', 500), p = b.payment;
            if (!p || p.requestKey !== key) fail('Receipt changed; reopen the current receipt', 409);
            if (p!.actorId === actor.id) fail('Receipt recorder cannot verify or reject their own receipt', 409);
            if (verify && p!.verifiedBy === actor.id && p!.verificationReason === reason) return b;
            if (!verify && p!.rejectedBy === actor.id && p!.rejectionReason === reason) return b;
            if (b.status !== 'payable' || p!.verifiedBy || p!.rejectedBy) fail('Receipt is not awaiting independent review', 409);
            if (verify) {
                if (p!.amountMinor !== Math.abs(b.totals.dueMinor) || p!.currency !== b.currency || !Number.isSafeInteger(p!.receivedAt) || p!.receivedAt! > now)
                    fail('Receipt evidence is incomplete', 409);
                this.assertReconciled(b);
                p!.verifiedBy = actor.id; p!.verifiedAt = now; p!.verificationReason = reason;
                b.status = b.totals.dueMinor === 0 ? 'settled_zero' : b.source === 'channel' ? 'paid' : 'simulated_paid';
            } else {
                p!.rejectedBy = actor.id; p!.rejectedAt = now; p!.rejectionReason = reason;
            }
            this.save(b);
            this.audit(actor, verify ? 'settlement.bill.payment_verified' : 'settlement.bill.payment_rejected', id, reason);
            return b;
        });
    }
    addAdjustment(actor: User, id: string, input: Record<string, unknown>, now = Date.now()): SettlementEntry {
        return this.transaction(() => {
            const b = this.bill(actor.workspaceId, id, null);
            this.location(actor, b.locationId);
            if (b.status === 'draft')
                fail('Adjustments require a reviewed bill', 409);
            const amount = integer(input.amountMinor, 'adjustment amount', Number.MIN_SAFE_INTEGER), reason = text(input.reason, 'adjustment reason', 500), key = text(input.requestKey, 'adjustment request key');
            if (amount === 0)
                fail('Adjustment must be nonzero');
            const existing = this.db.prepare("SELECT payload FROM settlement_ledger WHERE workspace_id=? AND source=? AND evidence_id=? AND kind='adjustment'").get(actor.workspaceId, b.source, key);
            if (existing) {
                const e = parse<SettlementEntry>(existing);
                if (e.amountMinor !== amount || e.reason !== reason || e.referenceBillId !== id || e.actorId !== actor.id)
                    fail('Conflicting adjustment request', 409);
                return e;
            }
            const rule = b.entries[0].rule!;
            const e: SettlementEntry = { id: randomUUID(), workspaceId: b.workspaceId, locationId: b.locationId, orderId: '', source: b.source, evidenceId: key, kind: 'adjustment', amountMinor: amount, currency: b.currency, occurredAt: now, ruleAt: rule.effectiveAt, referenceBillId: id, reason, actorId: actor.id, rule };
            const previous = this.db.prepare("SELECT amount_minor FROM settlement_ledger WHERE workspace_id=? AND location_id=? AND currency=? AND source=? AND kind='adjustment'").all(b.workspaceId, b.locationId, b.currency, b.source);
            sum([...previous.map(r => Number(r.amount_minor)), amount]);
            this.insertEntry(e);
            this.audit(actor, 'settlement.adjustment.created', e.id, reason);
            return e;
        });
    }
    private filter(ws: string, input: Record<string, unknown>, ids: readonly string[] | null, alias = '') {
        const p = alias ? alias + '.' : '', s = scope(ids), where = [`${p}workspace_id=?`, `(? IS NULL OR ${p}location_id IN (SELECT value FROM json_each(?)))`], args: SQLInputValue[] = [ws, s, s];
        if (input.locationId) {
            where.push(`${p}location_id=?`);
            args.push(text(input.locationId, 'location'));
        }
        if (input.currency) {
            where.push(`${p}currency=?`);
            args.push(currency(input.currency));
        }
        if (input.source) {
            where.push(`${p}source=?`);
            args.push(source(input.source));
        }
        return { where, args };
    }
    list(ws: string, input: Record<string, unknown>, ids: readonly string[] | null) {
        const { where, args } = this.filter(ws, input, ids);
        if (input.status) {
            const status = text(input.status, 'status');
            if (!['draft', 'reviewed', 'payable', 'paid', 'simulated_paid', 'settled_zero'].includes(status))
                fail('Invalid bill status');
            where.push('status=?');
            args.push(status);
        }
        if (input.from !== undefined) {
            where.push('to_at>?');
            args.push(date(input.from));
        }
        if (input.to !== undefined) {
            where.push('from_at<?');
            args.push(date(input.to, true));
        }
        const pageSize = input.pageSize === undefined ? 50 : Number(input.pageSize);
        if (![10,25,50].includes(pageSize)) fail('Invalid bill page size');
        const page = integer(Number(input.page ?? 1), 'page', 1, 100000), total = Number(this.db.prepare(`SELECT count(*) total FROM settlement_bills WHERE ${where.join(' AND ')}`).get(...args)!.total), pages = Math.max(1, Math.ceil(total / pageSize));
        if (page > pages)
            fail('Bill page out of range');
        const rows = this.db.prepare(`SELECT payload FROM settlement_bills WHERE ${where.join(' AND ')} ORDER BY from_at DESC,id LIMIT ? OFFSET ?`).all(...args, pageSize, (page - 1) * pageSize).map(r => parse<SettlementBill>(r));
        return { rows, total, page, pages, pageSize };
    }
    report(ws: string, input: Record<string, unknown>, ids: readonly string[] | null) {
        const { where, args } = this.filter(ws, input, ids, 'l'), { from, to } = period(input);
        where.push('l.occurred_at>=?', 'l.occurred_at<?');
        args.push(from, to);
        const groups = new Map<string, {
            locationId: string;
            currency: string;
            source: SettlementSource;
            entries: SettlementEntry[];
            paid: number[];
            simulated: number[];
            settled: number[];
        }>();
        const rows = this.db.prepare(`SELECT l.payload,b.payload bill_payload FROM settlement_ledger l LEFT JOIN settlement_bill_entries be ON be.ledger_id=l.id LEFT JOIN settlement_bills b ON b.id=be.bill_id WHERE ${where.join(' AND ')} ORDER BY l.occurred_at,l.id`).all(...args);
        for (const r of rows) {
            let e = parse<SettlementEntry>(r);
            const b = r.bill_payload ? JSON.parse(String(r.bill_payload)) as SettlementBill : undefined;
            e = b?.entries.find(x => x.id === e.id) ?? this.calculate(e);
            const key = `${e.locationId}:${e.currency}:${e.source}`, g = groups.get(key) ?? { locationId: e.locationId, currency: e.currency, source: e.source, entries: [], paid: [], simulated: [], settled: [] };
            g.entries.push(e);
            if (b?.status === 'paid')
                g.paid.push(e.dueMinor!);
            if (b?.status === 'simulated_paid')
                g.simulated.push(e.dueMinor!);
            if (b?.status === 'settled_zero')
                g.settled.push(e.dueMinor!);
            groups.set(key, g);
        }
        return { rows: [...groups.values()].map(g => { const t = this.totals(g.entries); t.paidMinor = sum(g.paid); t.simulatedPaidMinor = sum(g.simulated); t.pendingMinor = sum([t.dueMinor, -t.paidMinor, -t.simulatedPaidMinor, -sum(g.settled)]); return { locationId: g.locationId, currency: g.currency, source: g.source, ...t }; }), note: 'Net confirmed revenue is not profit. Channel and simulation totals are separate; no automatic transfers.' };
    }
    adjustments(ws: string, id: string, ids: readonly string[] | null): SettlementEntry[] { const b = this.bill(ws, id, ids); return this.db.prepare("SELECT payload FROM settlement_ledger WHERE workspace_id=? AND location_id=? AND kind='adjustment' AND json_extract(payload,'$.referenceBillId')=? ORDER BY occurred_at,id").all(ws, b.locationId, id).map(r => parse<SettlementEntry>(r)); }
    reconciliation(ws: string, input: Record<string, unknown>, ids: readonly string[] | null) {
        const s = scope(ids), { from, to } = period(input), locationId = input.locationId ? text(input.locationId, 'location') : null, selectedCurrency = input.currency ? currency(input.currency) : null, selectedSource = input.source ? source(input.source) : null;
        // Select historical order location before inspecting evidence or counting exceptions.
        const orders = this.db.prepare(`SELECT o.order_id,o.location_id,p.amount_minor,p.currency,p.source,p.occurred_at FROM device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id
          WHERE o.workspace_id=? AND (? IS NULL OR o.location_id IN (SELECT value FROM json_each(?))) AND (? IS NULL OR o.location_id=?) AND (
          (p.occurred_at>=? AND p.occurred_at<?) OR EXISTS (SELECT 1 FROM channel_payments cp WHERE cp.workspace_id=o.workspace_id AND cp.order_id=o.order_id AND cp.updated_at>=? AND cp.updated_at<?) OR EXISTS (SELECT 1 FROM refund_requests r WHERE r.workspace_id=o.workspace_id AND r.order_id=o.order_id AND r.updated_at>=? AND r.updated_at<?)) AND (? IS NULL OR o.order_id=?)`).all(ws, s, s, locationId, locationId, from, to, from, to, from, to,input.orderId?text(input.orderId,'order'):null,input.orderId?text(input.orderId,'order'):null);
        const rows: {
            type: string;
            orderId: string;
            locationId: string;
            currency: string;
            reportedCurrency: string;
            source: string;
            reportedAmountMinor: number;
            confirmedAmountMinor: number;
            message: string;
        }[] = [];
        for (const o of orders) {
            const allPayments = this.db.prepare("SELECT * FROM channel_payments WHERE workspace_id=? AND order_id=? AND status='confirmed' AND source IN ('channel','simulation')").all(ws, String(o.order_id));
            const allRefunds = this.db.prepare("SELECT * FROM refund_requests WHERE workspace_id=? AND order_id=? AND status='succeeded' AND processor_source IN ('channel','simulation')").all(ws, String(o.order_id));
            const groups = new Map<string, {
                source: string;
                currency: string;
            }>();
            const include = (evidenceSource: string, evidenceCurrency: string, at: number) => { if (at >= from && at < to && (!selectedSource || selectedSource === evidenceSource) && (!selectedCurrency || selectedCurrency === evidenceCurrency))
                groups.set(`${evidenceSource}:${evidenceCurrency}`, { source: evidenceSource, currency: evidenceCurrency }); };
            include(o.source === 'simulation' ? 'simulation' : 'channel', String(o.currency), Number(o.occurred_at));
            for (const p of allPayments)
                include(String(p.source), String(p.currency), Number(p.updated_at));
            for (const r of allRefunds)
                include(String(r.processor_source), String(r.currency), Number(r.updated_at));
            for (const g of groups.values()) {
                const payments = allPayments.filter(p => p.source === g.source && p.currency === g.currency), refunds = allRefunds.filter(r => r.processor_source === g.source && r.currency === g.currency), confirmed = sum(payments.map(p => Number(p.amount_minor)));
                const add = (type: string, message: string) => rows.push({ type, orderId: String(o.order_id), locationId: String(o.location_id), currency: g.currency, reportedCurrency: String(o.currency), source: g.source, reportedAmountMinor: Number(o.amount_minor), confirmedAmountMinor: confirmed, message });
                if (!payments.length) {
                    if (allPayments.some(p => p.source === g.source))
                        add('payment_mismatch', 'Confirmed payment currency differs from device report');
                    else
                        add('unconfirmed_payment', 'Device report has no confirmed payment for this source and currency');
                }
                else if (g.currency !== o.currency || confirmed !== Number(o.amount_minor) || allPayments.some(p => p.source === g.source && p.currency !== g.currency))
                    add('payment_mismatch', 'Confirmed payment amount or currency differs from device report');
                if (payments.length > 1)
                    add('suspected_duplicate', 'Multiple confirmed payments require investigation');
                if (refunds.some(r => payments.length !== 1))
                    add('ambiguous_refund', 'Cannot associate successful refund with exactly one original payment');
                for (const p of payments) {
                    if (!this.db.prepare('SELECT 1 FROM settlement_rules WHERE workspace_id=? AND location_id=? AND currency=? AND effective_at<=? LIMIT 1').get(ws, String(o.location_id), g.currency, Number(p.updated_at))) {
                        add('missing_rule', 'Create a rule covering original confirmed payment time');
                        break;
                    }
                }
            }
        }
        return { rows, total: rows.length };
    }
}
