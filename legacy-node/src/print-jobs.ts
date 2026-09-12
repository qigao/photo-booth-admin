import { randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { User } from './types.js';
import type { Permission } from './permissions.js';
import { RegistryError, type Device } from './devices/types.js';
type Source = 'device' | 'simulation';
type AttemptState = 'queued' | 'sent' | 'running' | 'unknown' | 'succeeded' | 'failed' | 'cancelled';
export interface PrintAttempt {
    targetDeviceId?: string;
    targetLocationId?: string;
    targetOwnershipId?: number | null;
    manifestKeys?: string[];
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
export interface PrintCompensation {
    id: string;
    workspaceId: string;
    orderId: string;
    refundId: string;
    attemptId: string;
    requestKey: string;
    requesterId: string;
    reason: string;
    status: 'queued' | 'succeeded' | 'failed' | 'cancelled';
    copies: number;
    createdAt: number;
    updatedAt: number;
}
interface Job {
    mode?: 'immediate' | 'deferred';
    sourceOwnershipStartedAt?: number;
    targetDeviceId?: string;
    targetLocationId?: string;
    targetOwnershipId?: number | null;
    targetOwnershipStartedAt?: number;
    manifestKeys?: string[];
    releaseKey?: string;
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
    compensation: PrintCompensation | null;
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
    manifestPath?: string;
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
    private compensationByAttempt(attemptId: string): PrintCompensation | null {
        const row = this.db.prepare('SELECT id,workspace_id workspaceId,order_id orderId,refund_id refundId,attempt_id attemptId,request_key requestKey,requester_id requesterId,reason,status,created_at createdAt,updated_at updatedAt FROM print_compensations WHERE attempt_id=?').get(attemptId) as Record<string, unknown> | undefined;
        if (!row) return null;
        const attempt = this.db.prepare('SELECT payload FROM print_attempts WHERE id=?').get(attemptId) as { payload?: string } | undefined;
        const payload = attempt ? JSON.parse(String(attempt.payload)) as PrintAttempt : null;
        return { ...row, status: String(row.status) as PrintCompensation['status'], copies: payload?.copies ?? 0 } as PrintCompensation;
    }
    private compensationForRefund(ws: string, refundId: string): PrintCompensation | null {
        const row = this.db.prepare('SELECT id,workspace_id workspaceId,order_id orderId,refund_id refundId,attempt_id attemptId,request_key requestKey,requester_id requesterId,reason,status,created_at createdAt,updated_at updatedAt FROM print_compensations WHERE workspace_id=? AND refund_id=?').get(ws, refundId) as Record<string, unknown> | undefined;
        if (!row) return null;
        const attempt = this.db.prepare('SELECT payload FROM print_attempts WHERE id=?').get(String(row.attemptId)) as { payload?: string } | undefined;
        const payload = attempt ? JSON.parse(String(attempt.payload)) as PrintAttempt : null;
        return { ...row, status: String(row.status) as PrintCompensation['status'], copies: payload?.copies ?? 0 } as PrintCompensation;
    }
    compensation(ws: string, orderId: string): PrintCompensation | null {
        const row = this.db.prepare('SELECT id,workspace_id workspaceId,order_id orderId,refund_id refundId,attempt_id attemptId,request_key requestKey,requester_id requesterId,reason,status,created_at createdAt,updated_at updatedAt FROM print_compensations WHERE workspace_id=? AND order_id=? ORDER BY created_at DESC LIMIT 1').get(ws, orderId) as Record<string, unknown> | undefined;
        if (!row) return null;
        const attempt = this.db.prepare('SELECT payload FROM print_attempts WHERE id=?').get(String(row.attemptId)) as { payload?: string } | undefined;
        const payload = attempt ? JSON.parse(String(attempt.payload)) as PrintAttempt : null;
        return { ...row, status: String(row.status) as PrintCompensation['status'], copies: payload?.copies ?? 0 } as PrintCompensation;
    }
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
        const printSnapshot = JSON.parse(String(row!.print_snapshot_json ?? 'null'));
        const ownership = this.db.prepare('SELECT id FROM device_ownership_history WHERE device_id=? AND workspace_id=? AND location_id=? AND start_at<=? AND (end_at IS NULL OR end_at>?) ORDER BY id DESC LIMIT 1').get(String(row!.device_id), actor.workspaceId, String(row!.location_id), Number(row!.received_at), Number(row!.received_at));
        const job: Job = { ownershipId: ownership ? Number(ownership.id) : null, id: randomUUID(), workspaceId: actor.workspaceId, locationId: String(row!.location_id), deviceId: String(row!.device_id), orderId, source: row!.source as Source, actorId: actor.id, expectedCopies: Number.isSafeInteger(snapshot?.copies) && snapshot.copies >= 1 && snapshot.copies <= 100 ? snapshot.copies : null, createdAt: now };
        job.mode = printSnapshot?.mode === 'deferred' ? 'deferred' : 'immediate';
        if(job.mode==='deferred')job.sourceOwnershipStartedAt=printSnapshot.ownershipStartedAt;
        if (printSnapshot && job.expectedCopies === null) job.expectedCopies = Number.isSafeInteger(printSnapshot.copies) && printSnapshot.copies >= 1 && printSnapshot.copies <= 100 ? printSnapshot.copies : null;
        this.db.prepare('INSERT INTO print_jobs(id,workspace_id,order_id,payload) VALUES (?,?,?,?)').run(job.id, job.workspaceId, orderId, JSON.stringify(job));
        if (job.mode !== 'deferred' && job.expectedCopies !== null && this.confirmed(job) && !this.refundHeld(job.workspaceId, orderId))
            this.createAttempt(job, actor, 'initial', 'Confirmed payment', job.expectedCopies, now);
        this.audit(actor, 'order.print.created', job.id, 'awaiting fulfillment');
    }
    private createAttempt(job: Job, actor: User, key: string, why: string, copies: number, now: number) { const a: PrintAttempt = { id: randomUUID(), jobId: job.id, actorId: actor.id, key, reason: why, copies, state: 'queued', createdAt: now, sentAt: null, lastSentAt: null, printedCopies: null, wastedCopies: null, finishedAt: null, supplyLoadId: null, ...(job.mode === 'deferred' ? {targetDeviceId:job.targetDeviceId,targetLocationId:job.targetLocationId,targetOwnershipId:job.targetOwnershipId,manifestKeys:job.manifestKeys} : {}) }; this.db.prepare('INSERT INTO print_attempts(id,job_id,payload) VALUES (?,?,?)').run(a.id, job.id, JSON.stringify(a)); this.audit(actor, 'order.print.queued', a.id, why); return a; }
    status(ws: string, orderId: string, now = Date.now()): Omit<PrintSummary, 'consumables'> | null {
        const job = this.job(ws, orderId);
        if (!job)
            return null;
        const attempts = this.attempts(job.id), refundHeld = this.refundHeld(ws, orderId), compensation = this.compensation(ws, orderId);
        const completed = attempts.filter(a => a.state !== 'cancelled' && terminal(a.state));
        const uncertain = completed.some(a => a.printedCopies === null || a.wastedCopies === null);
        const printedCopies = uncertain ? null : completed.reduce((sum, a) => sum + a.printedCopies!, 0), wastedCopies = uncertain ? null : completed.reduce((sum, a) => sum + a.wastedCopies!, 0);
        const remainingCopies = job.expectedCopies === null || printedCopies === null ? null : Math.max(0, job.expectedCopies - printedCopies);
        const live = attempts.find(a => !terminal(a.state));
        const state = compensation && ['queued'].includes(compensation.status) ? 'compensation_queued' : compensation && compensation.status === 'failed' ? 'compensation_failed' : compensation && compensation.status === 'succeeded' ? 'compensation_succeeded' : refundHeld ? 'refund_hold' : !this.confirmed(job) ? 'payment_issue' : live ? (live.sentAt !== null && now - live.sentAt >= 30000 ? 'unknown' : live.state) : uncertain ? 'unknown' : job.mode === 'deferred' && !job.releaseKey ? 'awaiting_scan' : job.expectedCopies === null ? 'awaiting_plan' : remainingCopies === 0 ? 'completed' : printedCopies! > 0 ? 'partial' : 'needs_print';
        return { ...job, attempts, state, printedCopies, wastedCopies, remainingCopies, refundHeld, compensation };
    }
    summary(ws: string, orderId: string, now = Date.now()): PrintSummary | null {
        const job = this.status(ws, orderId, now);
        if (!job) return null;
        const number = (value: unknown) => typeof value === 'number' ? value : null;
        const consumables = this.db.prepare("SELECT payload FROM supplies_history WHERE workspace_id=? AND location_id=? AND device_id=? AND source=? AND json_extract(payload,'$.observation.orderId')=? ORDER BY rowid LIMIT 1000").all(ws, job.targetLocationId ?? job.locationId, job.targetDeviceId ?? job.deviceId, job.source, orderId).map(row => { const h = JSON.parse(String(row.payload)); return { operationId: String(h.observation.operationId ?? ''), reason: String(h.reason), at: Number(h.at), paperBefore: number(h.before?.paper), paperAfter: number(h.after?.paper), ribbonBefore: number(h.before?.ribbon), ribbonAfter: number(h.after?.ribbon) }; });
        return { ...job, consumables };
    }
    assertPlanEligible(actor: User, orderId: string): void {
        const job = this.authorized(actor, orderId);
        if (job.mode === 'deferred') fail('Deferred printing requires customer release');
        if (job.expectedCopies !== null)
        fail('Print plan is already fixed'); if (this.refundHeld(job.workspaceId, orderId))
        fail('Printing is on refund hold'); if (!this.confirmed(job))
        fail('Reconcile confirmed payment first');
        const blocked = this.deviceBlock(job, false);
        if (blocked) fail(blocked);
    }
    assertRetryEligible(actor: User, orderId: string, now = Date.now()): void {
        const job = this.authorized(actor, orderId), summary = this.summary(actor.workspaceId, orderId, now)!;
        if (job.mode === 'deferred' && !job.releaseKey) fail('Deferred printing requires customer release');
        if (summary.refundHeld) fail('Printing is on refund hold');
        if (!this.confirmed(job)) fail('Reconcile confirmed payment first');
        if (summary.attempts.some(a => !terminal(a.state))) fail('Existing print result is pending or unknown; query the original attempt');
        if (summary.remainingCopies === null) fail('Print quantity is unknown; reconcile device evidence');
        if (summary.remainingCopies === 0) fail('All requested copies are already printed');
        if(job.mode==='deferred')this.materialKeys(job);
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
    refundSafetyReason(ws: string, orderId: string): string | null {
        try { this.assertRefundSafe(ws, orderId); return null; }
        catch (error) { if (error instanceof RegistryError) return error.message; throw error; }
    }
    assertRefundSafe(ws: string, orderId: string) {
        if (this.db.prepare("SELECT 1 FROM device_commands c WHERE c.workspace_id=? AND c.order_id=? AND c.type='reprint' AND NOT EXISTS (SELECT 1 FROM order_fulfillment_events e WHERE e.workspace_id=c.workspace_id AND e.order_id=c.order_id AND e.operation_id=c.id AND e.stage='print' AND e.accepted=1 AND e.status IN ('succeeded','failed'))").get(ws, orderId))
            fail('Legacy print result is pending or unknown; reconcile device evidence before refund processing');
        const job = this.job(ws, orderId);
        if (job && this.attempts(job.id).some(a => !terminal(a.state) && a.sentAt !== null))
            fail('Print result is pending or unknown. Reconcile the original attempt before refund processing');
    }
    assertCompensationEligible(actor: User, orderId: string, refundId: string): void {
        const job = this.authorized(actor, orderId), refund = this.db.prepare('SELECT early_refund,status,order_id FROM refund_requests WHERE workspace_id=? AND id=?').get(actor.workspaceId, refundId) as { early_refund?: number; status?: string; order_id?: string } | undefined;
        if (!refund || refund.order_id !== orderId) fail('Refund not found', 404);
        if (Number(refund.early_refund) !== 1 || refund.status !== 'succeeded') fail('Only a succeeded exceptional refund can create compensation', 409);
        if (this.compensationForRefund(actor.workspaceId, refundId)) fail('A compensation attempt already exists');
        if (job.expectedCopies === null) fail('Print quantity is unknown; reconcile the sold package first');
        const attempts = this.attempts(job.id);
        if (!attempts.length || attempts.some(a => !terminal(a.state))) fail('Reconcile the original print attempt before compensation');
        if (attempts.some(a => a.printedCopies === null || a.wastedCopies === null)) fail('Print quantities are unknown; reconcile device evidence');
        const printed = attempts.filter(a => a.state !== 'cancelled').reduce((sum, a) => sum + (a.printedCopies ?? 0), 0), remaining = Math.max(0, job.expectedCopies - printed);
        if (remaining <= 0) fail('No uncompensated print copies remain');
        const blocked = this.deviceBlock(job); if (blocked) fail(blocked);
    }
    createCompensation(actor: User, orderId: string, refundId: string, requestKeyInput: unknown, reasonInput: unknown, now = Date.now()): PrintCompensation {
        return this.tx(() => {
            const requestKey = typeof requestKeyInput === 'string' && requestKeyInput.trim() && requestKeyInput.length <= 128 ? requestKeyInput.trim() : fail('Invalid compensation request key', 422), why = reason(reasonInput);
            const existing = this.db.prepare('SELECT id,workspace_id workspaceId,order_id orderId,refund_id refundId,attempt_id attemptId,request_key requestKey,requester_id requesterId,reason,status,created_at createdAt,updated_at updatedAt FROM print_compensations WHERE workspace_id=? AND order_id=? AND request_key=?').get(actor.workspaceId, orderId, requestKey) as Record<string, unknown> | undefined;
            if (existing) {
                if (String(existing.refundId) !== refundId || String(existing.requesterId) !== actor.id || String(existing.reason) !== why) fail('Conflicting compensation request');
                return this.compensationForRefund(actor.workspaceId, refundId)!;
            }
            this.assertCompensationEligible(actor, orderId, refundId);
            const job = this.job(actor.workspaceId, orderId)!;
            const attempts = this.attempts(job.id), printed = attempts.filter(a => a.state !== 'cancelled').reduce((sum, a) => sum + (a.printedCopies ?? 0), 0), copies = job.expectedCopies! - printed;
            const attempt = this.createAttempt(job, actor, `compensation:${refundId}`, why, copies, now), id = randomUUID();
            this.db.prepare('INSERT INTO print_compensations(id,workspace_id,order_id,refund_id,attempt_id,request_key,requester_id,reason,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?,? ,\'queued\',?,?)').run(id, actor.workspaceId, orderId, refundId, attempt.id, requestKey, actor.id, why, now, now);
            this.audit(actor, 'order.print.compensation.queued', id, 'queued');
            return this.compensationForRefund(actor.workspaceId, refundId)!;
        });
    }
    private materialKeys(job: Job): string[] {
        const row = this.db.prepare('SELECT photo_count,photos_json FROM device_orders WHERE workspace_id=? AND order_id=?').get(job.workspaceId,job.orderId);
        const keys = row ? JSON.parse(String(row.photos_json)) as string[] : [];
        if (!row || Number(row.photo_count) < 1 || keys.length !== Number(row.photo_count) || keys.some(key => !key.startsWith(`${job.workspaceId}/${job.deviceId}/${job.orderId}/`))) fail('All order photos must be uploaded before printing');
        if (this.db.prepare('SELECT 1 FROM order_collection_deletions WHERE workspace_id=? AND order_id=? UNION ALL SELECT 1 FROM order_photo_deletions WHERE workspace_id=? AND order_id=? LIMIT 1').get(job.workspaceId,job.orderId,job.workspaceId,job.orderId)) fail('Order photos are deleted or awaiting deletion');
        if (job.manifestKeys && JSON.stringify(job.manifestKeys) !== JSON.stringify(keys)) fail('Print materials no longer match the released album');
        return keys;
    }
    releaseDeferred(actor: User, orderId: string, targetDeviceId: string, requestKey: string, now = Date.now()): PrintAttempt {
        return this.tx(() => {
            const job = this.authorized(actor,orderId);
            if (job.mode !== 'deferred') fail('Order does not use deferred printing');
            if (typeof requestKey !== 'string' || !requestKey.trim() || requestKey.length > 128) fail('Invalid print request key',422);
            if (job.releaseKey) {
                if (job.releaseKey !== requestKey || job.targetDeviceId !== targetDeviceId) fail('Initial print entitlement was already released');
                return this.attempts(job.id).find(a=>a.key==='initial')!;
            }
            if (!this.confirmed(job)) fail('Reconcile confirmed payment first');
            if (this.refundHeld(job.workspaceId,orderId)) fail('Printing is on refund hold');
            if (job.expectedCopies === null) fail('Print quantity is unknown');
            if (this.attempts(job.id).length) fail('Initial print entitlement was already used');
            const target = this.db.prepare('SELECT location_id,ownership_started_at FROM devices WHERE workspace_id=? AND id=? AND deleted_at IS NULL').get(job.workspaceId,targetDeviceId);
            if (!target) fail('Target printer is not available in this dealer',403);
            this.authorize(actor,'order.manage',String(target.location_id));
            const ownership=this.db.prepare('SELECT id FROM device_ownership_history WHERE device_id=? AND end_at IS NULL').get(targetDeviceId);
            job.targetDeviceId=targetDeviceId;job.targetLocationId=String(target.location_id);job.targetOwnershipId=ownership?Number(ownership.id):null;job.targetOwnershipStartedAt=Number(target.ownership_started_at);
            const blocked=this.deviceBlock(job);if(blocked)fail(blocked);
            job.manifestKeys=this.materialKeys(job);job.releaseKey=requestKey;
            this.db.prepare('UPDATE print_jobs SET payload=? WHERE id=?').run(JSON.stringify(job),job.id);
            return this.createAttempt(job,actor,'initial','Customer selected printer',job.expectedCopies,now);
        });
    }
    printMaterials(device: Pick<Device,'id'|'workspaceId'>, source: Source, orderId: string, attemptId: string): {key:string;index:number}[] {
        const job=this.job(device.workspaceId,orderId);
        if(!job || job.mode!=='deferred' || !job.releaseKey || job.targetDeviceId!==device.id || job.source!==source) fail('Print material target scope mismatch',403);
        const attempt=this.attempts(job.id).find(a=>a.id===attemptId);
        if(!attempt || terminal(attempt.state)) fail('Print material attempt is no longer active',403);
        const blocked=this.deviceBlock(job);if(blocked)fail(blocked,403);
        const actor=this.user(attempt.actorId);
        if(!actor||actor.mustChangePassword)fail('Print material operator is no longer authorized',403);
        this.authorize({...actor,workspaceId:job.workspaceId},'order.manage',job.locationId);
        this.authorize({...actor,workspaceId:job.workspaceId},'order.manage',job.targetLocationId!);
        if(!this.confirmed(job)||(this.refundHeld(job.workspaceId,orderId)&&!this.compensationByAttempt(attemptId)))fail('Print material entitlement is unavailable',403);
        return this.materialKeys(job).map((key,index)=>({key,index}));
    }
    acceptsReceipt(device: Pick<Device,'id'|'workspaceId'>,orderId:string,operationId:string,source?:Source): boolean {
        const job=this.job(device.workspaceId,orderId);
        if(!job || (job.targetDeviceId??job.deviceId)!==device.id || (source!==undefined&&job.source!==source))return false;
        if(!this.attempts(job.id).some(a=>a.id===operationId))return false;
        return job.mode!=='deferred' || (!!job.releaseKey&&!this.deviceBlock(job,false,true));
    }
    private deviceBlock(job: Job, requireProtocol = true, receiptOnly = false): string | null {
        const current = this.db.prepare('SELECT location_id,ownership_started_at,print_protocol,deleted_at,lifecycle_state FROM devices WHERE id=? AND workspace_id=?').get(job.deviceId, job.workspaceId);
        if (!current || current.deleted_at !== null) return 'Order device is no longer available';
        const ownership = this.db.prepare('SELECT id FROM device_ownership_history WHERE device_id=? AND end_at IS NULL').get(job.deviceId);
        if (job.ownershipId !== (ownership ? Number(ownership.id) : null))
            return 'Device ownership has changed since this order';
        if (current.location_id !== job.locationId) return 'Device has moved since this order';
        if (!receiptOnly && current.lifecycle_state === 'disabled') return 'Order device is disabled';
        if (job.mode === 'deferred') {
            if(job.sourceOwnershipStartedAt!==Number(current.ownership_started_at))return 'Source device ownership has changed';
            if(!job.targetDeviceId)return 'Deferred printing requires customer release';
            const target=this.db.prepare('SELECT d.location_id,d.ownership_started_at,d.print_protocol,d.lifecycle_state,d.observation_source,s.enabled_printer,s.ownership_started_at settings_ownership,s.location_id settings_location FROM devices d LEFT JOIN device_print_settings s ON s.workspace_id=d.workspace_id AND s.device_id=d.id WHERE d.id=? AND d.workspace_id=? AND d.deleted_at IS NULL').get(job.targetDeviceId,job.workspaceId);
            if(!target)return 'Target printer is no longer available';
            const targetOwnership=this.db.prepare('SELECT id FROM device_ownership_history WHERE device_id=? AND end_at IS NULL').get(job.targetDeviceId);
            if(job.targetOwnershipId!==(targetOwnership?Number(targetOwnership.id):null)||job.targetOwnershipStartedAt!==Number(target.ownership_started_at)||target.location_id!==job.targetLocationId)return 'Target printer ownership has changed';
            if(receiptOnly)return null;
            if(target.enabled_printer!==1||target.settings_ownership!==target.ownership_started_at||target.settings_location!==target.location_id||target.lifecycle_state==='disabled')return 'Target printer is disabled or settings no longer match custody';
            if(target.observation_source!==job.source)return 'Target printer source does not match order';
            if(requireProtocol&&target.print_protocol!==1)return 'Target printer does not support the managed print protocol';
        } else if (requireProtocol && current.print_protocol !== 1) return 'Device does not support the managed print protocol';
        return null;
    }
    private deliverable(device: Pick<Device, 'workspaceId' | 'id'>, source: Source, a: PrintAttempt, job: Job): boolean {
        if (this.deviceBlock(job) || (job.targetDeviceId ?? job.deviceId) !== device.id || job.workspaceId !== device.workspaceId || job.source !== source || terminal(a.state))
            return false;
        // Querying an uncertain attempt is read-only and must continue during a refund hold.
        if (a.sentAt !== null)
            return true;
        const user = this.user(a.actorId);
        if (!user || user.mustChangePassword)
            return false;
        try {
            this.authorize({ ...user, workspaceId: job.workspaceId }, 'order.manage', job.locationId);
            if(job.targetLocationId)this.authorize({ ...user, workspaceId: job.workspaceId }, 'order.manage', job.targetLocationId);
            if(job.mode==='deferred')this.materialKeys(job);
        }
        catch {
            return false;
        }
        return this.confirmed(job) && (!this.refundHeld(job.workspaceId, job.orderId) || this.compensationByAttempt(a.id)!==null);
    }
    commands(device: Pick<Device, 'workspaceId' | 'id'>, source: Source, now = Date.now()): PrintEnvelope[] {
        const rows = this.db.prepare("SELECT j.payload FROM print_jobs j WHERE j.workspace_id=? AND COALESCE(json_extract(j.payload,'$.targetDeviceId'),json_extract(j.payload,'$.deviceId'))=? AND EXISTS (SELECT 1 FROM print_attempts a WHERE a.job_id=j.id AND json_extract(a.payload,'$.state') NOT IN ('succeeded','failed','cancelled')) ORDER BY j.rowid LIMIT 100").all(device.workspaceId, device.id);
        const pending = rows.flatMap(r => { const job = JSON.parse(String(r.payload)) as Job; return this.attempts(job.id).filter(a => !terminal(a.state)).map(a => ({ job, a })); });
        // One active operation per printer, including operations awaiting a lost result.
        const next = pending.find(x => x.a.sentAt !== null) ?? pending.find(x => this.deliverable(device, source, x.a, x.job));
        if (!next)
            return [];
        const { job, a } = next;
        if (!this.deliverable(device, source, a, job) || a.lastSentAt !== null && now - a.lastSentAt < 5000)
            return [];
        return [{ v: 1, type: a.sentAt === null ? 'print.execute' : 'print.query', id: a.id, jobId: job.id, orderId: job.orderId, copies: a.copies, expiresAt: now + 30000, ...(job.mode==='deferred'?{manifestPath:this.manifestPath(job,a)}:{}) }];
    }
    private manifestPath(job: Job,a: PrintAttempt) { return `/device-print/${encodeURIComponent(job.orderId)}/${encodeURIComponent(a.id)}/materials`; }
    forwarded(device: Pick<Device, 'workspaceId' | 'id'>, source: Source, input: PrintEnvelope, now = Date.now()): boolean {
        return this.tx(() => {
            const job = this.job(device.workspaceId, input.orderId);
            if (!job)
                return false;
            const a = this.attempts(job.id).find(x => x.id === input.id);
            if(a && job.mode==='deferred' && input.manifestPath!==this.manifestPath(job,a))return false;
            if(job.mode!=='deferred' && input.manifestPath!==undefined)return false;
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
        if (!this.acceptsReceipt(device,event.orderId,event.operationId,source))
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
            const compensation = this.compensationByAttempt(a.id);
            if (compensation) this.db.prepare('UPDATE print_compensations SET status=?,updated_at=? WHERE attempt_id=?').run(event.status === 'succeeded' ? 'succeeded' : 'failed', now, a.id);
        }
        else {
            a.state = 'running';
            a.sentAt ??= now;
        }
        this.saveAttempt(a);
    }
}
