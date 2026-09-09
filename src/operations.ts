import { createHash, randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { Permission } from './permissions.js';
import { can, allowedLocations } from './permissions.js';
import { MembershipStore } from './memberships.js';
import type { User } from './types.js';
import { RegistryError } from './devices/types.js';
export type OperationSource = 'device' | 'simulation';
export type AlertKind = 'offline' | 'printer' | 'camera' | 'paper' | 'upload';
export type TicketStatus = 'open' | 'assigned' | 'in_progress' | 'resolved' | 'closed';
type Scope = readonly string[] | null;
type Audit = (actor: User, action: string, target: string, outcome: string) => void;
interface Snapshot {
    workspaceId: string;
    locationId: string;
    locationName: string;
    deviceId: string;
    deviceName: string;
    source: OperationSource;
}
export interface OperationAlert extends Snapshot {
    id: string;
    kind: AlertKind;
    status: 'open' | 'acknowledged' | 'resolved';
    createdAt: number;
    updatedAt: number;
    resolvedAt?: number;
    acknowledgedBy?: string;
    silenceUntil: number;
    reason?: string;
}
export interface TicketEvent {
    actorId: string;
    action: string;
    reason: string;
    at: number;
}
export interface OperationTicket extends Snapshot {
    id: string;
    title: string;
    description: string;
    alertId?: string;
    status: TicketStatus;
    assigneeId?: string;
    createdAt: number;
    updatedAt: number;
    history: TicketEvent[];
    notes: TicketEvent[];
    attachments: AttachmentMetadata[];
}
export interface AttachmentMetadata {
    id: string;
    name: string;
    mime: string;
    size: number;
    createdAt: number;
}
export interface OperationSettings {
    locationId: string;
    delayMs: number;
    recoveryMs: number;
    escalateMs: number;
    repeatMs: number;
    silenceUntil: number;
}
export interface OperationFilter {
    id?: string;
    alertId?: string;
    locationId?: string;
    deviceId?: string;
    source?: string;
    status?: string;
    kind?: string;
}
export interface OperationNotification extends Omit<OperationAlert, 'kind'> {
    alertId: string;
    kind: 'opened' | 'escalated' | 'reminder';
    readAt: number | null;
}
interface DeviceRow {
    id: string;
    workspace_id: string;
    location_id: string;
    locationName: string;
    name: string;
    last_seen_at: number | null;
    components_seen_at: number | null;
    components_json: string;
    observation_source: OperationSource;
    availability: string;
    connection_state: string;
    lifecycle_state: string;
}
interface Condition {
    badSince: number | null;
    goodSince: number | null;
    lastAt: number;
}
const fail = (message: string, status = 422): never => { throw new RegistryError(status, message); };
const required = (value: unknown, name: string, max = 2000): string => typeof value === 'string' && value.trim() && value.length <= max ? value.trim() : fail(`Invalid ${name}`);
const numeric = (value: unknown, name: string, min = 0, max = 86400000): number => typeof value === 'number' && Number.isSafeInteger(value) && value >= min && value <= max ? value : fail(`Invalid ${name}`);
const decode = <T>(row: unknown): T | null => row ? JSON.parse((row as {
    payload: string;
}).payload) as T : null;
const scopeJson = (scope: Scope) => scope === null ? null : JSON.stringify(scope);
export class OperationsStore {
    constructor(private readonly db: DatabaseSync, private readonly authorize: (actor: User, permission: Permission, locationId?: string) => void, private readonly audit: Audit) { }
    private transaction<T>(fn: () => T): T { this.db.exec('BEGIN IMMEDIATE'); try {
        const result = fn();
        this.db.exec('COMMIT');
        return result;
    }
    catch (error) {
        this.db.exec('ROLLBACK');
        throw error;
    } }
    private save(table: 'operations_alerts' | 'operations_tickets', value: OperationAlert | OperationTicket) {
        if (table === 'operations_alerts')
            this.db.prepare('UPDATE operations_alerts SET status=?,payload=? WHERE id=?').run(value.status, JSON.stringify(value), value.id);
        else
            this.db.prepare('UPDATE operations_tickets SET payload=? WHERE id=?').run(JSON.stringify(value), value.id);
    }
    private device(ws: string, id: string, scope: Scope): DeviceRow | null {
        return this.db.prepare(`SELECT d.*,l.name AS locationName FROM devices d JOIN locations l ON l.id=d.location_id WHERE d.workspace_id=? AND d.id=? AND d.deleted_at IS NULL AND (? IS NULL OR d.location_id IN (SELECT value FROM json_each(?)))`).get(ws, id, scopeJson(scope), scopeJson(scope)) as unknown as DeviceRow ?? null;
    }
    private snapshot(d: DeviceRow): Snapshot { return { workspaceId: d.workspace_id, locationId: d.location_id, locationName: d.locationName, deviceId: d.id, deviceName: d.name, source: d.observation_source }; }
    observeRuntime(healthy: boolean, now = Date.now()): void {
        this.transaction(() => {
            const previous = this.db.prepare('SELECT * FROM operations_runtime WHERE id=1').get();
            const uninterrupted = healthy && previous?.healthy === 1 && now - Number(previous.seen_at) <= 5000 && now >= Number(previous.seen_at);
            this.db.prepare('INSERT INTO operations_runtime VALUES (1,?,?,?) ON CONFLICT(id) DO UPDATE SET healthy=excluded.healthy,seen_at=excluded.seen_at,since_at=excluded.since_at').run(healthy ? 1 : 0, now, uninterrupted ? Number(previous!.since_at) : now);
            if (!uninterrupted)
                this.db.exec('DELETE FROM operations_conditions');
        });
    }
    deviceStatus(ws: string, id: string, scope: Scope, now = Date.now()) {
        const d = this.device(ws, id, scope);
        if (!d)
            return fail('Device not found', 404);
        const runtime = this.db.prepare('SELECT * FROM operations_runtime WHERE id=1').get();
        const observing = runtime?.healthy === 1 && now >= Number(runtime.seen_at) && now - Number(runtime.seen_at) <= 5000;
        const connected = observing && d.connection_state === 'online' && d.last_seen_at !== null && d.last_seen_at >= Number(runtime!.since_at) && now >= d.last_seen_at && now - d.last_seen_at <= 30000;
        const offline = observing && d.last_seen_at !== null && now - Math.max(d.last_seen_at, Number(runtime!.since_at)) > 30000;
        const fresh = connected && d.components_seen_at !== null && d.components_seen_at >= Number(runtime!.since_at) && now >= d.components_seen_at && now - d.components_seen_at <= 30000;
        const raw = fresh ? JSON.parse(d.components_json) : {};
        const components: Record<string, string> = { printer: raw.printer ?? 'unknown', camera: raw.camera ?? 'unknown', paper: raw.paper ?? 'unknown', upload: raw.upload ?? 'unknown' };
        const fault = Object.values(components).some(v => v === 'fault' || v === 'empty');
        const allHealthy = components.printer === 'healthy' && components.camera === 'healthy' && components.upload === 'healthy' && components.paper === 'ready';
        const readiness: 'available' | 'busy' | 'blocked' | 'unknown' = d.lifecycle_state === 'disabled' || (d.lifecycle_state === 'delivered' && d.observation_source !== 'simulation') ? 'blocked' : !observing ? 'unknown' : offline || fault || d.availability === 'maintenance' ? 'blocked' : !allHealthy ? 'unknown' : d.availability === 'busy' ? 'busy' : d.availability === 'available' ? 'available' : 'unknown';
        return { connectivity: connected ? 'online' as const : offline ? 'offline' as const : 'unknown' as const, components, readiness, source: d.observation_source, observationAt: d.components_seen_at };
    }
    private config(ws: string, locationId: string): OperationSettings { return decode<OperationSettings>(this.db.prepare('SELECT payload FROM operations_settings WHERE workspace_id=? AND location_id=?').get(ws, locationId)) ?? { locationId, delayMs: 30000, recoveryMs: 10000, escalateMs: 900000, repeatMs: 300000, silenceUntil: 0 }; }
    settings(ws: string, scope: Scope): OperationSettings[] { return this.db.prepare('SELECT id FROM locations WHERE workspace_id=? AND deleted_at IS NULL AND (? IS NULL OR id IN (SELECT value FROM json_each(?)))').all(ws, scopeJson(scope), scopeJson(scope)).map(r => this.config(ws, String(r.id))); }
    configure(actor: User, input: Partial<OperationSettings> & {
        locationId: string;
    }, now = Date.now()): OperationSettings {
        return this.transaction(() => {
            this.authorize(actor, 'ticket.update', input.locationId);
            const c = this.config(actor.workspaceId, input.locationId);
            for (const key of ['delayMs', 'recoveryMs', 'escalateMs', 'repeatMs', 'silenceUntil'] as const)
                if (input[key] !== undefined)
                    c[key] = numeric(input[key], key, key === 'repeatMs' ? 60000 : key === 'delayMs' || key === 'recoveryMs' ? 1000 : 0, key === 'silenceUntil' ? now + 2592000000 : 86400000);
            this.db.prepare('INSERT INTO operations_settings VALUES (?,?,?) ON CONFLICT(workspace_id,location_id) DO UPDATE SET payload=excluded.payload').run(actor.workspaceId, input.locationId, JSON.stringify(c));
            this.audit(actor, 'operations.configured', input.locationId, 'succeeded');
            return c;
        });
    }
    evaluate(now = Date.now()): void {
        this.transaction(() => {
            const devices = this.db.prepare('SELECT d.*,l.name AS locationName FROM devices d JOIN locations l ON l.id=d.location_id WHERE d.deleted_at IS NULL').all() as unknown as DeviceRow[];
            for (const d of devices) {
                const status = this.deviceStatus(d.workspace_id, d.id, null, now), cfg = this.config(d.workspace_id, d.location_id);
                for (const kind of ['offline', 'printer', 'camera', 'paper', 'upload'] as const) {
                    const identity = JSON.stringify([d.workspace_id, d.location_id, d.id, d.observation_source, kind]);
                    const value = kind === 'offline' ? status.connectivity === 'offline' ? 'bad' : status.connectivity === 'online' ? 'good' : 'unknown' : status.components[kind] === 'fault' || status.components[kind] === 'empty' ? 'bad' : status.components[kind] === 'healthy' || status.components[kind] === 'ready' ? 'good' : 'unknown';
                    const c = decode<Condition>(this.db.prepare('SELECT payload FROM operations_conditions WHERE identity=?').get(identity)) ?? { badSince: null, goodSince: null, lastAt: now };
                    if (now < c.lastAt || now - c.lastAt > 5000) {
                        c.badSince = null;
                        c.goodSince = null;
                    }
                    c.lastAt = now;
                    c.badSince = value === 'bad' ? (c.badSince ?? now) : null;
                    c.goodSince = value === 'good' ? (c.goodSince ?? now) : null;
                    this.db.prepare('INSERT INTO operations_conditions VALUES (?,?) ON CONFLICT(identity) DO UPDATE SET payload=excluded.payload').run(identity, JSON.stringify(c));
                    let alert = decode<OperationAlert>(this.db.prepare("SELECT payload FROM operations_alerts WHERE identity=? AND status<>'resolved'").get(identity));
                    if (!alert && c.badSince !== null && now - c.badSince >= cfg.delayMs) {
                        alert = { ...this.snapshot(d), id: randomUUID(), kind, status: 'open', createdAt: now, updatedAt: now, silenceUntil: 0 };
                        this.db.prepare('INSERT INTO operations_alerts VALUES (?,?,?,?,?,?)').run(alert.id, alert.workspaceId, alert.locationId, identity, alert.status, JSON.stringify(alert));
                        this.systemAudit(alert, 'operations.alert.opened', now);
                    }
                    if (alert && c.goodSince !== null && now - c.goodSince >= cfg.recoveryMs) {
                        alert.status = 'resolved';
                        alert.resolvedAt = now;
                        alert.updatedAt = now;
                        this.save('operations_alerts', alert);
                        this.systemAudit(alert, 'operations.alert.recovered', now);
                    }
                    if (alert && alert.status !== 'resolved' && value !== 'unknown' && now >= Math.max(alert.silenceUntil, cfg.silenceUntil))
                        this.notify(alert, cfg, now);
                }
            }
        });
    }
    private systemAudit(alert: OperationAlert, action: string, now: number) { this.db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,\'system:operations\',?,?,\'succeeded\',?)').run(alert.workspaceId, action, alert.id, now); }
    private notify(alert: OperationAlert, cfg: OperationSettings, now: number) {
        // Unique outbox rows are the durable in-app delivery. A failed insertion rolls back evaluation and retries next tick.
        const insert = (kind: string, key: string) => { const id = randomUUID(); this.db.prepare('INSERT OR IGNORE INTO operations_notifications VALUES (?,?,?,?,?,?)').run(id, alert.id, alert.workspaceId, alert.locationId, `${alert.id}:${key}`, JSON.stringify({ ...alert, id, alertId: alert.id, kind, createdAt: now })); };
        insert('opened', 'opened');
        if (now - alert.createdAt >= cfg.escalateMs) {
            insert('escalated', 'escalated');
            const bucket = Math.floor((now - alert.createdAt - cfg.escalateMs) / cfg.repeatMs);
            if (bucket > 0)
                insert('reminder', `reminder:${Math.min(bucket, 100)}`);
        }
    }
    private list<T extends Snapshot>(table: string, ws: string, input: OperationFilter, scope: Scope): T[] {
        const keys = ['locationId', 'deviceId', 'source', 'status', 'kind', 'id', 'alertId'] as const;
        const filters = keys.map(key => `(? IS NULL OR json_extract(payload,'$.${key}')=?)`).join(' AND ');
        const values = keys.flatMap(key => [input[key] || null, input[key] || null]);
        const rows = this.db.prepare(`SELECT payload FROM ${table} WHERE workspace_id=? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?))) AND ${filters} ORDER BY rowid DESC LIMIT 1000`).all(ws, scopeJson(scope), scopeJson(scope), ...values);
        return rows.map(r => decode<T>(r)!);
    }
    alerts(ws: string, input: OperationFilter = {}, scope: Scope = null): OperationAlert[] { return this.list('operations_alerts', ws, input, scope); }
    tickets(ws: string, input: OperationFilter = {}, scope: Scope = null): OperationTicket[] { return this.list('operations_tickets', ws, input, scope); }
    ticket(ws: string, id: string, scope: Scope): OperationTicket | null {
        const t = decode<OperationTicket>(this.db.prepare('SELECT payload FROM operations_tickets WHERE workspace_id=? AND id=? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))').get(ws, id, scopeJson(scope), scopeJson(scope)));
        if (t)
            t.attachments = this.db.prepare('SELECT id,name,mime,length(body) AS size,created_at AS createdAt FROM operations_attachments WHERE ticket_id=? ORDER BY created_at').all(id) as unknown as AttachmentMetadata[];
        return t;
    }
    createTicket(actor: User, input: {
        deviceId: string;
        title: string;
        description: string;
        source: OperationSource;
        alertId?: string;
    }, now = Date.now()): OperationTicket {
        return this.transaction(() => {
            const d = this.device(actor.workspaceId, input.deviceId, null);
            if (!d)
                fail('Device not found', 404);
            let snap = this.snapshot(d!);
            if (input.alertId) {
                const a = decode<OperationAlert>(this.db.prepare('SELECT payload FROM operations_alerts WHERE id=? AND workspace_id=?').get(input.alertId, actor.workspaceId));
                if (!a || a.deviceId !== input.deviceId)
                    fail('Alert not found', 404);
                snap = a!;
            }
            this.authorize(actor, 'ticket.create', snap.locationId);
            if (input.source !== 'device' && input.source !== 'simulation')
                fail('Explicit source required');
            if (input.source !== snap.source)
                fail('Source does not match evidence');
            const t: OperationTicket = { ...snap, id: randomUUID(), title: required(input.title, 'title', 200), description: required(input.description, 'description'), alertId: input.alertId, status: 'open', createdAt: now, updatedAt: now, history: [{ actorId: actor.id, action: 'created', reason: input.description, at: now }], notes: [], attachments: [] };
            this.db.prepare('INSERT INTO operations_tickets VALUES (?,?,?,?)').run(t.id, t.workspaceId, t.locationId, JSON.stringify(t));
            this.audit(actor, 'ticket.created', t.id, 'succeeded');
            return t;
        });
    }
    private mutateTicket(actor: User, id: string, permission: Permission, action: string, reason: string, now: number, fn: (t: OperationTicket) => void): OperationTicket {
        return this.transaction(() => { const t = this.ticket(actor.workspaceId, id, null); if (!t)
            fail('Ticket not found', 404); this.authorize(actor, permission, t!.locationId); reason = required(reason, 'reason'); fn(t!); t!.updatedAt = now; t!.history.push({ actorId: actor.id, action, reason, at: now }); this.save('operations_tickets', t!); this.audit(actor, `ticket.${action}`, id, 'succeeded'); return t!; });
    }
    private eligible(ws: string, userId: string, locationId: string): boolean { return can(new MembershipStore(this.db, this.audit).grants(userId, ws), 'ticket.update', { workspaceId: ws, locationId }); }
    eligibleAssignees(actor: User, ticketId: string): {
        id: string;
        email: string;
    }[] { return this.transaction(() => { const t = this.ticket(actor.workspaceId, ticketId, null); if (!t)
        fail('Ticket not found', 404); this.authorize(actor, 'ticket.assign', t!.locationId); return (this.db.prepare("SELECT u.id,u.email FROM users u JOIN memberships m ON m.user_id=u.id WHERE m.workspace_id=? AND m.status='active' ORDER BY u.email").all(actor.workspaceId) as unknown as {
        id: string;
        email: string;
    }[]).filter(u => this.eligible(actor.workspaceId, u.id, t!.locationId)); }); }
    assign(actor: User, id: string, userId: string, reason: string, now = Date.now()) { return this.mutateTicket(actor, id, 'ticket.assign', 'assigned', reason, now, t => { if (!['open', 'assigned', 'in_progress'].includes(t.status))
        fail('Ticket cannot be assigned'); if (!this.eligible(t.workspaceId, userId, t.locationId))
        fail('Assignee is not eligible'); t.assigneeId = userId; if (t.status === 'open')
        t.status = 'assigned'; }); }
    transition(actor: User, id: string, state: TicketStatus | 'reopen', reason: string, now = Date.now()) {
        return this.mutateTicket(actor, id, 'ticket.update', state, reason, now, t => {
            if (state === 'reopen') {
                if (t.status !== 'resolved' && t.status !== 'closed')
                    fail('Invalid transition');
                t.status = 'open';
                delete t.assigneeId;
                return;
            }
            const next: Record<TicketStatus, string> = { open: 'assigned', assigned: 'in_progress', in_progress: 'resolved', resolved: 'closed', closed: '' };
            if (next[t.status] !== state || state === 'assigned')
                fail('Invalid transition');
            if ((state === 'in_progress' || state === 'resolved') && (!t.assigneeId || !this.eligible(t.workspaceId, t.assigneeId, t.locationId)))
                fail('Assignee is not eligible');
            t.status = state;
        });
    }
    addNote(actor: User, id: string, text: string, now = Date.now()) { return this.mutateTicket(actor, id, 'ticket.update', 'noted', text, now, t => { t.notes.push({ actorId: actor.id, action: 'note', reason: required(text, 'note'), at: now }); }); }
    private mutateAlert(actor: User, id: string, action: string, fn: (a: OperationAlert) => void, now: number) { return this.transaction(() => { const a = decode<OperationAlert>(this.db.prepare('SELECT payload FROM operations_alerts WHERE workspace_id=? AND id=?').get(actor.workspaceId, id)); if (!a)
        fail('Alert not found', 404); this.authorize(actor, 'ticket.update', a!.locationId); if (a!.status === 'resolved')
        fail('Alert already resolved'); fn(a!); a!.updatedAt = now; this.save('operations_alerts', a!); this.audit(actor, `operations.alert.${action}`, id, 'succeeded'); return a!; }); }
    acknowledge(actor: User, id: string, now = Date.now()) { return this.mutateAlert(actor, id, 'acknowledged', a => { a.status = 'acknowledged'; a.acknowledgedBy = actor.id; }, now); }
    silence(actor: User, id: string, until: number, reason: string, now = Date.now()) { return this.mutateAlert(actor, id, 'silenced', a => { a.silenceUntil = numeric(until, 'silence until', now, now + 2592000000); a.reason = required(reason, 'reason'); }, now); }
    notifications(actor: User, scope: Scope) {
        const fresh = allowedLocations(new MembershipStore(this.db, this.audit).grants(actor.id, actor.workspaceId), 'ticket.read', actor.workspaceId);
        const effective = scope === null ? fresh : fresh === null ? scope : scope.filter(id => fresh.includes(id));
        return this.db.prepare(`SELECT n.payload,r.read_at AS readAt FROM operations_notifications n LEFT JOIN operations_notification_reads r ON r.notification_id=n.id AND r.user_id=? WHERE n.workspace_id=? AND (? IS NULL OR n.location_id IN (SELECT value FROM json_each(?))) ORDER BY n.rowid DESC LIMIT 500`).all(actor.id, actor.workspaceId, scopeJson(effective), scopeJson(effective)).map(r => ({ ...decode<OperationNotification>(r)!, readAt: r.readAt as number | null }));
    }
    notificationPage(actor: User, scope: Scope, page=1) {
        if(!Number.isSafeInteger(page)||page<1||page>100000)fail('Invalid notification page');
        const fresh=allowedLocations(new MembershipStore(this.db,this.audit).grants(actor.id,actor.workspaceId),'ticket.read',actor.workspaceId);
        const effective=scope===null?fresh:fresh===null?scope:scope.filter(id=>fresh.includes(id));
        const from=`FROM operations_notifications n LEFT JOIN operations_notification_reads r ON r.notification_id=n.id AND r.user_id=? WHERE n.workspace_id=? AND (? IS NULL OR n.location_id IN (SELECT value FROM json_each(?)))`;
        const args=[actor.id,actor.workspaceId,scopeJson(effective),scopeJson(effective)];
        const totals=this.db.prepare(`SELECT COUNT(*) total,COALESCE(SUM(r.read_at IS NULL),0) unread ${from}`).get(...args)!;
        const rows=this.db.prepare(`SELECT n.payload,r.read_at AS readAt ${from} ORDER BY n.rowid DESC LIMIT 100 OFFSET ?`).all(...args,(page-1)*100).map(r=>({...decode<OperationNotification>(r)!,readAt:r.readAt as number|null}));
        return {rows,total:Number(totals.total),unread:Number(totals.unread),page,pages:Math.max(1,Math.ceil(Number(totals.total)/100))};
    }
    readNotification(actor: User, id: string, now = Date.now()): void { this.transaction(() => { const row = this.db.prepare('SELECT location_id FROM operations_notifications WHERE id=? AND workspace_id=?').get(id, actor.workspaceId); if (!row)
        fail('Notification not found', 404); this.authorize(actor, 'ticket.read', String(row!.location_id)); this.db.prepare('INSERT OR IGNORE INTO operations_notification_reads VALUES (?,?,?)').run(id, actor.id, now); }); }
    addAttachment(actor: User, id: string, input: {
        name: string;
        body: Uint8Array;
    }, now = Date.now()): AttachmentMetadata {
        return this.transaction(() => {
            const t = this.ticket(actor.workspaceId, id, null);
            if (!t)
                fail('Ticket not found', 404);
            this.authorize(actor, 'ticket.update', t!.locationId);
            const name = required(input.name, 'filename', 200).replace(/[\\/\r\n\x00-\x1f]/g, '_');
            const body = Buffer.from(input.body);
            if (!body.length || body.length > 2097152)
                fail('Invalid attachment size');
            const mime = body.subarray(0, 8).equals(Buffer.from([137, 80, 78, 71, 13, 10, 26, 10])) ? 'image/png' : body[0] === 255 && body[1] === 216 && body[2] === 255 ? 'image/jpeg' : body.subarray(0, 5).toString() === '%PDF-' ? 'application/pdf' : fail('Unsupported attachment type');
            const digest = createHash('sha256').update(body).digest('hex');
            const existing = this.db.prepare('SELECT id,name,mime,length(body) AS size,created_at AS createdAt FROM operations_attachments WHERE ticket_id=? AND digest=?').get(id, digest);
            if (existing)
                return existing as unknown as AttachmentMetadata;
            if (t!.attachments.length >= 10 || t!.attachments.reduce((n, a) => n + a.size, 0) + body.length > 20971520)
                fail('Attachment limit exceeded');
            const a = { id: randomUUID(), name, mime, size: body.length, createdAt: now };
            this.db.prepare('INSERT INTO operations_attachments VALUES (?,?,?,?,?,?,?)').run(a.id, id, name, mime, digest, body, now);
            this.audit(actor, 'ticket.attachment.added', id, 'succeeded');
            return a;
        });
    }
    attachment(ws: string, id: string, scope: Scope): (AttachmentMetadata & {
        body: Uint8Array;
        ticketId: string;
    }) | null {
        const row = this.db.prepare(`SELECT a.id,a.name,a.mime,length(a.body) AS size,a.created_at AS createdAt,a.body,a.ticket_id AS ticketId FROM operations_attachments a JOIN operations_tickets t ON t.id=a.ticket_id WHERE a.id=? AND t.workspace_id=? AND (? IS NULL OR t.location_id IN (SELECT value FROM json_each(?)))`).get(id, ws, scopeJson(scope), scopeJson(scope));
        return row as unknown as AttachmentMetadata & {
            body: Uint8Array;
            ticketId: string;
        } ?? null;
    }
}
