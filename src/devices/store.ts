import { cutoverOwnership } from '../device-lifecycle.js';
import { EventEmitter } from 'node:events';
import type { DatabaseSync } from 'node:sqlite';
import { createHash, randomBytes, randomUUID, timingSafeEqual } from 'node:crypto';
import type { Permission } from '../permissions.js';
import type { User } from '../types.js';
import { isBoothName } from '../booking-validation.js';
import type { Device, DeviceCapability, DeviceComponents, Location, LocationSummary } from './types.js';
import { RegistryError } from './types.js';

const columns = `d.id,d.workspace_id AS workspaceId,d.name,d.serial,d.model,
  d.location_id AS locationId,l.name AS locationName,d.firmware_version AS firmwareVersion,
  d.config_version AS configVersion,d.last_seen_at AS lastSeenAt,d.connection_state AS connectionState,
  d.availability,d.health,d.credential_status AS credentialStatus,d.credential_version AS credentialVersion,d.config_capabilities_json AS configCapabilitiesJson,d.capabilities_json AS capabilitiesJson,d.components_json AS componentsJson,d.components_seen_at AS componentsSeenAt,d.observation_source AS observationSource,d.lifecycle_state AS lifecycleState,d.ownership_started_at AS ownershipStartedAt`;
type DeviceRow = Omit<Device, 'capabilities'|'components'|'configCapabilities'> & { configCapabilitiesJson:string; capabilitiesJson: string; componentsJson:string };
function decodeDevice(row: unknown): Device {
  const value = row as DeviceRow;
  let capabilities: DeviceCapability[] = [];
  try {
    const parsed = JSON.parse(value.capabilitiesJson);
    if (Array.isArray(parsed) && parsed.length <= 2 && parsed.every((entry): entry is DeviceCapability => entry === 'retry-upload' || entry === 'reprint') && new Set(parsed).size === parsed.length) capabilities = parsed;
  } catch { /* Legacy or corrupt data advertises no commands. */ }
  let configCapabilities:Device['configCapabilities']=[];
  try {const parsed=JSON.parse(value.configCapabilitiesJson);if(Array.isArray(parsed)&&parsed.length<=2&&parsed.every(v=>v==='config-apply'||v==='config-rollback'))configCapabilities=parsed;}catch{/* Unknown capability is not supported. */}
  let components:DeviceComponents={};
  try {
    const parsed=JSON.parse(value.componentsJson) as Record<string,unknown>;
    if(parsed && !Array.isArray(parsed))for(const key of ['printer','camera','paper','upload'] as const){const state=parsed[key];if(typeof state==='string'&&(key==='paper'?['ready','empty','unknown']:['healthy','fault','unknown']).includes(state))Object.assign(components,{[key]:state});}
  }catch{/* Corrupt or absent observations remain unknown. */}
  const { configCapabilitiesJson:_config, capabilitiesJson: _, componentsJson: _components, ...device } = value;
  return { ...device, capabilities, configCapabilities, components };

}
const hash = (token: string) => createHash('sha256').update(token).digest('hex');
const adminOnly = (actor: User) => { if (actor.role !== 'admin') throw new RegistryError(403, 'Administrator role required'); };
function textField(value: unknown, name: string, max: number): string {
  if (typeof value !== 'string' || !value.trim() || value.length > max) throw new RegistryError(422, `${name} must contain 1–${max} characters`);
  return value.trim();
}

function locationInput(input: Record<string, unknown>): Pick<Location, 'name' | 'address' | 'latitude' | 'longitude' | 'operatingStatus'> {
  const name = textField(input.name, 'Location name', 100);
  const address = input.address ?? '';
  if (typeof address !== 'string' || address.length > 250) throw new RegistryError(422, 'Address must be at most 250 characters');
  const coordinate = (value: unknown): number | null => {
    if (value === undefined || value === null || value === '') return null;
    if ((typeof value !== 'string' && typeof value !== 'number') || (typeof value === 'string' && !/^-?\d+(\.\d+)?$/.test(value))) throw new RegistryError(422, 'Invalid coordinates');
    return Number(value);
  };
  const latitude = coordinate(input.latitude), longitude = coordinate(input.longitude);
  if ((latitude === null) !== (longitude === null) || (latitude !== null && (!Number.isFinite(latitude) || Math.abs(latitude) > 90)) || (longitude !== null && (!Number.isFinite(longitude) || Math.abs(longitude) > 180))) throw new RegistryError(422, 'Invalid coordinates: supply both latitude and longitude within range');
  const operatingStatus = input.operatingStatus ?? 'active';
  if (operatingStatus !== 'active' && operatingStatus !== 'maintenance' && operatingStatus !== 'inactive') throw new RegistryError(422, 'Invalid operating status');
  return { name, address: address.trim(), latitude, longitude, operatingStatus };
}

export class DeviceRegistry extends EventEmitter {
  constructor(private readonly db: DatabaseSync, private readonly audit: (actor: User, action: string, target: string, outcome: string) => void, private readonly authorize: (actor: User, permission: Permission, locationId?: string) => void = actor => adminOnly(actor)) { super(); }

  private transaction<T>(operation: () => T): T {
    this.db.exec('BEGIN IMMEDIATE');
    try { const result = operation(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }

  locations(workspaceId: string, locationIds: readonly string[] | null = null): Location[] {
    return this.db.prepare('SELECT id,workspace_id AS workspaceId,name,address,latitude,longitude,operating_status AS operatingStatus FROM locations WHERE workspace_id=? AND deleted_at IS NULL AND (? IS NULL OR id IN (SELECT value FROM json_each(?))) ORDER BY name,id')
      .all(workspaceId, locationIds === null ? null : JSON.stringify(locationIds), JSON.stringify(locationIds)) as unknown as Location[];
  }

  addLocation(actor: User, input: Record<string, unknown>): Location {
    const { name, address, latitude, longitude, operatingStatus } = locationInput(input);
    return this.transaction(() => {
      this.authorize(actor, 'location.create');
      if (this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND name=?').get(actor.workspaceId, name)) throw new RegistryError(409, 'Location name already exists in this workspace');
      const location = { id: randomUUID(), workspaceId: actor.workspaceId, name, address, latitude, longitude, operatingStatus };
      this.db.prepare('INSERT INTO locations(id,workspace_id,name,address,latitude,longitude,operating_status) VALUES (?,?,?,?,?,?,?)').run(location.id, location.workspaceId, location.name, location.address, latitude, longitude, operatingStatus);
      this.audit(actor, 'location.created', location.id, 'succeeded');
      return location;
    });
  }

  updateLocation(actor: User, id: string, input: Record<string, unknown>): Location {
    return this.transaction(() => {
      this.authorize(actor, 'location.update', id);
      if (!this.locations(actor.workspaceId).some(location => location.id === id)) throw new RegistryError(404, 'Location not found');
      const { name, address, latitude, longitude, operatingStatus } = locationInput(input);
      if (this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND name=? AND id<>?').get(actor.workspaceId, name, id)) throw new RegistryError(409, 'Location name already exists in this workspace');
      this.db.prepare('UPDATE locations SET name=?,address=?,latitude=?,longitude=?,operating_status=? WHERE workspace_id=? AND id=?').run(name, address, latitude, longitude, operatingStatus, actor.workspaceId, id);
      this.audit(actor, 'location.updated', id, 'succeeded');
      return this.locations(actor.workspaceId).find(location => location.id === id)!;
    });
  }

  locationSummaries(workspaceId: string, now = Date.now(), locationIds: readonly string[] | null = null, deviceLocationIds: readonly string[] | null = locationIds): LocationSummary[] {
    const summaries = this.locations(workspaceId, locationIds).map(location => ({ ...location, total: 0, online: 0, offline: 0, attention: 0, unknown: 0 }));
    const byId = new Map(summaries.map(location => [location.id, location]));
    for (const device of this.list(workspaceId, {}, deviceLocationIds)) {
      const location = byId.get(device.locationId);
      if (!location) continue;
      location.total++;
      const online = device.connectionState === 'online' && device.lastSeenAt !== null && device.lastSeenAt > now - 30_000;
      if (online) location.online++;
      else if (device.connectionState !== 'not-connected') location.offline++;
      if (online && ['warning','fault'].includes(device.health)) location.attention++;
      if (device.connectionState === 'not-connected' || (online && device.health === 'unknown')) location.unknown++;
    }
    return summaries;
  }

  deleteLocation(actor: User, id: string): void {
    this.transaction(() => {
      this.authorize(actor, 'location.delete', id);
      if (!this.locations(actor.workspaceId).some(location => location.id === id)) throw new RegistryError(404, 'Location not found');
      if (this.db.prepare('SELECT 1 FROM devices WHERE location_id=? AND deleted_at IS NULL').get(id)) throw new RegistryError(409, 'Move or delete the devices at this location first');
      this.db.prepare('UPDATE locations SET deleted_at=? WHERE workspace_id=? AND id=?').run(Date.now(), actor.workspaceId, id);
      this.audit(actor, 'location.deleted', id, 'succeeded');
    });
  }

  deleteDevice(actor: User, id: string): void {
    this.transaction(() => {
      const device = this.get(actor.workspaceId, id);
      this.authorize(actor, 'device.delete', device?.locationId);
      if (!device) throw new RegistryError(404, 'Device not found');
      this.db.prepare("UPDATE devices SET deleted_at=?,credential_hash=NULL,credential_status='revoked',connection_state='offline',availability='unknown',health='unknown' WHERE workspace_id=? AND id=?").run(Date.now(), actor.workspaceId, id);
      this.audit(actor, 'device.deleted', id, 'succeeded');
    });
    this.emit('credential', id);
    this.emit('change', actor.workspaceId);
  }

  private location(workspaceId: string, value: unknown): string {
    if (typeof value !== 'string' || !this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=? AND deleted_at IS NULL').get(workspaceId, value)) throw new RegistryError(422, 'Location must belong to your workspace');
    return value;
  }

  list(workspaceId: string, filters: { q?: string; locationId?: string; credentialStatus?: string } = {}, locationIds: readonly string[] | null = null): Device[] {
    const rows = this.db.prepare(`SELECT ${columns} FROM devices d JOIN locations l ON l.id=d.location_id WHERE d.workspace_id=? AND d.deleted_at IS NULL AND (? IS NULL OR d.location_id IN (SELECT value FROM json_each(?))) ORDER BY d.created_at DESC,d.rowid DESC`)
      .all(workspaceId, locationIds === null ? null : JSON.stringify(locationIds), JSON.stringify(locationIds)).map(decodeDevice);
    const q = (filters.q ?? '').toLowerCase();
    return rows.filter(device => `${device.name} ${device.serial} ${device.model} ${device.locationName}`.toLowerCase().includes(q)
      && (!filters.locationId || device.locationId === filters.locationId)
      && (!filters.credentialStatus || device.credentialStatus === filters.credentialStatus));
  }

  get(workspaceId: string, id: string, locationIds: readonly string[] | null = null): Device | null {
    const row = this.db.prepare(`SELECT ${columns} FROM devices d JOIN locations l ON l.id=d.location_id WHERE d.workspace_id=? AND d.id=? AND d.deleted_at IS NULL AND (? IS NULL OR d.location_id IN (SELECT value FROM json_each(?)))`)
      .get(workspaceId, id, locationIds === null ? null : JSON.stringify(locationIds), JSON.stringify(locationIds));
    return row ? decodeDevice(row) : null;
  }

  register(actor: User, input: Record<string, unknown>): Device {
    const name = textField(input.name, 'Device name', 100);
    const serial = textField(input.serial, 'Serial number', 64).toUpperCase();
    if (!/^[A-Z0-9][A-Z0-9._-]*$/.test(serial)) throw new RegistryError(422, 'Serial number may contain letters, digits, periods, hyphens and underscores');
    const model = input.model;
    if (!isBoothName(model)) throw new RegistryError(422, 'Select a valid booth model');
    return this.transaction(() => {
      this.authorize(actor, 'device.create', typeof input.locationId === 'string' ? input.locationId : undefined);
      const locationId = this.location(actor.workspaceId, input.locationId);
      if (this.db.prepare('SELECT 1 FROM devices WHERE serial=?').get(serial)) throw new RegistryError(409, 'This serial number is unavailable');
      const id = randomUUID(),createdAt=Date.now();
      this.db.prepare("INSERT INTO devices(id,workspace_id,location_id,name,serial,model,created_at,lifecycle_state) VALUES (?,?,?,?,?,?,?,'delivered')")
        .run(id, actor.workspaceId, locationId, name, serial, model, createdAt);
      this.db.prepare('INSERT INTO device_ownership_history(device_id,workspace_id,location_id,device_name,device_serial,start_at) VALUES (?,?,?,?,?,?)').run(id,actor.workspaceId,locationId,name,serial,createdAt);
      this.audit(actor, 'device.registered', id, 'succeeded');
      return this.get(actor.workspaceId, id)!;
    });
  }

  update(actor: User, id: string, input: Record<string, unknown>): Device {
    const result = this.transaction(() => {
      const existing = this.get(actor.workspaceId, id);
      this.authorize(actor, 'device.update', existing?.locationId);
      if (!existing) throw new RegistryError(404, 'Device not found');
      const name = textField(input.name, 'Device name', 100);
      const locationId = this.location(actor.workspaceId, input.locationId);
      this.authorize(actor, 'device.update', locationId);
      const current=this.get(actor.workspaceId,id)!;
      if(current.locationId!==locationId){
        this.authorize(actor,'device.transfer',current.locationId);this.authorize(actor,'device.transfer',locationId);
        if(this.db.prepare("SELECT 1 FROM device_transfers WHERE device_id=? AND status IN ('requested','accepted')").get(id))throw new RegistryError(409,'Finish or cancel the pending transfer first');
        cutoverOwnership(this.db,id,actor.workspaceId,locationId,Date.now());
      }
      this.db.prepare('UPDATE devices SET name=?,location_id=? WHERE workspace_id=? AND id=?').run(name, locationId, actor.workspaceId, id);
      this.audit(actor, 'device.updated', id, 'succeeded');
      return this.get(actor.workspaceId, id)!;
    });
    this.emit('credential',id);this.emit('change',actor.workspaceId);return result;
  }

  issueCredential(actor: User, id: string): string {
    const token = this.transaction(() => {
      const device = this.get(actor.workspaceId, id);
      this.authorize(actor, 'device.credentials', device?.locationId);
      if (!device) throw new RegistryError(404, 'Device not found');
      if(device.lifecycleState==='disabled')throw new RegistryError(409,'Resume the device before issuing a credential');
      const token = randomBytes(32).toString('hex');
      this.db.prepare("UPDATE devices SET credential_hash=?,credential_status='active',credential_version=credential_version+1,last_seen_at=NULL,components_seen_at=NULL,components_json='{}',connection_state='not-connected',availability='unknown',health='unknown' WHERE workspace_id=? AND id=?")
        .run(hash(token), actor.workspaceId, id);
      this.audit(actor, 'device.credential.issued', id, 'succeeded');
      return token;
    });
    this.emit('credential', id);
    return token;
  }

  revokeCredential(actor: User, id: string): void {
    this.transaction(() => {
      const device = this.get(actor.workspaceId, id);
      this.authorize(actor, 'device.credentials', device?.locationId);
      if (!device) throw new RegistryError(404, 'Device not found');
      this.db.prepare("UPDATE devices SET credential_hash=NULL,credential_status='revoked' WHERE workspace_id=? AND id=?").run(actor.workspaceId, id);
      this.audit(actor, 'device.credential.revoked', id, 'succeeded');
    });
    this.emit('credential', id);
  }

  // Broker authentication does not establish hardware readiness.
  authenticate(id: string, token: string): Device | null {
    if (!/^[a-f0-9]{64}$/.test(token)) return null;
    const row = this.db.prepare("SELECT workspace_id AS workspaceId,credential_hash AS hash FROM devices WHERE id=? AND credential_status='active' AND lifecycle_state<>'disabled'").get(id);
    if (!row || typeof row.hash !== 'string' || !timingSafeEqual(Buffer.from(hash(token)), Buffer.from(row.hash))) return null;
    return this.get(String(row.workspaceId), id);
  }
}
