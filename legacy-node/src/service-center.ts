import { createHash, randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { User } from './types.js';
import type { Permission } from './permissions.js';
import type { SuppliesStore, SupplySource } from './supplies.js';
import type { OperationsStore, OperationTicket } from './operations.js';
import { RegistryError } from './devices/types.js';
export type ServiceSource = SupplySource;
export interface ServiceSnapshot {
    workspaceId: string;
    locationId: string;
    locationName: string;
    deviceId?: string;
    deviceName?: string;
    deviceSerial?: string;
    model: string;
    custodyId: string;
    ownershipStartedAt: number;
}
export interface ServiceWarranty extends ServiceSnapshot {
    id: string;
    source: ServiceSource;
    startDate: string;
    endDate: string;
    contactName: string;
    contactEmail: string;
    contactPhone: string;
    notes: string;
    revision: number;
    actorId: string;
    reason: string;
    createdAt: number;
}
export type ProcurementStatus = 'submitted' | 'confirmed' | 'shipped' | 'received' | 'rejected' | 'cancelled';
export interface ServiceHistory {
    action: string;
    status: ProcurementStatus;
    actorId: string;
    at: number;
    reason: string;
    reference?: string;
}
export interface ServiceTicket {
    id: string;
    title: string;
    status: string;
    url: string;
}
export interface ServiceTicketLink {
    id: string;
    ticketId: string;
    title?: string;
    status?: string;
    url: string;
    createdAt: number;
    warrantyRevision?: number;
}
export interface ProcurementRequest extends ServiceSnapshot {
    id: string;
    source: ServiceSource;
    paper: number;
    ribbon: number;
    reason: string;
    requestKey: string;
    status: ProcurementStatus;
    revision: number;
    createdAt: number;
    updatedAt: number;
    history: ServiceHistory[];
    ticketLinks?: ServiceTicketLink[];
    ticketCandidates?: ServiceTicket[];
    canManage?: boolean;
    canReceive?: boolean;
}
export interface ServiceDeviceCard extends ServiceSnapshot {
    current: boolean;
    warranty: ServiceWarranty | null;
    warrantyStatus: 'unknown' | 'upcoming' | 'active' | 'expired';
    canManage: boolean;
}
export interface ServiceFilter {
    custodyId?: string;
    source: ServiceSource;
    deviceId?: string;
    locationId?: string;
    page: number;
}
export interface ServiceCenterReport {
    filters: ServiceFilter;
    updatedAt: number;
    locations: {
        id: string;
        name: string;
    }[];
    devices: ServiceDeviceCard[];
    deviceTotal: number;
    requests: ProcurementRequest[];
    total: number;
    pageSize: 50;
}
export interface ServiceCenterDevice extends ServiceCenterReport {
    device: ServiceDeviceCard;
    warrantyHistory: ServiceWarranty[];
    warrantyTotal: number;
    tickets?: ServiceTicket[];
    ticketLinks?: ServiceTicketLink[];
}
type Scope = readonly string[] | null;
type Options = {
    scope: (actor: User, permission: Permission) => Scope;
    authorize: (actor: User, permission: Permission, locationId?: string) => void;
    audit: (actor: User, action: string, target: string, outcome: string) => void;
    supplies: SuppliesStore;
    operations: OperationsStore;
};
interface LinkRecord {
    id: string;
    ticketId: string;
    createdAt: number;
    warrantyRevision?: number;
    actorId: string;
    reason: string;
    snapshot: ServiceSnapshot;
}
const fail = (message: string, status = 422): never => { throw new RegistryError(status, message); };
const text = (v: unknown, name: string, max = 256) => typeof v === 'string' && v.trim() && v.length <= max ? v.trim() : fail(`Invalid ${name}`);
const optional = (v: unknown, name: string, max = 256) => v === undefined || v === '' ? '' : typeof v === 'string' && v.length <= max ? v.trim() : fail(`Invalid ${name}`);
const integer = (v: unknown, name: string, min = 0, max = 1000000) => typeof v === 'number' && Number.isSafeInteger(v) && v >= min && v <= max ? v : fail(`Invalid ${name}`);
const source = (v: unknown): ServiceSource => v === 'device' || v === 'simulation' ? v : fail('Invalid source');
const model = (v: unknown) => typeof v === 'string' && ['Classic', 'Mirror', '360 Studio', 'Mini'].includes(v) ? v : fail('Invalid model');
const parse = <T>(row: Record<string, unknown>) => JSON.parse(String(row.payload)) as T;
const calendar = (v: unknown) => { const s = text(v, 'calendar date', 10), n = Date.parse(s + 'T00:00:00Z'); if (!/^\d{4}-\d{2}-\d{2}$/.test(s) || !Number.isFinite(n) || new Date(n).toISOString().slice(0, 10) !== s)
    fail('Invalid calendar date'); return s; };
export class ServiceCenterStore {
    constructor(private readonly db: DatabaseSync, private readonly options: Options) { }
    private tx<T>(fn: () => T): T { this.db.exec('BEGIN IMMEDIATE'); try {
        const result = fn();
        this.db.exec('COMMIT');
        return result;
    }
    catch (e) {
        this.db.exec('ROLLBACK');
        throw e;
    } }
    private permits(actor: User, p: Permission, loc: string): boolean { const scope = this.options.scope(actor, p); return scope === null || scope.includes(loc); }
    private authorize(actor: User, p: Permission, loc: string) { if (!this.permits(actor, p, loc))
        fail('Permission required', 403); this.options.authorize(actor, p, loc); }
    private idempotent<T>(actor: User, key: string, operation: string, data: unknown, fn: () => T): T { const fingerprint = createHash('sha256').update(JSON.stringify({ actorId: actor.id, operation, data })).digest('hex'), existing = this.db.prepare('SELECT fingerprint,result FROM service_idempotency WHERE workspace_id=? AND request_key=?').get(actor.workspaceId, key); if (existing) {
        if (existing.fingerprint !== fingerprint)
            fail('Conflicting request key', 409);
        return JSON.parse(String(existing.result)) as T;
    } const result = fn(); this.db.prepare('INSERT INTO service_idempotency VALUES (?,?,?,?)').run(actor.workspaceId, key, fingerprint, JSON.stringify(result)); return result; }
    private current(actor: User, id: string): ServiceSnapshot { const d = this.db.prepare('SELECT d.*,l.name location_name,h.id ownership_id,h.start_at ownership_start FROM devices d JOIN locations l ON l.workspace_id=d.workspace_id AND l.id=d.location_id LEFT JOIN device_ownership_history h ON h.device_id=d.id AND h.end_at IS NULL WHERE d.id=? AND d.workspace_id=? AND d.deleted_at IS NULL').get(id, actor.workspaceId); if (!d)
        fail('Device not found', 404); return { workspaceId: actor.workspaceId, locationId: String(d!.location_id), locationName: String(d!.location_name), deviceId: id, deviceName: String(d!.name), deviceSerial: String(d!.serial), model: String(d!.model), custodyId: d!.ownership_id === null ? `legacy:${Number(d!.ownership_started_at)}` : String(d!.ownership_id), ownershipStartedAt: Math.max(Number(d!.created_at), Number(d!.ownership_started_at), Number(d!.ownership_start ?? 0)) }; }
    private location(actor: User, id: string) { const row = this.db.prepare('SELECT id,name FROM locations WHERE workspace_id=? AND id=?').get(actor.workspaceId, id); if (!row)
        fail('Location not found', 404); return { id: String(row!.id), name: String(row!.name) }; }
    private warranty(s: ServiceSnapshot, src: ServiceSource): ServiceWarranty | null { const row = this.db.prepare('SELECT payload FROM service_warranties WHERE workspace_id=? AND device_id=? AND custody_id=? AND source=? ORDER BY revision DESC LIMIT 1').get(s.workspaceId, s.deviceId!, s.custodyId, src); return row ? parse<ServiceWarranty>(row) : null; }
    private card(actor: User, s: ServiceSnapshot, current: boolean, src: ServiceSource, now: number): ServiceDeviceCard { const warranty = this.warranty(s, src), today = new Date(now).toISOString().slice(0, 10); return { ...s, current, warranty, warrantyStatus: !warranty ? 'unknown' : today < warranty.startDate ? 'upcoming' : today > warranty.endDate ? 'expired' : 'active', canManage: current && this.permits(actor, 'service.manage', s.locationId) }; }
    private filters(input: Record<string, unknown>): ServiceFilter { const src = source(input.source ?? 'device'), deviceId = optional(input.deviceId, 'device'), locationId = optional(input.locationId, 'location'), custodyId=optional(input.custodyId,'custody'); const raw = input.page ?? 1, page = typeof raw === 'string' && /^[1-9]\d{0,5}$/.test(raw) ? Number(raw) : integer(raw, 'page', 1, 1000000); return { source: src, ...custodyId?{custodyId}:{}, ...deviceId ? { deviceId } : {}, ...locationId ? { locationId } : {}, page }; }
    private historical(actor: User, f: ServiceFilter): ServiceSnapshot[] { const rows = this.db.prepare("SELECT payload FROM service_warranties WHERE workspace_id=? AND source=? UNION ALL SELECT payload FROM service_requests WHERE workspace_id=? AND source=? AND device_id IS NOT NULL UNION ALL SELECT json_extract(payload,'$.snapshot') payload FROM service_ticket_links WHERE workspace_id=? AND source=? AND target_kind='device'").all(actor.workspaceId, f.source, actor.workspaceId, f.source,actor.workspaceId,f.source); return rows.map(row => parse<ServiceSnapshot>(row)).filter(s => this.permits(actor, 'service.read', s.locationId) && (!f.locationId || s.locationId === f.locationId) && (!f.deviceId || s.deviceId === f.deviceId) && (!f.custodyId || s.custodyId === f.custodyId)).map(s => ({ workspaceId: s.workspaceId, locationId: s.locationId, locationName: s.locationName, deviceId: s.deviceId, deviceName: s.deviceName, deviceSerial: s.deviceSerial, model: s.model, custodyId: s.custodyId, ownershipStartedAt: s.ownershipStartedAt })); }
    report(actor: User, input: Record<string, unknown> = {}, now = Date.now()): ServiceCenterReport { const filters = this.filters(input), scope = this.options.scope(actor, 'service.read'); if (scope !== null && !scope.length)
        fail('Permission required', 403); const locations = (this.db.prepare('SELECT id,name FROM locations WHERE workspace_id=? ORDER BY name,id').all(actor.workspaceId) as unknown as {
        id: string;
        name: string;
    }[]).filter(l => scope === null || scope.includes(l.id)); if (filters.locationId && !locations.some(l => l.id === filters.locationId))
        fail('Location not found', 404); const devices = new Map<string, ServiceDeviceCard>(); for (const s of this.historical(actor, filters))
        devices.set(s.deviceId!+':'+s.custodyId, this.card(actor, s, false, filters.source, now)); for (const d of this.db.prepare('SELECT id FROM devices WHERE workspace_id=? AND deleted_at IS NULL ORDER BY name,id').all(actor.workspaceId)) {
        const s = this.current(actor, String(d.id));
        if (this.permits(actor, 'service.read', s.locationId) && (!filters.locationId || s.locationId === filters.locationId) && (!filters.deviceId || s.deviceId === filters.deviceId) && (!filters.custodyId||s.custodyId===filters.custodyId))
            devices.set(s.deviceId!+':'+s.custodyId, this.card(actor, s, true, filters.source, now));
    } if (filters.deviceId && ![...devices.values()].some(d=>d.deviceId===filters.deviceId))
        fail('Device not found', 404); const requests = this.db.prepare('SELECT payload FROM service_requests WHERE workspace_id=? AND source=? ORDER BY rowid DESC').all(actor.workspaceId, filters.source).map(r => parse<ProcurementRequest>(r)).filter(r => this.permits(actor, 'service.read', r.locationId) && (!filters.locationId || r.locationId === filters.locationId) && (!filters.deviceId || r.deviceId === filters.deviceId) && (!filters.custodyId||r.custodyId===filters.custodyId)); const offset = (filters.page - 1) * 50; return { filters, updatedAt: now, locations, devices: [...devices.values()].slice(offset, offset + 50), deviceTotal: devices.size, requests: requests.slice(offset, offset + 50).map(r => this.decorateRequest(actor, r)), total: requests.length, pageSize: 50 }; }
    device(actor: User, id: string, input: Record<string, unknown> = {}, now = Date.now()): ServiceCenterDevice { text(id, 'device'); const report = this.report(actor, { ...input, deviceId: id }, now); const f = report.filters; let snapshot: ServiceSnapshot, current = false; try {
        snapshot = this.current(actor, id);
        current = this.permits(actor, 'service.read', snapshot.locationId) && (!f.locationId || snapshot.locationId === f.locationId) && (!f.custodyId||snapshot.custodyId===f.custodyId);
    }
    catch (e) {
        if (!(e instanceof RegistryError) || e.status !== 404)
            throw e;
    } if (!current)
        snapshot = this.historical(actor, f).at(-1) ?? fail('Device not found', 404); const device = this.card(actor, snapshot!, current, f.source, now); const allWarranties = this.db.prepare('SELECT payload FROM service_warranties WHERE workspace_id=? AND device_id=? AND source=? ORDER BY rowid DESC').all(actor.workspaceId, id, f.source).map(r => parse<ServiceWarranty>(r)).filter(w => this.permits(actor, 'service.read', w.locationId) && (!f.locationId || w.locationId === f.locationId) && (!f.custodyId||w.custodyId===f.custodyId)); const warrantyHistory = allWarranties.slice((f.page - 1) * 50, f.page * 50); const result: ServiceCenterDevice = { ...report, device, warrantyHistory, warrantyTotal: allWarranties.length }; if (this.permits(actor, 'ticket.read', snapshot!.locationId)) {
        result.tickets = this.candidates(actor, snapshot!, f.source);
        result.ticketLinks = this.links(actor, 'device', id, snapshot!, f.source);
    } return result; }
    saveWarranty(actor: User, input: Record<string, unknown>, now = Date.now()): ServiceWarranty { return this.tx(() => { const snapshot = this.current(actor, text(input.deviceId, 'device')); this.authorize(actor, 'service.manage', snapshot.locationId); if(text(input.expectedCustodyId,'expected custody')!==snapshot.custodyId)fail('Stale device custody',409); const src = source(input.source), startDate = calendar(input.startDate), endDate = calendar(input.endDate); if (startDate > endDate)
        fail('Invalid warranty calendar range'); const contactName = optional(input.contactName, 'contact name', 200), contactEmail = optional(input.contactEmail, 'contact email', 254), contactPhone = optional(input.contactPhone, 'contact phone', 80), notes = optional(input.notes, 'notes', 2000), reason = text(input.reason, 'reason', 1000), expectedRevision = integer(input.expectedRevision, 'revision', 0, 1000000), key = text(input.requestKey, 'request key', 128); if (contactEmail && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(contactEmail))
        fail('Invalid contact email'); const data = { deviceId: snapshot.deviceId, custodyId: snapshot.custodyId, locationId: snapshot.locationId, src, startDate, endDate, contactName, contactEmail, contactPhone, notes, reason, expectedRevision }; return this.idempotent(actor, key, 'warranty', data, () => { const old = this.warranty(snapshot, src); if ((old?.revision ?? 0) !== expectedRevision)
        fail('Stale warranty revision', 409); const w: ServiceWarranty = { ...snapshot, id: randomUUID(), source: src, startDate, endDate, contactName, contactEmail, contactPhone, notes, reason, revision: expectedRevision + 1, actorId: actor.id, createdAt: now }; this.db.prepare('INSERT INTO service_warranties VALUES (?,?,?,?,?,?,?,?)').run(w.id, w.workspaceId, w.locationId, w.deviceId!, w.custodyId, w.source, w.revision, JSON.stringify(w)); this.options.audit(actor, 'service.warranty.saved', w.id, 'succeeded'); return w; }); }); }
    createRequest(actor: User, input: Record<string, unknown>, now = Date.now()): ProcurementRequest { return this.tx(() => { const locationId = text(input.locationId, 'location'), location = this.location(actor, locationId); this.authorize(actor, 'service.manage', locationId); const src = source(input.source), m = model(input.model), paper = integer(input.paper, 'paper quantity'), ribbon = integer(input.ribbon, 'ribbon quantity'), reason = text(input.reason, 'reason', 1000), deviceId = optional(input.deviceId, 'device'), key = text(input.requestKey, 'request key', 128); if (!paper && !ribbon)
        fail('At least one quantity must be positive'); const expectedCustodyId=deviceId?text(input.expectedCustodyId,'expected custody'):undefined; const data = { locationId, src, model: m, paper, ribbon, reason, deviceId,expectedCustodyId }; return this.idempotent(actor, key, 'create', data, () => { const snapshot: ServiceSnapshot = deviceId ? this.current(actor, deviceId) : { workspaceId: actor.workspaceId, locationId, locationName: location.name, model: m, custodyId: 'none', ownershipStartedAt: 0 }; if(deviceId&&snapshot.custodyId!==expectedCustodyId)fail('Stale device custody',409); if (snapshot.locationId !== locationId || snapshot.model !== m)
        fail('Device does not match location and model', 409); const r: ProcurementRequest = { ...snapshot, id: randomUUID(), source: src, paper, ribbon, reason, requestKey: key, status: 'submitted', revision: 1, createdAt: now, updatedAt: now, history: [{ action: 'create', status: 'submitted', actorId: actor.id, at: now, reason }] }; this.db.prepare('INSERT INTO service_requests VALUES (?,?,?,?,?,?,?,?)').run(r.id, r.workspaceId, r.locationId, r.deviceId ?? null, r.source, r.status, r.revision, JSON.stringify(r)); this.options.audit(actor, 'service.request.created', r.id, 'succeeded'); return r; }); }); }
    private request(actor: User, id: string): ProcurementRequest { const row = this.db.prepare('SELECT payload FROM service_requests WHERE workspace_id=? AND id=?').get(actor.workspaceId, id); if (!row)
        fail('Request not found', 404); return parse<ProcurementRequest>(row!); }
    transition(actor: User, id: string, input: Record<string, unknown>, now = Date.now()): ProcurementRequest { return this.tx(() => { const old = this.request(actor, text(id, 'request')); this.authorize(actor, 'service.manage', old.locationId); if (input.source !== undefined && source(input.source) !== old.source)
        fail('Request source mismatch', 409); const action = text(input.action, 'action'), expectedRevision = integer(input.expectedRevision, 'revision', 1, 1000000), key = text(input.requestKey, 'request key', 128), reason = text(input.reason, 'reason', 1000), reference = optional(input.reference, 'reference', 256); if (!['confirm', 'reject', 'ship', 'receive', 'cancel'].includes(action))
        fail('Invalid transition action'); if ((action === 'ship' || action === 'receive') && !reference)
        fail('Shipping or receipt reference required'); let paper: number | undefined, ribbon: number | undefined; if (action === 'receive') {
        this.authorize(actor, 'supplies.manage', old.locationId);
        paper = integer(input.paper, 'paper receipt quantity');
        ribbon = integer(input.ribbon, 'ribbon receipt quantity');
        if (paper !== old.paper || ribbon !== old.ribbon)
            fail('Receipt quantities must match the full request');
    } return this.idempotent(actor, key, 'transition', { id, action, expectedRevision, reason, reference, paper, ribbon }, () => { if (old.revision !== expectedRevision)
        fail('Stale request revision', 409); const graph: Record<ProcurementStatus, Record<string, ProcurementStatus>> = { submitted: { confirm: 'confirmed', reject: 'rejected', cancel: 'cancelled' }, confirmed: { ship: 'shipped', cancel: 'cancelled' }, shipped: { receive: 'received', cancel: 'cancelled' }, received: {}, rejected: {}, cancelled: {} }; const status = graph[old.status][action]; if (!status)
        fail('Invalid request status transition', 409); if (old.history.length >= 20)
        fail('Status history limit exceeded', 409); if (action === 'receive')
        this.options.supplies.receiveInTransaction(actor, { locationId: old.locationId, model: old.model, source: old.source, paper: paper!, ribbon: ribbon!, requestId: old.id, reference, reason }, now); const r: ProcurementRequest = { ...old, status, revision: old.revision + 1, updatedAt: now, history: [...old.history, { action, status, actorId: actor.id, at: now, reason, ...reference ? { reference } : {} }] }; this.db.prepare('UPDATE service_requests SET status=?,revision=?,payload=? WHERE id=?').run(r.status, r.revision, JSON.stringify(r), r.id); this.options.audit(actor, 'service.request.' + action, r.id, 'succeeded'); return r; }); }); }
    private ticketMatches(ticket: OperationTicket, s: ServiceSnapshot, src: ServiceSource): boolean { if (ticket.workspaceId !== s.workspaceId || ticket.locationId !== s.locationId || ticket.source !== src)
        return false; if (!s.deviceId)
        return true; if (ticket.deviceId !== s.deviceId || ticket.createdAt < s.ownershipStartedAt)
        return false; const h = s.custodyId.startsWith('legacy:') ? this.db.prepare('SELECT end_at FROM device_ownership_history WHERE device_id=? AND workspace_id=? AND location_id=? AND start_at=? ORDER BY id LIMIT 1').get(s.deviceId, s.workspaceId, s.locationId, s.ownershipStartedAt) : this.db.prepare('SELECT end_at FROM device_ownership_history WHERE id=? AND device_id=?').get(s.custodyId, s.deviceId); return !h?.end_at || ticket.createdAt < Number(h.end_at); }
    private candidates(actor: User, s: ServiceSnapshot, src: ServiceSource): ServiceTicket[] { if (!this.permits(actor, 'ticket.read', s.locationId))
        return []; return this.options.operations.tickets(actor.workspaceId, { locationId: s.locationId, deviceId: s.deviceId, source: src }, [s.locationId]).filter(t => this.ticketMatches(t, s, src)).map(t => ({ id: t.id, title: t.title, status: t.status, url: '/operations/tickets/' + encodeURIComponent(t.id) })); }
    private links(actor: User, kind: 'device' | 'request', id: string, s: ServiceSnapshot, src: ServiceSource): ServiceTicketLink[] { if (!this.permits(actor, 'ticket.read', s.locationId))
        return []; const links = this.db.prepare('SELECT payload FROM service_ticket_links WHERE workspace_id=? AND target_kind=? AND target_id=? AND custody_id=? AND source=? ORDER BY rowid DESC').all(actor.workspaceId, kind, id, s.custodyId, src).map(r => parse<LinkRecord>(r)); return links.flatMap(link => { const ticket = this.options.operations.ticket(actor.workspaceId, link.ticketId, [s.locationId]); if (!ticket || !this.ticketMatches(ticket, s, src))
        return []; return [{ id: link.id, ticketId: ticket.id, title: ticket!.title, status: ticket!.status, url: '/operations/tickets/' + encodeURIComponent(ticket.id), createdAt: link.createdAt, ...link.warrantyRevision === undefined ? {} : { warrantyRevision: link.warrantyRevision } }]; }); }
    private decorateRequest(actor: User, r: ProcurementRequest): ProcurementRequest { const result = { ...r, canManage: this.permits(actor, 'service.manage', r.locationId), canReceive: this.permits(actor, 'service.manage', r.locationId) && this.permits(actor, 'supplies.manage', r.locationId) }; if (this.permits(actor, 'ticket.read', r.locationId)) {
        result.ticketLinks = this.links(actor, 'request', r.id, r, r.source);
        result.ticketCandidates = this.candidates(actor, r, r.source);
    } return result; }
    linkTicket(actor: User, input: Record<string, unknown>, now = Date.now()): ServiceTicketLink { return this.tx(() => { const requestId = optional(input.requestId, 'request'), deviceId = optional(input.deviceId, 'device'); if (Boolean(requestId) === Boolean(deviceId))
        fail('Choose one service target'); const src = source(input.source), ticketId = text(input.ticketId, 'ticket'), reason = text(input.reason, 'reason', 1000), key = text(input.requestKey, 'request key', 128), expectedRevision = integer(input.expectedRevision, 'revision', 0, 1000000); const target = requestId ? this.request(actor, requestId) : this.current(actor, deviceId); this.authorize(actor, 'service.manage', target.locationId); if(!requestId&&text(input.expectedCustodyId,'expected custody')!==target.custodyId)fail('Stale device custody',409); if (requestId && (target as ProcurementRequest).source !== src)
        fail('Source mismatch', 409); this.authorize(actor, 'ticket.read', target.locationId); this.authorize(actor, 'ticket.update', target.locationId); const ticket = this.options.operations.ticket(actor.workspaceId, ticketId, [target.locationId]); if (!ticket || !this.ticketMatches(ticket, target, src))
        fail('Ticket not found for this service context', 404); return this.idempotent(actor, key, 'link', { requestId, deviceId, src, ticketId, reason, expectedRevision, custodyId: target.custodyId }, () => { const revision = requestId ? (target as ProcurementRequest).revision : this.warranty(target, src)?.revision ?? 0; if (revision !== expectedRevision)
        fail('Stale service revision', 409); const snapshot: ServiceSnapshot = { workspaceId: target.workspaceId, locationId: target.locationId, locationName: target.locationName, deviceId: target.deviceId, deviceName: target.deviceName, deviceSerial: target.deviceSerial, model: target.model, custodyId: target.custodyId, ownershipStartedAt: target.ownershipStartedAt }; const warrantyRevision = target.deviceId ? (this.warranty(target, src)?.revision ?? (requestId ? undefined : 0)) : undefined; const record: LinkRecord = { id: randomUUID(), ticketId, createdAt: now, actorId: actor.id, reason, snapshot, ...warrantyRevision === undefined ? {} : { warrantyRevision } }; this.db.prepare('INSERT INTO service_ticket_links VALUES (?,?,?,?,?,?,?,?,?)').run(record.id, actor.workspaceId, target.locationId, requestId ? 'request' : 'device', requestId || deviceId, target.custodyId, src, ticketId, JSON.stringify(record)); this.options.audit(actor, 'service.ticket.linked', record.id, 'succeeded'); return { id: record.id, ticketId, title: ticket!.title, status: ticket!.status, url: '/operations/tickets/' + encodeURIComponent(ticketId), createdAt: now, ...warrantyRevision === undefined ? {} : { warrantyRevision } }; }); }); }
}
