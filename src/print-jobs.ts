import { randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { User } from './types.js';
import type { Permission } from './permissions.js';
import { RegistryError, type Device } from './devices/types.js';
type Source = 'device' | 'simulation';
type AttemptState = 'queued' | 'sent' | 'running' | 'unknown' | 'succeeded' | 'failed' | 'cancelled';
export interface PrintAttempt {
    id: string;
    jobId: string;
    actorId: string;
    key: string;
    reason: string;
    copies: number;
    state: AttemptState;
    createdAt: number;
    sentAt: number | null;
    lastSentAt: number | null;
    printedCopies: number | null;
    wastedCopies: number | null;
    finishedAt: number | null;
    supplyLoadId: string | null;
}
interface Job {
    ownershipId: number | null;
    id: string;
    workspaceId: string;
    locationId: string;
    deviceId: string;
    orderId: string;
    source: Source;
    actorId: string;
    expectedCopies: number | null;
    createdAt: number;
}
export interface PrintSummary extends Job {
    attempts: PrintAttempt[];
    state: string;
    printedCopies: number | null;
    wastedCopies: number | null;
    remainingCopies: number | null;
    refundHeld: boolean;
    consumables: {
        operationId: string;
        reason: string;
        at: number;
        paperBefore: number | null;
        paperAfter: number | null;
        ribbonBefore: number | null;
        ribbonAfter: number | null;
    }[];
}
export interface PrintEnvelope {
    v: 1;
    type: 'print.execute' | 'print.query';
    id: string;
    jobId: string;
    orderId: string;
    copies: number;
    expiresAt: number;
}
function fail(message: string, status = 409): never { throw new RegistryError(status, message); }
const qty = (value: unknown) => Number.isSafeInteger(value) && Number(value) >= 1 && Number(value) <= 100 ? Number(value) : fail('Print quantity must be 1–100', 422);
const reason = (value: unknown) => typeof value === 'string' && value.trim().length > 0 && value.length <= 500 ? value.trim() : fail('A reason is required (maximum 500 characters)', 422);
const terminal = (state: AttemptState) => ['succeeded', 'failed', 'cancelled'].includes(state);
export class PrintJobStore {
    constructor(private readonly db: DatabaseSync, private readonly authorize: (actor: User, permission: Permission, locationId?: string) => void, private readonly audit: (actor: User, action: string, target: string, outcome: string) => void, private readonly user: (id: string) => User | null) { }
    private tx<T>(fn: () => T): T { if (this.db.isTransaction)
        return fn(); this.db.exec('BEGIN IMMEDIATE'); try {
        const result = fn();
        this.db.exec('COMMIT');
        return result;
    }
    catch (e) {
        this.db.exec('ROLLBACK');
        throw e;
    } }
    private job(ws: string, orderId: string): Job | null { const row = this.db.prepare('SELECT payload FROM print_jobs WHERE workspace_id=? AND order_id=?').get(ws, orderId); return row ? JSON.parse(String(row.payload)) as Job : null; }
    private attempts(id: string): PrintAttempt[] { return this.db.prepare('SELECT payload FROM print_attempts WHERE job_id=? ORDER BY rowid').all(id).map(r => JSON.parse(String(r.payload)) as PrintAttempt); }
    private saveAttempt(a: PrintAttempt) { this.db.prepare('UPDATE print_attempts SET payload=? WHERE id=?').run(JSON.stringify(a), a.id); }
    private authorized(actor: User, orderId: string): Job { const job = this.job(actor.workspaceId, orderId); if (!job)
        fail('Print job not found', 404); this.authorize(actor, 'order.manage', job!.locationId); return job!; }
    private refundHeld(ws: string, orderId: string) { return !!this.db.prepare("SELECT 1 FROM refund_requests WHERE workspace_id=? AND order_id=? AND status IN ('requested','approved','processing','succeeded')").get(ws, orderId); }
    private confirmed(job: Job) { const rows = this.db.prepare("SELECT amount_minor,currency,source FROM channel_payments WHERE workspace_id=? AND order_id=? AND status='confirmed'").all(job.workspaceId, job.orderId); const reported = this.db.prepare('SELECT p.amount_minor,p.currency FROM device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id WHERE o.workspace_id=? AND o.order_id=?').get(job.workspaceId, job.orderId); return rows.length === 1 && rows[0]!.amount_minor === reported?.amount_minor && rows[0]!.currency === reported?.currency && rows[0]!.source === (job.source === 'simulation' ? 'simulation' : 'channel'); }
    /** Payment adapter must call within the transaction recording trusted confirmation. */
    ensurePaidOrder(actor: User, orderId: string, now = Date.now()): void {
        if (!this.db.isTransaction)
            throw new Error('Print job creation requires the payment transaction');
        if (this.job(actor.workspaceId, orderId))
            return;
        // Never create a new initial print for an order that already used the legacy driver.
        if (this.db.prepare("SELECT 1 FROM device_commands WHERE workspace_id=? AND order_id=? AND type='reprint' UNION ALL SELECT 1 FROM order_fulfillment_events WHERE workspace_id=? AND order_id=? AND stage='print' LIMIT 1").get(actor.workspaceId, orderId, actor.workspaceId, orderId))
            return;
        const row = this.db.prepare('SELECT o.*,p.source FROM device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id WHERE o.workspace_id=? AND o.order_id=?').get(actor.workspaceId, orderId);
        if (!row)
            fail('Order not found', 404);
        const snapshot = JSON.parse(String(row!.pricing_snapshot_json));
        const ownership = this.db.prepare('SELECT id FROM device_ownership_history WHERE device_id=? AND workspace_id=? AND location_id=? AND start_at<=? AND (end_at IS NULL OR end_at>?) ORDER BY id DESC LIMIT 1').get(String(row!.device_id), actor.workspaceId, String(row!.location_id), Number(row!.received_at), Number(row!.received_at));
        const job: Job = { ownershipId: ownership ? Number(ownership.id) : null, id: randomUUID(), workspaceId: actor.workspaceId, locationId: String(row!.location_id), deviceId: String(row!.device_id), orderId, source: row!.source as Source, actorId: actor.id, expectedCopies: Number.isSafeInteger(snapshot?.copies) && snapshot.copies >= 1 && snapshot.copies <= 100 ? snapshot.copies : null, createdAt: now };
        this.db.prepare('INSERT INTO print_jobs(id,workspace_id,order_id,payload) VALUES (?,?,?,?)').run(job.id, job.workspaceId, orderId, JSON.stringify(job));
        if (job.expectedCopies !== null && this.confirmed(job) && !this.refundHeld(job.workspaceId, orderId))
            this.createAttempt(job, actor, 'initial', 'Confirmed payment', job.expectedCopies, now);
        this.audit(actor, 'order.print.created', job.id, 'awaiting fulfillment');
    }
    private createAttempt(job: Job, actor: User, key: string, why: string, copies: number, now: number) { const a: PrintAttempt = { id: randomUUID(), jobId: job.id, actorId: actor.id, key, reason: why, copies, state: 'queued', createdAt: now, sentAt: null, lastSentAt: null, printedCopies: null, wastedCopies: null, finishedAt: null, supplyLoadId: null }; this.db.prepare('INSERT INTO print_attempts(id,job_id,payload) VALUES (?,?,?)').run(a.id, job.id, JSON.stringify(a)); this.audit(actor, 'order.print.queued', a.id, why); return a; }
    status(ws: string, orderId: string, now = Date.now()): Omit<PrintSummary, 'consumables'> | null {
        const job = this.job(ws, orderId);
        if (!job)
            return null;
        const attempts = this.attempts(job.id), refundHeld = this.refundHeld(ws, orderId);
        const completed = attempts.filter(a => a.state !== 'cancelled' && terminal(a.state));
        const uncertain = completed.some(a => a.printedCopies === null || a.wastedCopies === null);
        const printedCopies = uncertain ? null : completed.reduce((sum, a) => sum + a.printedCopies!, 0), wastedCopies = uncertain ? null : completed.reduce((sum, a) => sum + a.wastedCopies!, 0);
        const remainingCopies = job.expectedCopies === null || printedCopies === null ? null : Math.max(0, job.expectedCopies - printedCopies);
        const live = attempts.find(a => !terminal(a.state));
        const state = refundHeld ? 'refund_hold' : !this.confirmed(job) ? 'payment_issue' : live ? (live.sentAt !== null && now - live.sentAt >= 30000 ? 'unknown' : live.state) : uncertain ? 'unknown' : job.expectedCopies === null ? 'awaiting_plan' : remainingCopies === 0 ? 'completed' : printedCopies! > 0 ? 'partial' : 'needs_print';
        return { ...job, attempts, state, printedCopies, wastedCopies, remainingCopies, refundHeld };
    }
    summary(ws: string, orderId: string, now = Date.now()): PrintSummary | null {
        const job = this.status(ws, orderId, now);
        if (!job) return null;
        const number = (value: unknown) => typeof value === 'number' ? value : null;
        const consumables = this.db.prepare("SELECT payload FROM supplies_history WHERE workspace_id=? AND location_id=? AND device_id=? AND source=? AND json_extract(payload,'$.observation.orderId')=? ORDER BY rowid LIMIT 1000").all(ws, job.locationId, job.deviceId, job.source, orderId).map(row => { const h = JSON.parse(String(row.payload)); return { operationId: String(h.observation.operationId ?? ''), reason: String(h.reason), at: Number(h.at), paperBefore: number(h.before?.paper), paperAfter: number(h.after?.paper), ribbonBefore: number(h.before?.ribbon), ribbonAfter: number(h.after?.ribbon) }; });
        return { ...job, consumables };
    }
    assertPlanEligible(actor: User, orderId: string): void {
        const job = this.authorized(actor, orderId);
        if (job.expectedCopies !== null)
        fail('Print plan is already fixed'); if (this.refundHeld(job.workspaceId, orderId))
        fail('Printing is on refund hold'); if (!this.confirmed(job))
        fail('Reconcile confirmed payment first');
        const blocked = this.deviceBlock(job, false);
        if (blocked) fail(blocked);
    }
    assertRetryEligible(actor: User, orderId: string, now = Date.now()): void {
        const job = this.authorized(actor, orderId), summary = this.summary(actor.workspaceId, orderId, now)!;
        if (summary.refundHeld) fail('Printing is on refund hold');
        if (!this.confirmed(job)) fail('Reconcile confirmed payment first');
        if (summary.attempts.some(a => !terminal(a.state))) fail('Existing print result is pending or unknown; query the original attempt');
        if (summary.remainingCopies === null) fail('Print quantity is unknown; reconcile device evidence');
        if (summary.remainingCopies === 0) fail('All requested copies are already printed');
        const blocked = this.deviceBlock(job);
        if (blocked) fail(blocked);
    }
    plan(actor: User, orderId: string, copiesInput: unknown, whyInput: unknown, now = Date.now()) { return this.tx(() => { const job = this.authorized(actor, orderId), copies = qty(copiesInput), why = reason(whyInput); this.assertPlanEligible(actor, orderId); job.expectedCopies = copies; this.db.prepare('UPDATE print_jobs SET payload=? WHERE id=?').run(JSON.stringify(job), job.id); this.createAttempt(job, actor, 'initial', why, copies, now); this.audit(actor, 'order.print.plan', job.id, why); }); }
    retry(actor: User, orderId: string, keyInput: unknown, whyInput: unknown, now = Date.now()) {
        return this.tx(() => {
            const job = this.authorized(actor, orderId), why = reason(whyInput);
            if (typeof keyInput !== 'string' || !/^[a-f0-9-]{36}$/i.test(keyInput))
                fail('Invalid print request key', 422);
            const key = keyInput as string, previous = this.attempts(job.id).find(a => a.key === key);
            if (previous) {
                if (previous.actorId !== actor.id || previous.reason !== why)
                    fail('Conflicting print request');
                return previous;
            }
            this.assertRetryEligible(actor, orderId, now);
            return this.createAttempt(job, actor, key, why, this.summary(actor.workspaceId, orderId, now)!.remainingCopies!, now);
        });
    }
    holdForRefund(ws: string, orderId: string, now = Date.now()) { const job = this.job(ws, orderId); if (!job)
        return; for (const a of this.attempts(job.id))
        if (a.state === 'queued' && a.sentAt === null) {
            a.state = 'cancelled';
            a.finishedAt = now;
            a.printedCopies = 0;
            a.wastedCopies = 0;
            this.saveAttempt(a);
        } }
    assertLegacyReprintSafe(ws: string, orderId: string) { if (this.job(ws, orderId))
        fail('Use the managed print job'); if (this.refundHeld(ws, orderId))
        fail('Printing is on refund hold'); }
    assertRefundSafe(ws: string, orderId: string) {
        if (this.db.prepare("SELECT 1 FROM device_commands c WHERE c.workspace_id=? AND c.order_id=? AND c.type='reprint' AND NOT EXISTS (SELECT 1 FROM order_fulfillment_events e WHERE e.workspace_id=c.workspace_id AND e.order_id=c.order_id AND e.operation_id=c.id AND e.stage='print' AND e.accepted=1 AND e.status IN ('succeeded','failed'))").get(ws, orderId))
            fail('Legacy print result is pending or unknown; reconcile device evidence before refund processing');
        const job = this.job(ws, orderId);
        if (job && this.attempts(job.id).some(a => !terminal(a.state) && a.sentAt !== null))
            fail('Print result is pending or unknown. Reconcile the original attempt before refund processing');
    }
    private deviceBlock(job: Job, requireProtocol = true): string | null {
        const current = this.db.prepare('SELECT location_id,print_protocol,deleted_at,lifecycle_state FROM devices WHERE id=? AND workspace_id=?').get(job.deviceId, job.workspaceId);
        if (!current || current.deleted_at !== null) return 'Order device is no longer available';
        const ownership = this.db.prepare('SELECT id FROM device_ownership_history WHERE device_id=? AND end_at IS NULL').get(job.deviceId);
        if (job.ownershipId !== (ownership ? Number(ownership.id) : null))
            return 'Device ownership has changed since this order';
        if (current.location_id !== job.locationId) return 'Device has moved since this order';
        if (current.lifecycle_state === 'disabled') return 'Order device is disabled';
        if (requireProtocol && current.print_protocol !== 1) return 'Device does not support the managed print protocol';
        return null;
    }
    private deliverable(device: Pick<Device, 'workspaceId' | 'id'>, source: Source, a: PrintAttempt, job: Job): boolean {
        if (this.deviceBlock(job) || job.deviceId !== device.id || job.workspaceId !== device.workspaceId || job.source !== source || terminal(a.state))
            return false;
        // Querying an uncertain attempt is read-only and must continue during a refund hold.
        if (a.sentAt !== null)
            return true;
        const user = this.user(a.actorId);
        if (!user || user.mustChangePassword)
            return false;
        try {
            this.authorize({ ...user, workspaceId: job.workspaceId }, 'order.manage', job.locationId);
        }
        catch {
            return false;
        }
        return this.confirmed(job) && !this.refundHeld(job.workspaceId, job.orderId);
    }
    commands(device: Pick<Device, 'workspaceId' | 'id'>, source: Source, now = Date.now()): PrintEnvelope[] {
        const rows = this.db.prepare("SELECT j.payload FROM print_jobs j WHERE j.workspace_id=? AND json_extract(j.payload,'$.deviceId')=? AND EXISTS (SELECT 1 FROM print_attempts a WHERE a.job_id=j.id AND json_extract(a.payload,'$.state') NOT IN ('succeeded','failed','cancelled')) ORDER BY j.rowid LIMIT 100").all(device.workspaceId, device.id);
        const pending = rows.flatMap(r => { const job = JSON.parse(String(r.payload)) as Job; return this.attempts(job.id).filter(a => !terminal(a.state)).map(a => ({ job, a })); });
        // One active operation per printer, including operations awaiting a lost result.
        const next = pending.find(x => x.a.sentAt !== null) ?? pending.find(x => this.deliverable(device, source, x.a, x.job));
        if (!next)
            return [];
        const { job, a } = next;
        if (!this.deliverable(device, source, a, job) || a.lastSentAt !== null && now - a.lastSentAt < 5000)
            return [];
        return [{ v: 1, type: a.sentAt === null ? 'print.execute' : 'print.query', id: a.id, jobId: job.id, orderId: job.orderId, copies: a.copies, expiresAt: now + 30000 }];
    }
    forwarded(device: Pick<Device, 'workspaceId' | 'id'>, source: Source, input: PrintEnvelope, now = Date.now()): boolean {
        return this.tx(() => {
            const job = this.job(device.workspaceId, input.orderId);
            if (!job)
                return false;
            const a = this.attempts(job.id).find(x => x.id === input.id);
            if (!a || !this.deliverable(device, source, a, job) || input.v !== 1 || input.jobId !== job.id || input.copies !== a.copies || input.type !== (a.sentAt === null ? 'print.execute' : 'print.query') || !Number.isSafeInteger(input.expiresAt) || input.expiresAt <= now || input.expiresAt > now + 30000)
                return false;
            a.lastSentAt = now;
            if (a.sentAt === null) {
                a.sentAt = now;
                a.state = 'sent';
            }
            else if (now - a.sentAt >= 30000)
                a.state = 'unknown';
            this.saveAttempt(a);
            return true;
        });
    }
    ingest(device: Pick<Device, 'workspaceId' | 'id'>, event: {
        operationId: string;
        orderId: string;
        status: string;
        occurredAt: number;
        printedCopies?: number;
        wastedCopies?: number;
        supplyLoadId?: string;
    }, source: Source, now = Date.now()) {
        const job = this.job(device.workspaceId, event.orderId);
        if (!job)
            return;
        const a = this.attempts(job.id).find(a => a.id === event.operationId);
        if (!a)
            fail('Print receipt does not match a managed attempt');
        if (job.deviceId !== device.id || job.source !== source)
            fail('Print receipt scope mismatch', 403);
        if (terminal(a.state))
            return;
        if (event.status === 'succeeded' || event.status === 'failed') {
            if (event.printedCopies === undefined || event.wastedCopies === undefined)
                fail('Managed print receipts require both printed and wasted quantities', 422);
            if (event.printedCopies !== undefined && event.printedCopies > a.copies)
                fail('Printed quantity exceeds attempt quantity', 422);
            a.state = event.status;
            a.printedCopies = event.printedCopies ?? null;
            a.wastedCopies = event.wastedCopies ?? null;
            a.finishedAt = now;
            a.supplyLoadId = event.supplyLoadId ?? null;
        }
        else {
            a.state = 'running';
            a.sentAt ??= now;
        }
        this.saveAttempt(a);
    }
}
