import { randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { Permission } from './permissions.js';
import type { User } from './types.js';
import { RegistryError } from './devices/types.js';
export type ConfigurationSource = 'device' | 'simulation';
export interface Configuration {
    currency: 'CNY' | 'USD' | 'EUR';
    packages: {
        id: string;
        name: string;
        priceMinor: number;
        copies: number;
    }[];
    timezone: string;
    weeklyHours: ({
        start: number;
        end: number;
    } | null)[];
    captureCountdownSeconds: number;
    printEnabled: boolean;
}
export interface ConfigurationDraft {
    id: string;
    workspaceId: string;
    locationId: string | null;
    source: ConfigurationSource;
    config: Configuration;
    revision: number;
    reason: string;
    inherit: boolean;
}
export interface ConfigurationVersion {
    id: string;
    workspaceId: string;
    locationId: string | null;
    source: ConfigurationSource;
    config: Configuration;
    createdAt: number;
    actorId: string;
    reason: string;
}
export interface ConfigurationBinding {
    workspaceId: string;
    locationId: string | null;
    source: ConfigurationSource;
    versionId: string;
}
export interface ConfigurationDeployment {
    id: string;
    workspaceId: string;
    locationId: string;
    deviceId: string;
    source: ConfigurationSource;
    versionId: string;
    bindingVersionId: string;
    authorizingLocationId: string | null;
    expectedVersionId: string | null;
    status: 'queued' | 'sent' | 'acknowledged' | 'applied' | 'failed' | 'expired';
    message: string;
    createdAt: number;
    expiresAt: number;
    appliedAt: number | null;
    confirmedAt: number | null;
    sequence: number;
    kind: 'publish' | 'retry' | 'rollback';
    actorId: string;
    actor: User;
    ownershipStartedAt: number;
    ownershipId: number | null;
    credentialVersion: number;
    occurredAt: number;
}
export interface ConfigurationCommand {
    type: 'configuration.apply';
    deploymentId: string;
    versionId: string;
    expectedVersionId: string | null;
    expiresAt: number;
    config: Configuration;
    rollback: boolean;
}
export interface ConfigurationReceipt {
    deploymentId: string;
    versionId: string;
    expectedVersionId: string | null;
    sequence: number;
    status: 'acknowledged' | 'applied' | 'failed';
    occurredAt: number;
    message?: string;
}
export interface ConfigurationPricingSnapshot {
    versionId: string;
    packageId: string;
    packageName: string;
    copies: number;
    priceMinor: number;
    currency: Configuration['currency'];
}
export interface ConfigurationDevice {
    id: string;
    name: string;
    locationId: string;
    desiredVersionId: string | null;
    confirmedVersionId: string | null;
    observedVersionId: string | null;
    configCapabilities: string[];
}
export interface ConfigurationReport {
    drafts: ConfigurationDraft[];
    versions: ConfigurationVersion[];
    bindings: ConfigurationBinding[];
    deployments: ConfigurationDeployment[];
    devices: ConfigurationDevice[];
}
export interface ConfigurationPreview {
    draft: ConfigurationDraft;
    expectedVersionId: string | null;
    before: Configuration | null;
    after: Configuration;
    devices: {
        id: string;
        name: string;
        locationId: string;
    }[];
}
interface DeviceRow {
    id: string;
    workspace_id: string;
    location_id: string;
    name: string;
    config_version: string | null;
    last_seen_at: number | null;
    config_capabilities_json: string;
    observation_source: string;
    credential_version: number;
    credential_status: string;
    ownership_started_at: number;
    ownership_id: number | null;
    lifecycle_state: string;
}
const fail = (message: string, status = 422): never => { throw new RegistryError(status, message); };
const string = (v: unknown, name: string, max = 128): string => typeof v === 'string' && v.trim() && v.length <= max ? v.trim() : fail(`Invalid ${name}`);
const integer = (v: unknown, name: string, min: number, max: number): number => typeof v === 'number' && Number.isSafeInteger(v) && v >= min && v <= max ? v : fail(`Invalid ${name}`);
const source = (v: unknown): ConfigurationSource => v === 'device' || v === 'simulation' ? v : fail('Invalid source');
const object = (v: unknown, keys: string[]): Record<string, unknown> => { if (!v || typeof v !== 'object' || Array.isArray(v) || Object.keys(v).some(k => !keys.includes(k)))
    return fail('Invalid configuration fields'); return v as Record<string, unknown>; };
export function parseConfiguration(value: unknown): Configuration {
    const v = object(value, ['currency', 'packages', 'timezone', 'weeklyHours', 'captureCountdownSeconds', 'printEnabled']);
    if (!['CNY', 'USD', 'EUR'].includes(String(v.currency)))
        fail('Invalid currency');
    if (!Array.isArray(v.packages) || v.packages.length < 1 || v.packages.length > 8)
        fail('Invalid packages');
    const packages = (v.packages as unknown[]).map(x => {
        const p = object(x, ['id', 'name', 'priceMinor', 'copies']);
        if (typeof p.id !== 'string' || !/^[a-zA-Z0-9_-]{1,64}$/.test(p.id))
            fail('Invalid package id');
        return { id: p.id as string, name: string(p.name, 'package name', 100), priceMinor: integer(p.priceMinor, 'price', 1, 100000000), copies: integer(p.copies, 'copies', 1, 100) };
    });
    if (new Set(packages.map(p => p.id)).size !== packages.length)
        fail('Duplicate package id');
    const timezone = string(v.timezone, 'timezone', 80);
    try {
        new Intl.DateTimeFormat('en', { timeZone: timezone });
    }
    catch {
        fail('Invalid timezone');
    }
    if (!Array.isArray(v.weeklyHours) || v.weeklyHours.length !== 7)
        fail('Invalid weekly hours');
    const weeklyHours = (v.weeklyHours as unknown[]).map(x => { if (x === null)
        return null; const h = object(x, ['start', 'end']); const start = integer(h.start, 'opening time', 0, 1439), end = integer(h.end, 'closing time', 1, 1440); if (end <= start)
        fail('Closing time must follow opening time; split overnight hours'); return { start, end }; });
    if (typeof v.printEnabled !== 'boolean')
        fail('Invalid print setting');
    const result: Configuration = { currency: v.currency as Configuration['currency'], packages, timezone, weeklyHours, captureCountdownSeconds: integer(v.captureCountdownSeconds, 'countdown', 0, 60), printEnabled: v.printEnabled as boolean };
    if (Buffer.byteLength(JSON.stringify(result)) > 3500)
        fail('Configuration exceeds payload limit');
    return result;
}
const terminal = (d: ConfigurationDeployment) => ['applied', 'failed', 'expired'].includes(d.status);
export class ConfigurationStore {
    private simulationAuthorizer: (deviceId: string) => boolean = () => false;
    /** Server-owned live lease check; never part of persisted deployment payloads. */
    setSimulationAuthorizer(check: (deviceId: string) => boolean): void {
        this.simulationAuthorizer = check;
    }
    constructor(private readonly db: DatabaseSync, private readonly authorize: (actor: User, permission: Permission, locationId?: string) => void, private readonly audit: (actor: User, action: string, target: string, outcome: string) => void) { }
    private tx<T>(fn: () => T): T { this.db.exec('BEGIN IMMEDIATE'); try {
        const r = fn();
        this.db.exec('COMMIT');
        return r;
    }
    catch (e) {
        this.db.exec('ROLLBACK');
        throw e;
    } }
    private rows<T>(table: string, ws?: string): T[] { return this.db.prepare(`SELECT payload FROM ${table}${ws ? ' WHERE workspace_id=?' : ''} ORDER BY rowid`).all(...(ws ? [ws] : [])).map(r => JSON.parse(String(r.payload)) as T); }
    private devices(ws: string): DeviceRow[] { return this.db.prepare('SELECT d.*,(SELECT id FROM device_ownership_history h WHERE h.device_id=d.id AND h.end_at IS NULL) ownership_id FROM devices d WHERE workspace_id=? AND deleted_at IS NULL').all(ws) as unknown as DeviceRow[]; }
    private device(d: {
        id: string;
        workspaceId: string;
    }): DeviceRow { return this.devices(d.workspaceId).find(r => r.id === d.id) ?? fail('Device not found', 404); }
    private binding(ws: string, loc: string | null, src: ConfigurationSource): ConfigurationBinding | null { return this.rows<ConfigurationBinding>('configuration_bindings', ws).find(b => b.locationId === loc && b.source === src) ?? null; }
    private desired(d: DeviceRow, src: ConfigurationSource) { return this.binding(d.workspace_id, d.location_id, src) ?? this.binding(d.workspace_id, null, src); }
    private version(ws: string, id: string): ConfigurationVersion { return this.rows<ConfigurationVersion>('configuration_versions', ws).find(v => v.id === id) ?? fail('Version not found', 404); }
    private draft(actor: User, id: string) { const d = this.rows<ConfigurationDraft>('configuration_drafts', actor.workspaceId).find(v => v.id === id) ?? fail('Draft not found', 404); this.authorize(actor, 'configuration.publish', d.locationId ?? undefined); return d; }
    private deployment(ws: string, id: string) { return this.rows<ConfigurationDeployment>('configuration_deployments', ws).find(v => v.id === id) ?? fail('Deployment not found', 404); }
    private saveDeployment(d: ConfigurationDeployment) { this.db.prepare('INSERT INTO configuration_deployments(id,workspace_id,location_id,device_id,source,payload) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload').run(d.id, d.workspaceId, d.locationId, d.deviceId, d.source, JSON.stringify(d)); }
    private custody(d: DeviceRow, p: ConfigurationDeployment) { return d.workspace_id === p.workspaceId && d.location_id === p.locationId && d.ownership_started_at === p.ownershipStartedAt && d.ownership_id === p.ownershipId; }
    private confirmed(d: DeviceRow, src: ConfigurationSource, at = Number.MAX_SAFE_INTEGER) { return this.rows<ConfigurationDeployment>('configuration_deployments', d.workspace_id).filter(p => p.deviceId === d.id && p.source === src && this.custody(d, p) && p.status === 'applied' && p.appliedAt !== null && p.appliedAt <= at).sort((a, b) => b.appliedAt! - a.appliedAt!)[0] ?? null; }
    private actual(d: DeviceRow, src: ConfigurationSource) {
        const confirmed = this.confirmed(d, src);
        // Fresh firmware observations can reveal reset/external changes. New operator
        // intent may rebase CAS on those observations without rewriting confirmed history.
        if (d.observation_source === src && (!confirmed || d.last_seen_at !== null && d.last_seen_at > (confirmed.confirmedAt ?? confirmed.appliedAt!)))
            return d.config_version;
        return confirmed?.versionId ?? null;
    }
    private capabilities(d: DeviceRow, src: ConfigurationSource): string[] { return d.observation_source === src ? JSON.parse(d.config_capabilities_json) as string[] : []; }
    private impact(ws: string, loc: string | null, src: ConfigurationSource) { return this.devices(ws).filter(d => loc ? d.location_id === loc : !this.binding(ws, d.location_id, src)); }
    saveDraft(actor: User, input: {
        id?: string;
        revision?: number;
        locationId: string | null;
        source: ConfigurationSource;
        config: unknown;
        reason: string;
        inherit?: boolean;
    }): ConfigurationDraft {
        return this.tx(() => {
            const loc = input.locationId === null ? null : string(input.locationId, 'location'), src = source(input.source);
            this.authorize(actor, 'configuration.publish', loc ?? undefined);
            if (loc && !this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=?').get(actor.workspaceId, loc))
                fail('Location not found', 404);
            const old = input.id ? this.draft(actor, input.id) : null;
            if (old && (old.revision !== input.revision || old.locationId !== loc || old.source !== src))
                fail('Draft revision or scope conflict', 409);
            if (input.inherit && !loc)
                fail('Only location overrides can inherit default');
            const config = input.inherit ? this.version(actor.workspaceId, this.binding(actor.workspaceId, null, src)?.versionId ?? fail('Publish a default first')).config : parseConfiguration(input.config);
            const d: ConfigurationDraft = { id: old?.id ?? randomUUID(), workspaceId: actor.workspaceId, locationId: loc, source: src, config, revision: (old?.revision ?? 0) + 1, reason: string(input.reason, 'reason', 1000), inherit: input.inherit === true };
            this.db.prepare('INSERT INTO configuration_drafts(id,workspace_id,payload) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload').run(d.id, d.workspaceId, JSON.stringify(d));
            this.audit(actor, 'configuration.draft', d.id, 'success');
            return d;
        });
    }
    preview(actor: User, id: string): ConfigurationPreview { const d = this.draft(actor, id), binding = this.binding(actor.workspaceId, d.locationId, d.source), effective = binding ?? this.binding(actor.workspaceId, null, d.source); return { draft: d, expectedVersionId: binding?.versionId ?? null, before: effective ? this.version(actor.workspaceId, effective.versionId).config : null, after: d.config, devices: this.impact(actor.workspaceId, d.locationId, d.source).map(v => ({ id: v.id, name: v.name, locationId: v.location_id })) }; }
    private enqueue(actor: User, d: DeviceRow, src: ConfigurationSource, versionId: string, bindingVersionId: string, kind: ConfigurationDeployment['kind'], now: number, authorizingLocationId: string | null): ConfigurationDeployment {
        for (const p of this.rows<ConfigurationDeployment>('configuration_deployments', d.workspace_id).filter(p => p.deviceId === d.id && p.source === src && !terminal(p))) {
            p.status = 'failed';
            p.message = 'Superseded by newer intent';
            this.saveDeployment(p);
        }
        const caps = this.capabilities(d, src), supported = caps.includes('config-apply') && (kind !== 'rollback' || caps.includes('config-rollback'));
        const p: ConfigurationDeployment = { id: randomUUID(), workspaceId: d.workspace_id, locationId: d.location_id, deviceId: d.id, source: src, versionId, bindingVersionId, authorizingLocationId, expectedVersionId: this.actual(d, src), kind, status: supported ? 'queued' : 'failed', message: supported ? '' : 'Device does not advertise required configuration capability', createdAt: now, expiresAt: now + 300000, appliedAt: null, confirmedAt: null, sequence: -1, actorId: actor.id, actor: { id: actor.id, workspaceId: actor.workspaceId } as User, ownershipStartedAt: d.ownership_started_at, ownershipId: d.ownership_id, credentialVersion: d.credential_version, occurredAt: now };
        this.saveDeployment(p);
        return p;
    }
    publish(actor: User, id: string, revision: number, expectedVersionId: string | null, now = Date.now()): {
        version: ConfigurationVersion;
        deployments: ConfigurationDeployment[];
    } {
        return this.tx(() => {
            const d = this.draft(actor, id);
            if (d.revision !== revision)
                fail('Draft revision conflict', 409);
            if ((this.binding(actor.workspaceId, d.locationId, d.source)?.versionId ?? null) !== expectedVersionId)
                fail('Binding version conflict', 409);
            const version: ConfigurationVersion = { id: randomUUID(), workspaceId: actor.workspaceId, locationId: d.locationId, source: d.source, config: parseConfiguration(d.config), createdAt: now, actorId: actor.id, reason: d.reason };
            this.db.prepare('INSERT INTO configuration_versions VALUES(?,?,?)').run(version.id, version.workspaceId, JSON.stringify(version));
            let target = version.id;
            if (d.inherit) {
                const inherited = this.binding(actor.workspaceId, null, d.source) ?? fail('Default no longer exists', 409);
                if (JSON.stringify(this.version(actor.workspaceId, inherited.versionId).config) !== JSON.stringify(d.config))
                    fail('Inherited default changed; refresh draft', 409);
                target = inherited.versionId;
                this.db.prepare('DELETE FROM configuration_bindings WHERE workspace_id=? AND location_id=? AND source=?').run(actor.workspaceId, d.locationId!, d.source);
            }
            else {
                const binding: ConfigurationBinding = { workspaceId: actor.workspaceId, locationId: d.locationId, source: d.source, versionId: version.id };
                this.db.prepare('INSERT INTO configuration_bindings VALUES(?,?,?,?,?) ON CONFLICT(workspace_id,location_id,source) DO UPDATE SET payload=excluded.payload,version_id=excluded.version_id').run(actor.workspaceId, d.locationId ?? '', d.source, version.id, JSON.stringify(binding));
            }
            const deployments = this.impact(actor.workspaceId, d.locationId, d.source).map(device => this.enqueue(actor, device, d.source, target, target, 'publish', now, d.locationId));
            this.db.prepare('DELETE FROM configuration_drafts WHERE id=?').run(id);
            this.audit(actor, 'configuration.publish', version.id, 'success');
            return { version, deployments };
        });
    }
    report(actor: User, scope: readonly string[] | null, src: ConfigurationSource): ConfigurationReport {
        source(src);
        const allowed = (loc: string | null) => loc === null ? scope === null : scope === null || scope.includes(loc);
        const authorization = new Map<string | null, boolean>();
        const can = (loc: string | null): boolean => {
            if (!allowed(loc)) return false;
            if (!authorization.has(loc)) {
                try { this.authorize(actor, 'device.read', loc ?? undefined); authorization.set(loc, true); }
                catch { authorization.set(loc, false); }
            }
            return authorization.get(loc)!;
        };
        const devices = this.devices(actor.workspaceId).filter(d => can(d.location_id));
        // Location authority survives moving the last device or an empty shop.
        const locations = this.db.prepare('SELECT id FROM locations WHERE workspace_id=?').all(actor.workspaceId);
        const canReadDefault = can(null) || locations.some(location => can(String(location.id)));
        return { drafts: this.rows<ConfigurationDraft>('configuration_drafts', actor.workspaceId).filter(r => r.source === src && can(r.locationId)), versions: this.rows<ConfigurationVersion>('configuration_versions', actor.workspaceId).filter(r => r.source === src && (can(r.locationId) || r.locationId === null && canReadDefault)), bindings: this.rows<ConfigurationBinding>('configuration_bindings', actor.workspaceId).filter(r => r.source === src && (can(r.locationId) || r.locationId === null && canReadDefault)), deployments: this.rows<ConfigurationDeployment>('configuration_deployments', actor.workspaceId).filter(r => r.source === src && can(r.locationId)), devices: devices.map(d => ({ id: d.id, name: d.name, locationId: d.location_id, desiredVersionId: this.desired(d, src)?.versionId ?? null, confirmedVersionId: this.confirmed(d, src)?.versionId ?? null, observedVersionId: d.observation_source === src ? d.config_version : null, configCapabilities: this.capabilities(d, src) })) };
    }
    private reissue(actor: User, id: string, target: string | null, now: number) { const p = this.deployment(actor.workspaceId, id), d = this.device({ id: p.deviceId, workspaceId: actor.workspaceId }); this.authorize(actor, 'configuration.publish', p.authorizingLocationId ?? undefined); if (!this.custody(d, p) || this.desired(d, p.source)?.versionId !== p.bindingVersionId)
        fail('Deployment binding or custody superseded', 409); const latest = this.rows<ConfigurationDeployment>('configuration_deployments', actor.workspaceId).filter(x => x.deviceId === d.id && x.source === p.source).at(-1); if (latest?.id !== p.id)
        fail('Deployment intent superseded', 409); if (target) {
        if (!this.capabilities(d, p.source).includes('config-rollback'))
            fail('Device does not support configuration rollback');
        const version = this.version(actor.workspaceId, target);
        if (version.source !== p.source || version.createdAt >= this.version(actor.workspaceId, p.versionId).createdAt || version.locationId !== null && version.locationId !== d.location_id)
            fail('Invalid rollback version');
    } const next = this.enqueue(actor, d, p.source, target ?? p.versionId, p.bindingVersionId, target ? 'rollback' : p.kind === 'rollback' ? 'rollback' : 'retry', now, p.authorizingLocationId); this.audit(actor, target ? 'configuration.rollback' : 'configuration.retry', next.id, 'success'); return next; }
    retry(actor: User, id: string, now = Date.now()) { return this.tx(() => this.reissue(actor, id, null, now)); }
    rollback(actor: User, id: string, targetVersionId: string, now = Date.now()) { return this.tx(() => this.reissue(actor, id, targetVersionId, now)); }
    private permitted(d: DeviceRow, p: ConfigurationDeployment): boolean { if (!this.custody(d, p) || !(d.credential_status === 'active' || p.source === 'simulation' && this.simulationAuthorizer(d.id)) || d.credential_version !== p.credentialVersion || d.lifecycle_state === 'disabled' || this.desired(d, p.source)?.versionId !== p.bindingVersionId)
        return false; const caps = this.capabilities(d, p.source); if (!caps.includes('config-apply') || p.kind === 'rollback' && !caps.includes('config-rollback'))
        return false; try {
        this.authorize(p.actor, 'configuration.publish', p.authorizingLocationId ?? undefined);
        return true;
    }
    catch {
        return false;
    } }
    pending(device: {
        id: string;
        workspaceId: string;
    }, src: ConfigurationSource, now = Date.now()): ConfigurationDeployment[] { const d = this.device(device); return this.rows<ConfigurationDeployment>('configuration_deployments', device.workspaceId).filter(p => p.deviceId === d.id && p.source === src && p.status === 'queued' && p.expiresAt > now); }
    command(device: {
        id: string;
        workspaceId: string;
    }, src: ConfigurationSource, id: string, now = Date.now()): ConfigurationCommand | null {
        const d = this.device(device), p = this.deployment(device.workspaceId, id);
        if (p.deviceId !== d.id || p.source !== src || p.status !== 'queued' || now >= p.expiresAt || !this.permitted(d, p) || this.actual(d, src) !== p.expectedVersionId)
            return null;
        return { type: 'configuration.apply', deploymentId: p.id, versionId: p.versionId, expectedVersionId: p.expectedVersionId, expiresAt: p.expiresAt, config: this.version(p.workspaceId, p.versionId).config, rollback: p.kind === 'rollback' };
    }
    forward(device: {
        id: string;
        workspaceId: string;
    }, src: ConfigurationSource, id: string, now = Date.now()): ConfigurationCommand | null { return this.tx(() => { const d = this.device(device), p = this.deployment(device.workspaceId, id); if (p.deviceId !== d.id || p.source !== src || terminal(p))
        return null; if (now >= p.expiresAt) {
        p.status = 'expired';
        p.message = 'Command expired';
        this.saveDeployment(p);
        return null;
    } if (!this.permitted(d, p) || this.actual(d, src) !== p.expectedVersionId) {
        p.status = 'failed';
        p.message = 'Authorization, custody, credential, capability or expected version changed';
        this.saveDeployment(p);
        return null;
    } if (p.status !== 'queued')
        return null; p.status = 'sent'; this.saveDeployment(p); this.audit(p.actor, 'configuration.sent', p.id, 'success'); return { type: 'configuration.apply', deploymentId: p.id, versionId: p.versionId, expectedVersionId: p.expectedVersionId, expiresAt: p.expiresAt, config: this.version(p.workspaceId, p.versionId).config, rollback: p.kind === 'rollback' }; }); }
    /** Called within telemetry's existing transaction; never opens a nested transaction. */
    receipt(device: {
        id: string;
        workspaceId: string;
    }, event: ConfigurationReceipt, src: ConfigurationSource, now = Date.now()): boolean { const d = this.device(device); const p = this.rows<ConfigurationDeployment>('configuration_deployments', device.workspaceId).find(p => p.id === event.deploymentId); if (!p || p.deviceId !== d.id || p.source !== src || terminal(p) || p.status === 'queued' || event.versionId !== p.versionId || event.expectedVersionId !== p.expectedVersionId || !Number.isSafeInteger(event.sequence) || event.sequence <= p.sequence || !Number.isSafeInteger(event.occurredAt) || event.occurredAt < p.occurredAt || event.occurredAt > now || now >= p.expiresAt || event.occurredAt >= p.expiresAt || !['acknowledged', 'applied', 'failed'].includes(event.status) || !this.permitted(d, p))
        return false; // The receipt attests firmware CAS; a heartbeat can arrive before this receipt.
        // Only independent confirmed application evidence can supersede the queued expected version.
        const confirmed = this.confirmed(d, src);
        if (event.status === 'applied' && confirmed && (confirmed.confirmedAt ?? confirmed.appliedAt!) > p.createdAt)
        return false; p.sequence = event.sequence; p.occurredAt = event.occurredAt; p.status = event.status; p.message = typeof event.message === 'string' ? event.message.slice(0, 256) : ''; if (event.status === 'applied')
        { p.appliedAt = event.occurredAt; p.confirmedAt = now; } this.saveDeployment(p); this.audit(p.actor, 'configuration.receipt', p.id, p.status); return true; }
    expire(now = Date.now()): number { return this.tx(() => { let count = 0; for (const p of this.rows<ConfigurationDeployment>('configuration_deployments'))
        if (!terminal(p) && p.expiresAt <= now) {
            p.status = 'expired';
            p.message = 'Command expired';
            this.saveDeployment(p);
            count++;
        } return count; }); }
    snapshotForOrder(device: {
        id: string;
        workspaceId: string;
    }, src: ConfigurationSource, pricing: unknown, paidAt: number): ConfigurationPricingSnapshot | null { if (!pricing || typeof pricing !== 'object' || !Number.isSafeInteger(paidAt))
        return null; const p = pricing as {
        versionId?: unknown;
        packageId?: unknown;
    }; if (typeof p.versionId !== 'string' || typeof p.packageId !== 'string')
        return null; const d = this.device(device), confirmed = this.confirmed(d, src, paidAt); if (!confirmed || confirmed.versionId !== p.versionId)
        return null; const v = this.version(device.workspaceId, p.versionId), pack = v.config.packages.find(x => x.id === p.packageId); return pack ? { versionId: v.id, packageId: pack.id, packageName: pack.name, copies: pack.copies, priceMinor: pack.priceMinor, currency: v.config.currency } : null; }
}
