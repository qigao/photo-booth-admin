import { randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { User } from './types.js';
import type { Permission } from './permissions.js';
import { RegistryError } from './devices/types.js';
export type LifecycleState = 'legacy' | 'delivered' | 'active' | 'disabled';
export interface DeviceTransfer {
    id: string;
    deviceId: string;
    deviceName: string;
    deviceSerial: string;
    sourceWorkspaceId: string;
    sourceLocationId: string;
    targetWorkspaceId: string;
    targetLocationId: string;
    requesterId: string;
    acceptorId: string | null;
    status: 'requested' | 'accepted' | 'completed' | 'cancelled';
    reason: string;
    createdAt: number;
    acceptedAt: number | null;
    completedAt: number | null;
    cancelledAt: number | null;
    completionReason: string | null;
    platformOverride: boolean;
}
interface Row {
    id: string;
    workspace_id: string;
    location_id: string;
    name: string;
    serial: string;
    lifecycle_state: LifecycleState;
    ownership_started_at: number;
    credential_status: string;
    credential_hash: string | null;
    last_seen_at: number | null;
    connection_state: string;
    observation_source: string;
}
const transferColumns = `id,device_id AS deviceId,device_name AS deviceName,device_serial AS deviceSerial,source_workspace_id AS sourceWorkspaceId,source_location_id AS sourceLocationId,target_workspace_id AS targetWorkspaceId,target_location_id AS targetLocationId,requester_id AS requesterId,acceptor_id AS acceptorId,status,reason,created_at AS createdAt,accepted_at AS acceptedAt,completed_at AS completedAt,cancelled_at AS cancelledAt,completion_reason AS completionReason,platform_override AS platformOverride`;
function reasonText(reason: string) { if (typeof reason !== 'string' || !reason.trim() || reason.length > 1000)
    throw new RegistryError(422, 'Reason must contain 1–1000 characters'); return reason.trim(); }
function clearRuntime(db: DatabaseSync, id: string, now: number) {
    db.prepare("UPDATE devices SET credential_hash=NULL,credential_status='revoked',credential_version=credential_version+1,last_seen_at=NULL,connection_state='not-connected',availability='unknown',health='unknown',components_json='{}',components_seen_at=NULL,capabilities_json='[]',config_capabilities_json='[]',firmware_version=NULL,config_version=NULL,observation_source='device' WHERE id=?").run(id);
    db.prepare("UPDATE device_commands SET status='failed',completed_at=?,message='Cancelled by device custody or lifecycle change' WHERE device_id=? AND status IN ('pending','acknowledged')").run(now, id);
    db.prepare('UPDATE device_online_spans SET end_at=MAX(start_at,?) WHERE device_id=? AND end_at>?').run(now, id, now);
    db.prepare('DELETE FROM analytics_demo_devices WHERE device_id=?').run(id);
}
/** Caller owns the write transaction and has authorized both locations. */
export function cutoverOwnership(db: DatabaseSync, deviceId: string, targetWs: string, targetLoc: string, now: number) {
    db.prepare('UPDATE device_ownership_history SET end_at=? WHERE device_id=? AND end_at IS NULL').run(now, deviceId);
    db.prepare("UPDATE devices SET workspace_id=?,location_id=?,ownership_started_at=?,lifecycle_state='delivered' WHERE id=?").run(targetWs, targetLoc, now, deviceId);
    db.prepare('INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) SELECT id,workspace_id,location_id,name,serial,? FROM devices WHERE id=?').run(now, deviceId);
    clearRuntime(db, deviceId, now);
}
export class DeviceLifecycleStore {
    constructor(private db: DatabaseSync, private authorize: (actor: User, permission: Permission, locationId?: string) => void, private audit: (actor: User, action: string, target: string, outcome: string) => void, private isPlatformAdmin: (userId: string) => boolean, private onChange: (deviceId: string, fromWs: string, toWs: string) => void = () => { }) { }
    private tx<T>(fn: () => T): T { this.db.exec('BEGIN IMMEDIATE'); try {
        const out = fn();
        this.db.exec('COMMIT');
        return out;
    }
    catch (e) {
        this.db.exec('ROLLBACK');
        throw e;
    } }
    private device(id: string): Row { const d = this.db.prepare('SELECT * FROM devices WHERE id=? AND deleted_at IS NULL').get(id) as unknown as Row; if (!d)
        throw new RegistryError(404, 'Device not found'); return d; }
    private own(actor: User, id: string, permission: Permission): Row { const d = this.device(id); if (d.workspace_id !== actor.workspaceId)
        throw new RegistryError(404, 'Device not found'); this.authorize(actor, permission, d.location_id); return d; }
    private location(ws: string, id: string) { if (!this.db.prepare('SELECT id FROM locations WHERE workspace_id=? AND id=? AND deleted_at IS NULL').get(ws, id))
        throw new RegistryError(404, 'Location not found'); }
    private pending(id: string) { if (this.db.prepare("SELECT id FROM device_transfers WHERE device_id=? AND status IN ('requested','accepted')").get(id))
        throw new RegistryError(409, 'Device has a pending transfer'); }
    private log(actor: User, d: Row, action: string, reason: string, now: number) { this.db.prepare('INSERT INTO device_lifecycle_events(device_id,workspace_id,location_id,action,actor_id,reason,created_at) VALUES (?,?,?,?,?,?,?)').run(d.id, d.workspace_id, d.location_id, action, actor.id, reason, now); this.audit(actor, `device.${action}`, d.id, reason); }
    details(actor: User, id: string) {
        const d = this.own(actor, id, 'device.read');
        return { deviceId: id, workspaceId: d.workspace_id, locationId: d.location_id, lifecycleState: d.lifecycle_state, ownershipStartedAt: d.ownership_started_at,
            history: this.db.prepare('SELECT id,device_id AS deviceId,workspace_id AS workspaceId,location_id AS locationId,device_name AS deviceName,device_serial AS deviceSerial,start_at AS startAt,end_at AS endAt FROM device_ownership_history WHERE device_id=? AND workspace_id=? ORDER BY id').all(id, actor.workspaceId).filter(h => this.allowed(actor, String(h.locationId), 'device.read')),
            events: this.db.prepare('SELECT id,device_id AS deviceId,workspace_id AS workspaceId,location_id AS locationId,action,actor_id AS actorId,reason,created_at AS createdAt FROM device_lifecycle_events WHERE device_id=? AND workspace_id=? ORDER BY id').all(id, actor.workspaceId).filter(h => this.allowed(actor, String(h.locationId), 'device.read')),
            quarantine: this.db.prepare('SELECT reason,COUNT(*) AS count FROM device_event_quarantine WHERE device_id=? AND workspace_id=? AND location_id=? GROUP BY reason ORDER BY reason').all(id, actor.workspaceId, d.location_id).map(row => ({ reason: String(row.reason), count: Number(row.count) })),
            pendingTransfer: this.transfers(actor).find(t => t.deviceId === id && (t.status === 'requested' || t.status === 'accepted')) ?? null };
    }
    private allowed(actor: User, location: string, permission: Permission) { try {
        this.authorize(actor, permission, location);
        return true;
    }
    catch (e) {
        if (e instanceof RegistryError && e.status === 403)
            return false;
        throw e;
    } }
    private visible(actor: User, t: DeviceTransfer) { return (actor.workspaceId === t.sourceWorkspaceId && this.allowed(actor, t.sourceLocationId, 'device.transfer')) || (actor.workspaceId === t.targetWorkspaceId && this.allowed(actor, t.targetLocationId, 'device.transfer')); }
    transfers(actor: User, platform = false): DeviceTransfer[] { if (platform && !this.isPlatformAdmin(actor.id))
        throw new RegistryError(403, 'Platform administrator required'); return (this.db.prepare(`SELECT ${transferColumns} FROM device_transfers ORDER BY created_at DESC,id`).all() as unknown as DeviceTransfer[]).map(t => ({ ...t, platformOverride: !!t.platformOverride })).filter(t => platform || this.visible(actor, t)); }
    transfer(actor: User, id: string, platform = false): DeviceTransfer { const t = this.transfers(actor, platform).find(t => t.id === id); if (!t)
        throw new RegistryError(404, 'Transfer not found'); return t; }
    private change(actor: User, id: string, reason: string, action: string, now: number, fn: (d: Row) => void) { reason = reasonText(reason); let from = ''; this.tx(() => { const d = this.own(actor, id, 'device.update'); from = d.workspace_id; fn(d); this.log(actor, d, action, reason, now); }); this.onChange(id, from, from); return this.details(actor, id); }
    recordDelivery(actor: User, id: string, reason: string, now = Date.now()) { return this.change(actor, id, reason, 'delivered', now, d => { this.pending(id); if (d.lifecycle_state === 'disabled' || d.lifecycle_state === 'active')
        throw new RegistryError(409, 'Device cannot be delivered in its current state'); cutoverOwnership(this.db, id, d.workspace_id, d.location_id, now); }); }
    activate(actor: User, id: string, reason: string, now = Date.now()) { return this.change(actor, id, reason, 'activated', now, d => { if (d.lifecycle_state !== 'delivered')
        throw new RegistryError(409, 'Device must be delivered before activation'); if (d.credential_status !== 'active' || !d.credential_hash || d.observation_source !== 'device' || d.connection_state !== 'online' || d.last_seen_at === null || d.last_seen_at < d.ownership_started_at || d.last_seen_at > now || now - d.last_seen_at > 30000)
        throw new RegistryError(409, 'Fresh authenticated physical heartbeat required'); this.db.prepare("UPDATE devices SET lifecycle_state='active' WHERE id=?").run(id); }); }
    disable(actor: User, id: string, reason: string, now = Date.now()) { return this.change(actor, id, reason, 'disabled', now, d => { if (d.lifecycle_state === 'disabled')
        throw new RegistryError(409, 'Device already disabled'); clearRuntime(this.db, id, now); this.db.prepare("UPDATE devices SET lifecycle_state='disabled' WHERE id=?").run(id); }); }
    resume(actor: User, id: string, reason: string, now = Date.now()) { return this.change(actor, id, reason, 'resumed', now, d => { if (d.lifecycle_state !== 'disabled')
        throw new RegistryError(409, 'Device must be disabled'); clearRuntime(this.db, id, now); this.db.prepare("UPDATE devices SET lifecycle_state='delivered' WHERE id=?").run(id); }); }
    relocate(actor: User, id: string, newLocationId: string, reason: string, now = Date.now()) { reason = reasonText(reason); let ws = ''; this.tx(() => { const d = this.own(actor, id, 'device.transfer'); ws = d.workspace_id; this.authorize(actor, 'device.transfer', newLocationId); this.location(ws, newLocationId); this.pending(id); if (newLocationId === d.location_id)
        throw new RegistryError(409, 'Device already at location'); cutoverOwnership(this.db, id, ws, newLocationId, now); this.log(actor, d, 'relocated', reason, now); }); this.onChange(id, ws, ws); return this.details(actor, id); }
    request(actor: User, input: {
        deviceId: string;
        targetWorkspaceId: string;
        targetLocationId: string;
        reason: string;
    }, now = Date.now()) { const reason = reasonText(input.reason); return this.tx(() => { const d = this.own(actor, input.deviceId, 'device.transfer'); if (d.workspace_id === input.targetWorkspaceId)
        throw new RegistryError(422, 'Use relocation within the same workspace'); this.location(input.targetWorkspaceId, input.targetLocationId); this.pending(d.id); const id = randomUUID(); this.db.prepare("INSERT INTO device_transfers(id,device_id,device_name,device_serial,source_workspace_id,source_location_id,target_workspace_id,target_location_id,requester_id,status,reason,created_at) VALUES (?,?,?,?,?,?,?,?,?,'requested',?,?)").run(id, d.id, d.name, d.serial, d.workspace_id, d.location_id, input.targetWorkspaceId, input.targetLocationId, actor.id, reason, now); this.log(actor, d, 'transfer.requested', reason, now); return this.transfer(actor, id); }); }
    accept(actor: User, id: string, reason: string, now = Date.now()) { reason = reasonText(reason); return this.tx(() => { const t = this.transfer(actor, id); if (actor.workspaceId !== t.targetWorkspaceId)
        throw new RegistryError(403, 'Destination acceptance required'); this.authorize(actor, 'device.transfer', t.targetLocationId); this.location(t.targetWorkspaceId, t.targetLocationId); if (t.status !== 'requested')
        throw new RegistryError(409, 'Transfer must be requested'); this.db.prepare("UPDATE device_transfers SET status='accepted',acceptor_id=?,accepted_at=? WHERE id=?").run(actor.id, now, id); this.audit(actor, 'device.transfer.accepted', id, reason); return this.transfer(actor, id); }); }
    private confirmer(id: string, ws: string, loc: string) { const user = this.db.prepare('SELECT id,email,role FROM users WHERE id=?').get(id); if (!user)
        throw new RegistryError(403, 'Confirming user no longer available'); this.authorize({ ...user, workspaceId: ws, workspaceName: '' } as unknown as User, 'device.transfer', loc); }
    complete(actor: User, id: string, input: {
        reason: string;
        platformOverride?: boolean;
    }, now = Date.now()) { const reason = reasonText(input.reason); let changed: DeviceTransfer | undefined; const result = this.tx(() => { const override = input.platformOverride === true; const t = this.transfer(actor, id, override); if (override && !this.isPlatformAdmin(actor.id))
        throw new RegistryError(403, 'Platform administrator required'); if (t.status === 'completed')
        return t; if (t.status === 'cancelled')
        throw new RegistryError(409, 'Transfer cancelled'); if (!override) {
        if (t.status !== 'accepted' || !t.acceptorId)
            throw new RegistryError(409, 'Destination acceptance required');
        this.confirmer(t.requesterId, t.sourceWorkspaceId, t.sourceLocationId);
        this.confirmer(t.acceptorId, t.targetWorkspaceId, t.targetLocationId);
    } const d = this.device(t.deviceId); if (d.workspace_id !== t.sourceWorkspaceId || d.location_id !== t.sourceLocationId)
        throw new RegistryError(409, 'Device ownership changed'); this.location(t.targetWorkspaceId, t.targetLocationId); cutoverOwnership(this.db, d.id, t.targetWorkspaceId, t.targetLocationId, now); this.db.prepare("UPDATE device_transfers SET status='completed',completed_at=?,completion_reason=?,platform_override=? WHERE id=?").run(now, reason, override ? 1 : 0, id); this.log(actor, d, 'transfer.completed', `${override ? 'Platform override: ' : ''}${reason}`, now); changed = t; return this.transfer(actor, id, override); }); if (changed)
        this.onChange(changed.deviceId, changed.sourceWorkspaceId, changed.targetWorkspaceId); return result; }
    cancel(actor: User, id: string, reason: string, now = Date.now()) { reason = reasonText(reason); return this.tx(() => { const t = this.transfer(actor, id); if (t.status !== 'requested' && t.status !== 'accepted')
        throw new RegistryError(409, 'Transfer is no longer pending'); this.db.prepare("UPDATE device_transfers SET status='cancelled',cancelled_at=?,completion_reason=? WHERE id=?").run(now, reason, id); this.audit(actor, 'device.transfer.cancelled', id, reason); return this.transfer(actor, id); }); }
}
