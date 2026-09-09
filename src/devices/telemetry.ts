import type { OrderStore, OrderReport } from '../orders.js';
import type { AnalyticsStore, DataSource, PaymentReport, RefundReport } from './analytics.js';
import type { DatabaseSync } from 'node:sqlite';
import { randomUUID } from 'node:crypto';
import { EventEmitter } from 'node:events';
import type { Permission } from '../permissions.js';
import type { User } from '../types.js';
import type { Device } from './types.js';
import { RegistryError } from './types.js';

export interface Command {
  id: string; deviceId: string; workspaceId: string; actorId: string;
  createdAt: number; expiresAt: number; status: 'pending' | 'acknowledged' | 'succeeded' | 'failed' | 'timed-out';
  acknowledgedAt: number | null; completedAt: number | null; message: string | null;
}
export interface TrafficEntry {
  sequence: number; at: number; workspaceId: string; deviceId: string; deviceName: string;
  direction: 'RX' | 'TX'; type: string; summary: string;
}
const columns = `id,device_id AS deviceId,workspace_id AS workspaceId,actor_id AS actorId,
 created_at AS createdAt,expires_at AS expiresAt,status,acknowledged_at AS acknowledgedAt,completed_at AS completedAt,message`;
const uuid = (value: unknown): value is string => typeof value === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value);
type Event = { v: 1; id: string } & (
  { type: 'heartbeat'; availability: string; health: string; firmware: string; config: string }
  | ({ type: 'order' } & OrderReport)
  | ({ type: 'payment' } & PaymentReport)
  | ({ type: 'refund' } & RefundReport)
  | { type: 'offline' }
  | { type: 'ack'; commandId: string }
  | { type: 'result'; commandId: string; outcome: 'succeeded' | 'failed'; message: string }
);
export function parseEvent(value: unknown): Event {
  if (!value || typeof value !== 'object') throw new Error('Invalid event');
  const e = value as Record<string, unknown>;
  let keys = ['v', 'id', 'type'];
  let valid = e.v === 1 && uuid(e.id);
  if (e.type === 'heartbeat') {
    keys = keys.concat(['availability', 'health', 'firmware', 'config']);
    valid &&= typeof e.availability === 'string' && ['available', 'busy', 'maintenance'].includes(e.availability)
      && typeof e.health === 'string' && ['healthy', 'warning', 'fault'].includes(e.health)
      && [e.firmware, e.config].every(v => typeof v === 'string' && v.length > 0 && v.length <= 64);
  } else if (e.type === 'payment' || e.type === 'refund') {
    if (e.type === 'refund') { keys.push('paymentTransactionId'); valid &&= uuid(e.paymentTransactionId); }
    keys = keys.concat(['transactionId', 'amountMinor', 'currency', 'occurredAt']);
    valid &&= uuid(e.transactionId) && typeof e.amountMinor === 'number' && Number.isSafeInteger(e.amountMinor) && e.amountMinor > 0 && e.amountMinor <= 100000000
      && typeof e.currency === 'string' && ['CNY','USD','EUR'].includes(e.currency) && typeof e.occurredAt === 'number' && Number.isSafeInteger(e.occurredAt) && e.occurredAt >= 0;
  } else if (e.type === 'order') {
    keys = keys.concat(['orderId','transactionId','amountMinor','currency','paidAt','photoCount','photos']);
    valid &&= uuid(e.orderId) && uuid(e.transactionId) && Number.isSafeInteger(e.amountMinor) && Number(e.amountMinor)>0 && Number(e.amountMinor)<=100000000
      && typeof e.currency==='string' && ['CNY','USD','EUR'].includes(e.currency) && Number.isSafeInteger(e.paidAt) && Number(e.paidAt)>=0
      && Number.isInteger(e.photoCount) && Number(e.photoCount)>=0 && Number(e.photoCount)<=20 && Array.isArray(e.photos) && e.photos.length<=Number(e.photoCount)
      && e.photos.every(key=>typeof key==='string' && key.length<=512 && /^[a-zA-Z0-9/_ .-]+$/.test(key) && !key.split('/').some(part=>!part || part==='.' || part==='..')) && new Set(e.photos).size===e.photos.length;
  } else if (e.type === 'ack' || e.type === 'result') {
    keys.push('commandId'); valid &&= uuid(e.commandId);
    if (e.type === 'result') {
      keys.push('outcome', 'message');
      valid &&= typeof e.outcome === 'string' && ['succeeded', 'failed'].includes(e.outcome) && typeof e.message === 'string' && e.message.length <= 500;
    }
  } else valid &&= e.type === 'offline';
  if (!valid || Object.keys(e).some(key => !keys.includes(key))) throw new Error('Invalid event');
  return e as Event;
}

export class TelemetryStore extends EventEmitter {
  private readonly trafficEntries: TrafficEntry[] = [];
  private trafficSequence = 0;
  constructor(private readonly db: DatabaseSync, private readonly audit: (actor: User, action: string, target: string, outcome: string) => void, private readonly analytics: AnalyticsStore, private readonly orders: OrderStore, private readonly authorize: (actor: User, permission: Permission, locationId?: string)=>void = actor => { if(actor.role!=='admin') throw new RegistryError(403,'Administrator role required'); }) { super(); }
  traffic(workspaceId: string): TrafficEntry[] {
    return this.trafficEntries.filter(entry => entry.workspaceId === workspaceId).slice(-100).reverse().map(entry => ({ ...entry }));
  }
  private appendTraffic(device: Device, direction: 'RX' | 'TX', type: string, summary: string): void {
    this.trafficEntries.push({ sequence: ++this.trafficSequence, at: Date.now(), workspaceId: device.workspaceId,
      deviceId: device.id, deviceName: device.name, direction, type, summary });
    if (this.trafficEntries.length > 1000) this.trafficEntries.shift();
  }
  received(device: Device, value: unknown, applied: boolean): void {
    const event = parseEvent(value);
    // Only controlled protocol fields. Never retain CONNECT, raw payloads, firmware or free-text results.
    const summary = event.type === 'order' ? `${event.currency} ${(event.amountMinor / 100).toFixed(2)} · ${event.photoCount} photos · order received` : (event.type === 'payment' || event.type === 'refund') ? `${event.currency} ${(event.amountMinor / 100).toFixed(2)} · reported ${event.type}` : event.type === 'heartbeat' ? `${event.availability} · ${event.health}`
      : event.type === 'offline' ? 'Offline message accepted'
      : `${event.commandId} · ${event.type === 'ack' ? 'acknowledged' : event.outcome}`;
    this.appendTraffic(device, 'RX', event.type, `${summary}${applied ? '' : ' · duplicate ignored'}`);
  }
  forwarded(device: Device, commandId: string): void {
    if (uuid(commandId)) this.appendTraffic(device, 'TX', 'diagnostic', `${commandId} · forwarded, awaiting device result`);
  }
  private transaction<T>(operation: () => T): T {
    this.db.exec('BEGIN IMMEDIATE');
    try { const result = operation(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }
  commands(workspaceId: string, deviceId: string): Command[] {
    return this.db.prepare(`SELECT ${columns} FROM device_commands WHERE workspace_id=? AND device_id=? ORDER BY created_at DESC,rowid DESC LIMIT 30`).all(workspaceId, deviceId) as unknown as Command[];
  }
  command(actor: User, deviceId: string, requestKey: unknown, now = Date.now(), simulation = false): Command {
    if (!uuid(requestKey)) throw new RegistryError(422, 'Invalid command request key');
    const result = this.transaction(() => {
      const device = this.db.prepare('SELECT credential_status,location_id FROM devices WHERE workspace_id=? AND id=? AND deleted_at IS NULL').get(actor.workspaceId, deviceId);
      this.authorize(actor,'device.diagnose',device ? String(device.location_id) : undefined);
      if (!device) throw new RegistryError(404, 'Device not found');
      const existing = this.db.prepare(`SELECT ${columns} FROM device_commands WHERE workspace_id=? AND device_id=? AND request_key=?`).get(actor.workspaceId, deviceId, requestKey) as unknown as Command | undefined;
      if (existing) return existing;
      if (device.credential_status !== 'active' && !simulation) throw new RegistryError(409, 'Issue a device credential first');
      if (this.db.prepare("SELECT 1 FROM device_commands WHERE device_id=? AND status IN ('pending','acknowledged') AND expires_at>?").get(deviceId, now)) throw new RegistryError(409, 'A diagnostic is already in progress');
      const id = randomUUID();
      this.db.prepare("INSERT INTO device_commands(id,device_id,workspace_id,actor_id,request_key,created_at,expires_at,status) VALUES (?,?,?,?,?,?,?,'pending')").run(id, deviceId, actor.workspaceId, actor.id, requestKey, now, now + 30_000);
      this.audit(actor, 'device.command.created', id, 'pending');
      return this.commands(actor.workspaceId, deviceId).find(command => command.id === id)!;
    });
    this.emit('change', actor.workspaceId);
    this.emit('command', result);
    return result;
  }
  ingest(device: Pick<Device, 'id' | 'workspaceId'>, value: unknown, now = Date.now(), source: DataSource = 'device'): boolean {
    const event = parseEvent(value);
    if ((event.type === 'payment' || event.type === 'refund') && event.occurredAt > now + 300000) throw new Error('Payment time is in the future');
    if (event.type === 'order' && event.paidAt > now + 300000) throw new Error('Payment time is in the future');
    const changed = this.transaction(() => {
      const registered = this.db.prepare('SELECT deleted_at FROM devices WHERE id=? AND workspace_id=?').get(device.id, device.workspaceId);
      if (!registered) throw new Error('Invalid device');
      if (registered.deleted_at !== null) return false;
      const inserted = this.db.prepare('INSERT OR IGNORE INTO device_events(device_id,event_id,received_at) VALUES (?,?,?)').run(device.id, event.id, now);
      if (!inserted.changes) return false;
      if (event.type === 'order') return this.orders.ingest(device, event, source, now);
      if (event.type === 'refund') return this.analytics.refund(device, event, source, now);
      if (event.type === 'payment') return this.analytics.payment(device, event, source, now);
      if (event.type === 'heartbeat') {
        this.analytics.heartbeat(device, event.health, source, now);
        this.db.prepare("UPDATE devices SET last_seen_at=?,connection_state='online',availability=?,health=?,firmware_version=?,config_version=? WHERE id=?").run(now, event.availability, event.health, event.firmware, event.config, device.id);
      } else if (event.type === 'offline') {
        this.analytics.offline(device.id, now);
        this.db.prepare("UPDATE devices SET connection_state='offline',availability='unknown',health='unknown' WHERE id=?").run(device.id);
      } else {
        const command = this.db.prepare(`SELECT ${columns} FROM device_commands WHERE id=? AND device_id=? AND workspace_id=?`).get(event.commandId, device.id, device.workspaceId) as unknown as Command | undefined;
        if (!command) throw new Error('Invalid command');
        if (['pending', 'acknowledged'].includes(command.status) && command.expiresAt > now) {
          if (event.type === 'ack' && command.status === 'pending') this.db.prepare("UPDATE device_commands SET status='acknowledged',acknowledged_at=? WHERE id=?").run(now, command.id);
          if (event.type === 'result') this.db.prepare('UPDATE device_commands SET status=?,completed_at=?,message=? WHERE id=?').run(event.outcome, now, event.message, command.id);
          this.audit({ id: `device:${device.id}`, workspaceId: device.workspaceId } as User, 'device.command.receipt', command.id, event.type === 'ack' ? 'acknowledged' : event.outcome);
        }
      }
      return true;
    });
    if (changed) this.emit('change', device.workspaceId);
    return changed;
  }
  sweep(now = Date.now()): void {
    const changed = this.transaction(() => {
      const workspaces = new Set<string>();
      const expired = this.db.prepare(`SELECT ${columns} FROM device_commands WHERE status IN ('pending','acknowledged') AND expires_at<=?`).all(now) as unknown as Command[];
      for (const command of expired) {
        this.db.prepare("UPDATE device_commands SET status='timed-out',completed_at=? WHERE id=?").run(now, command.id);
        this.audit({ id: 'system:mqtt', workspaceId: command.workspaceId } as User, 'device.command.expired', command.id, 'timed-out');
        workspaces.add(command.workspaceId);
      }
      const stale = this.db.prepare("UPDATE devices SET connection_state='stale',availability='unknown',health='unknown' WHERE connection_state='online' AND last_seen_at<=? RETURNING workspace_id").all(now - 30_000);
      for (const device of stale) workspaces.add(String(device.workspace_id));
      return workspaces;
    });
    for (const workspaceId of changed) this.emit('change', workspaceId);
  }
  recover(): void {
    // A restart ends prior heartbeat validity; downtime is unobserved.
    this.db.prepare('UPDATE device_online_spans SET end_at=MAX(start_at,?) WHERE end_at>?').run(Date.now(), Date.now());
    this.db.prepare("UPDATE devices SET connection_state='stale',availability='unknown',health='unknown' WHERE connection_state='online'").run();
    this.sweep();
  }
}
