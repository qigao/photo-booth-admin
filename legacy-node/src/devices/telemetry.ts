import type { CustomerPrintStore } from '../customer-print.js';
import type { ConfigurationStore, ConfigurationReceipt } from '../configuration.js';
import type { SuppliesStore } from '../supplies.js';
import type { OrderStore, OrderReport } from '../orders.js';
import type { AnalyticsStore, DataSource, PaymentReport, RefundReport } from './analytics.js';
import type { DatabaseSync } from 'node:sqlite';
import type { PrintJobStore } from '../print-jobs.js';
import { randomUUID } from 'node:crypto';
import { EventEmitter } from 'node:events';
import type { Permission } from '../permissions.js';
import type { OrderWorkflowStore } from '../order-workflows.js';
import type { User } from '../types.js';
import type { Device, DeviceCapability, DeviceComponents } from './types.js';
import { RegistryError } from './types.js';

export interface Command {
  id: string; deviceId: string; workspaceId: string; actorId: string;
  createdAt: number; expiresAt: number; status: 'pending' | 'acknowledged' | 'succeeded' | 'failed' | 'timed-out';
  acknowledgedAt: number | null; completedAt: number | null; message: string | null;
  type: 'diagnostic' | DeviceCapability; orderId: string | null; reason: string | null;
}
export interface TrafficEntry {
  sequence: number; at: number; workspaceId: string; deviceId: string; deviceName: string;
  direction: 'RX' | 'TX'; type: string; summary: string;
}
const columns = `id,device_id AS deviceId,workspace_id AS workspaceId,actor_id AS actorId,
 created_at AS createdAt,expires_at AS expiresAt,status,acknowledged_at AS acknowledgedAt,completed_at AS completedAt,message,type,order_id AS orderId,reason`;
const uuid = (value: unknown): value is string => typeof value === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value);
type Event = { v: 1; id: string } & (
  { type: 'heartbeat'; availability: string; health: string; firmware: string; config: string; capabilities?: DeviceCapability[]; components?: DeviceComponents; printProtocol?:1; configCapabilities?: string[] }
  | ({ type: 'order' } & OrderReport)
  | ({ type: 'payment' } & PaymentReport)
  | { type: 'payment.request'; orderId: string; provider: 'alipay' | 'wechat' | 'paypal'; requestKey: string }
  | ({ type: 'refund' } & RefundReport)
  | { type:'supplies';loadId:string;sequence:number;paperRemaining:number;ribbonRemaining:number;printCounter:number;occurredAt:number }
  | ({ type:'configuration' } & ConfigurationReceipt)
  | { type: 'offline' }
  | { type: 'ack'; commandId: string }
  | { type: 'result'; commandId: string; outcome: 'succeeded' | 'failed'; message: string }
  | { type: 'fulfillment'; orderId: string; operationId: string; stage: 'capture' | 'upload' | 'print'; status: 'queued' | 'running' | 'succeeded' | 'failed'; sequence: number; occurredAt: number; message: string; supplyLoadId?:string;printedCopies?:number;wastedCopies?:number }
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
    if (e.components !== undefined) {
      keys.push('components');
      valid &&= !!e.components && typeof e.components==='object' && !Array.isArray(e.components)
        && Object.entries(e.components).every(([key,value])=>['printer','camera','paper','upload'].includes(key) && (key==='paper'?['ready','empty','unknown']:['healthy','fault','unknown']).includes(String(value)) && typeof value==='string');
    }
    if(e.printProtocol!==undefined){keys.push('printProtocol');valid &&= e.printProtocol===1;}
    if(e.configCapabilities!==undefined) {
      keys.push('configCapabilities');valid &&= Array.isArray(e.configCapabilities) && e.configCapabilities.length<=2 && e.configCapabilities.every(v=>v==='config-apply'||v==='config-rollback') && new Set(e.configCapabilities).size===e.configCapabilities.length;
    }
    if (e.capabilities !== undefined) {
      keys.push('capabilities');
      valid &&= Array.isArray(e.capabilities) && e.capabilities.length <= 2 && e.capabilities.every(capability => capability === 'retry-upload' || capability === 'reprint') && new Set(e.capabilities).size === e.capabilities.length;
    }
  } else if (e.type === 'payment.request') {
    keys = keys.concat(['orderId', 'provider', 'requestKey']);
    valid &&= uuid(e.orderId) && uuid(e.requestKey) && typeof e.provider === 'string' && ['alipay', 'wechat', 'paypal'].includes(e.provider);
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
    if(e.pricing!==undefined) {
      keys.push('pricing');const pricing=e.pricing as Record<string,unknown>;valid &&= !!pricing && typeof pricing==='object' && !Array.isArray(pricing) && uuid(pricing.versionId) && typeof pricing.packageId==='string' && /^[a-zA-Z0-9_-]{1,64}$/.test(pricing.packageId) && Object.keys(pricing).length===2;
    }
  } else if(e.type==='configuration') {
    keys=keys.concat(['deploymentId','versionId','expectedVersionId','sequence','status','occurredAt','message']);
    valid &&= uuid(e.deploymentId) && uuid(e.versionId) && (e.expectedVersionId===null || (typeof e.expectedVersionId==='string' && e.expectedVersionId.length>0 && e.expectedVersionId.length<=64)) && Number.isSafeInteger(e.sequence) && Number(e.sequence)>=0 && Number(e.sequence)<=1000000000 && ['acknowledged','applied','failed'].includes(String(e.status)) && Number.isSafeInteger(e.occurredAt) && Number(e.occurredAt)>=0 && typeof e.message==='string' && e.message.length<=500;
  } else if (e.type === 'supplies') {
    keys=keys.concat(['loadId','sequence','paperRemaining','ribbonRemaining','printCounter','occurredAt']);
    valid &&= uuid(e.loadId) && ['sequence','paperRemaining','ribbonRemaining','printCounter','occurredAt'].every(key=>typeof e[key]==='number'&&Number.isSafeInteger(e[key])&&Number(e[key])>=0)
      && Number(e.sequence)<=1000000000 && Number(e.printCounter)<=1000000000 && Number(e.paperRemaining)<=1000000 && Number(e.ribbonRemaining)<=1000000;
  } else if (e.type === 'fulfillment') {
    keys = keys.concat(['orderId', 'operationId', 'stage', 'status', 'sequence', 'occurredAt', 'message']);
    valid &&= uuid(e.orderId) && uuid(e.operationId) && typeof e.stage === 'string' && ['capture', 'upload', 'print'].includes(e.stage)
      && typeof e.status === 'string' && ['queued', 'running', 'succeeded', 'failed'].includes(e.status) && Number.isSafeInteger(e.sequence) && Number(e.sequence) >= 0
      && Number.isSafeInteger(e.occurredAt) && Number(e.occurredAt) >= 0 && typeof e.message === 'string' && !!e.message.trim() && e.message.length <= 500;
    for(const field of ['supplyLoadId','printedCopies','wastedCopies'])if(e[field]!==undefined) {
      keys.push(field);valid &&= e.stage==='print' && (e.status==='succeeded'||e.status==='failed');
      valid &&= field==='supplyLoadId'?uuid(e[field]):typeof e[field]==='number'&&Number.isSafeInteger(e[field])&&Number(e[field])>=0&&Number(e[field])<=1000;
    }
    if(e.status==='succeeded'&&e.printedCopies!==undefined)valid &&= Number(e.printedCopies)>0;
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
  constructor(private readonly db: DatabaseSync, private readonly audit: (actor: User, action: string, target: string, outcome: string) => void, private readonly analytics: AnalyticsStore, private readonly orders: OrderStore, private readonly authorize: (actor: User, permission: Permission, locationId?: string)=>void = actor => { if(actor.role!=='admin') throw new RegistryError(403,'Administrator role required'); }, private readonly workflow?: OrderWorkflowStore, private readonly supplies?: SuppliesStore, private readonly configuration?: ConfigurationStore, private readonly printJobs?:PrintJobStore, private readonly customerPrint?:CustomerPrintStore) { super(); }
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
    if(this.db.prepare('SELECT 1 FROM device_event_quarantine WHERE device_id=? AND event_id=? AND workspace_id=?').get(device.id,event.id,device.workspaceId)) {
      this.appendTraffic(device,'RX',event.type,'Event quarantined: ownership review required');return;
    }
    if(!applied){this.appendTraffic(device,'RX',event.type,'Event ignored: duplicate or unavailable');return;}
    // Only controlled protocol fields. Never retain CONNECT, raw payloads, firmware or free-text results.
    const summary = event.type === 'order' ? `${event.currency} ${(event.amountMinor / 100).toFixed(2)} · ${event.photoCount} photos · order received` : (event.type === 'payment' || event.type === 'refund') ? `${event.currency} ${(event.amountMinor / 100).toFixed(2)} · reported ${event.type}` : event.type === 'heartbeat' ? `${event.availability} · ${event.health}`
      : event.type==='payment.request' ? 'Simulated payment requested' : event.type==='configuration' ? `Configuration ${event.status}` : event.type==='supplies' ? 'Consumables observation received' : event.type === 'offline' ? 'Offline message accepted' : event.type === 'fulfillment' ? `${event.stage} · ${event.status}`
      : `${event.commandId} · ${event.type === 'ack' ? 'acknowledged' : event.outcome}`;
    this.appendTraffic(device, 'RX', event.type, `${summary}${applied ? '' : ' · duplicate ignored'}`);
  }
  forwarded(device: Device, command: Pick<Command, 'id' | 'type'> | string): void {
    const id = typeof command === 'string' ? command : command.id;
    const type = typeof command === 'string' ? 'diagnostic' : command.type;
    if (uuid(id)) this.appendTraffic(device, 'TX', type, `${id} · forwarded, awaiting device result`);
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
      if (existing) {
        if (existing.type !== 'diagnostic' || existing.orderId !== null || existing.reason !== null) throw new RegistryError(409, 'Conflicting diagnostic command request');
        return existing;
      }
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
  private fulfillmentContext(actor: User, orderId: string, type: DeviceCapability) {
    if (!uuid(orderId) || (type !== 'retry-upload' && type !== 'reprint')) throw new RegistryError(422, 'Invalid fulfillment command');
    const order = this.orders.get(actor.workspaceId, orderId);
    if(type==='reprint'&&this.printJobs?.summary(actor.workspaceId,orderId))throw new RegistryError(409,'Use the managed print job to print remaining copies');
    if(type==='reprint'&&this.db.prepare("SELECT 1 FROM refund_requests WHERE workspace_id=? AND order_id=? AND status IN ('requested','approved','processing','succeeded')").get(actor.workspaceId,orderId))throw new RegistryError(409,'Printing is on refund hold');
    this.authorize(actor, 'order.manage', order.locationId);
    const device = this.db.prepare('SELECT credential_status,location_id,capabilities_json,lifecycle_state,ownership_started_at FROM devices WHERE workspace_id=? AND id=? AND deleted_at IS NULL').get(actor.workspaceId, order.deviceId);
    if (!device) throw new RegistryError(409, 'Order device is no longer available');
    if (String(device.location_id) !== order.locationId) throw new RegistryError(409, 'Device has moved since this order');
    return {order,device};
  }
  assertFulfillmentEligible(actor: User, orderId: string, type: DeviceCapability, now = Date.now(), simulation = false): void {
    const {order,device} = this.fulfillmentContext(actor, orderId, type);
    if (device.lifecycle_state === 'disabled') throw new RegistryError(409, 'Order device is disabled');
    // Lifecycle cutover advances this authoritative boundary even when a device
    // returns to the same workspace and location. Legacy custody begins at zero.
    if (order.receivedAt < Number(device.ownership_started_at)) throw new RegistryError(409, 'Device ownership has changed since this order');
    if (order.source === 'simulation' && !simulation) throw new RegistryError(409, 'Simulation orders require an active simulation');
    let capabilities: unknown = [];
    try { capabilities = JSON.parse(String(device.capabilities_json)); } catch { /* reject below */ }
    if (!Array.isArray(capabilities) || !capabilities.includes(type)) throw new RegistryError(409, 'Device does not advertise this capability');
    if (device.credential_status !== 'active' && !simulation) throw new RegistryError(409, 'Issue a device credential first');
    if (this.db.prepare("SELECT 1 FROM device_commands WHERE device_id=? AND status IN ('pending','acknowledged') AND expires_at>?").get(order.deviceId, now)) throw new RegistryError(409, 'A device command is already in progress');
  }
  fulfillmentCommand(actor: User, orderId: string, type: DeviceCapability, requestKey: unknown, reason: unknown, now = Date.now(), simulation = false): Command {
    if (!uuid(requestKey) || !uuid(orderId) || (type !== 'retry-upload' && type !== 'reprint')) throw new RegistryError(422, 'Invalid fulfillment command');
    if (typeof reason !== 'string' || !reason.trim() || reason.length > 500) throw new RegistryError(422, 'Reason must contain 1–500 characters');
    const normalizedReason = reason.trim();
    const result = this.transaction(() => {
      const {order} = this.fulfillmentContext(actor, orderId, type);
      const existing = this.db.prepare(`SELECT ${columns} FROM device_commands WHERE workspace_id=? AND device_id=? AND request_key=?`).get(actor.workspaceId, order.deviceId, requestKey) as unknown as Command | undefined;
      if (existing) {
        if (existing.type !== type || existing.orderId !== orderId || existing.reason !== normalizedReason) throw new RegistryError(409, 'Conflicting fulfillment command request');
        return existing;
      }
      this.assertFulfillmentEligible(actor, orderId, type, now, simulation);
      const id = randomUUID();
      this.db.prepare("INSERT INTO device_commands(id,device_id,workspace_id,actor_id,request_key,created_at,expires_at,status,type,order_id,reason) VALUES (?,?,?,?,?,?,?,'pending',?,?,?)")
        .run(id, order.deviceId, actor.workspaceId, actor.id, requestKey, now, now + 30_000, type, orderId, normalizedReason);
      this.audit(actor, 'device.command.created', id, 'pending');
      return this.commands(actor.workspaceId, order.deviceId).find(command => command.id === id)!;
    });
    this.emit('change', actor.workspaceId);
    this.emit('command', result);
    return result;
  }
  ingest(device: Pick<Device, 'id' | 'workspaceId'>, value: unknown, now = Date.now(), source: DataSource = 'device'): boolean {
    const event = parseEvent(value);
    if ((event.type === 'payment' || event.type === 'refund') && event.occurredAt > now + 300000) throw new Error('Payment time is in the future');
    if(event.type==='configuration' && event.occurredAt>now+300000)throw new Error('Configuration receipt time is in the future');
    if(event.type==='supplies' && event.occurredAt>now+300000)throw new Error('Supply observation time is in the future');
    if (event.type === 'order' && event.paidAt > now + 300000) throw new Error('Payment time is in the future');
    const changed = this.transaction(() => {
      const registered = this.db.prepare('SELECT deleted_at,location_id,ownership_started_at,lifecycle_state FROM devices WHERE id=? AND workspace_id=?').get(device.id, device.workspaceId);
      if (!registered) throw new Error('Invalid device');
      if (registered.deleted_at !== null || registered.lifecycle_state === 'disabled') return false;
      const inserted = this.db.prepare('INSERT OR IGNORE INTO device_events(device_id,event_id,received_at) VALUES (?,?,?)').run(device.id, event.id, now);
      if (!inserted.changes) return false;
      const cutoff=Number(registered.ownership_started_at);
      let quarantineReason:string|null=null;
      const eventTime=event.type==='order'?event.paidAt:['payment','refund','fulfillment'].includes(event.type)?(event as PaymentReport).occurredAt:null;
      if(cutoff>0 && eventTime!==null && eventTime<cutoff)quarantineReason='Event precedes current ownership cutoff';
      // An already recorded payment fixes historical ownership within this dealer.
      if(quarantineReason && (event.type==='order'||event.type==='payment'||event.type==='refund')) {
        const originalId=event.type==='refund'?event.paymentTransactionId:event.transactionId;
        if(this.db.prepare('SELECT 1 FROM reported_payments WHERE workspace_id=? AND device_id=? AND transaction_id=?').get(device.workspaceId,device.id,originalId))quarantineReason=null;
      }
      if(event.type==='order' || event.type==='payment') {
        if(this.db.prepare('SELECT 1 FROM reported_payments WHERE device_id=? AND workspace_id<>? AND transaction_id=?').get(device.id,device.workspaceId,event.transactionId))quarantineReason='Transaction belongs to a previous owner';
        if(event.type==='order' && this.db.prepare('SELECT 1 FROM device_orders WHERE device_id=? AND workspace_id<>? AND order_id=?').get(device.id,device.workspaceId,event.orderId))quarantineReason='Order belongs to a previous owner';
      }
      if(cutoff>0 && event.type==='refund' && !this.db.prepare('SELECT 1 FROM reported_payments WHERE device_id=? AND workspace_id=? AND transaction_id=?').get(device.id,device.workspaceId,event.paymentTransactionId))quarantineReason='Original payment unavailable in current ownership';
      const managedPrintReceipt = event.type === 'fulfillment' && event.stage === 'print' && this.printJobs?.acceptsReceipt(device,event.orderId,event.operationId,source);
      if(cutoff>0 && event.type==='fulfillment' && !managedPrintReceipt && !this.db.prepare('SELECT 1 FROM device_orders WHERE device_id=? AND workspace_id=? AND order_id=?').get(device.id,device.workspaceId,event.orderId))quarantineReason='Original order unavailable in current ownership';
      // Returning to the same dealer creates a new custody epoch. Workspace equality
      // alone cannot authorize new receipts against facts from its earlier tenure.
      const arrival=this.db.prepare("SELECT MAX(completed_at) AS cutoff FROM device_transfers WHERE device_id=? AND target_workspace_id=? AND status='completed'").get(device.id,device.workspaceId)?.cutoff;
      if(typeof arrival==='number') {
        let original:Record<string,unknown>|undefined;
        if(event.type==='order'||event.type==='payment'||event.type==='refund') {
          const id=event.type==='refund'?event.paymentTransactionId:event.transactionId;
          original=this.db.prepare('SELECT received_at FROM reported_payments WHERE workspace_id=? AND device_id=? AND transaction_id=?').get(device.workspaceId,device.id,id);
        }else if(event.type==='fulfillment')original=this.db.prepare('SELECT received_at FROM device_orders WHERE workspace_id=? AND device_id=? AND order_id=?').get(device.workspaceId,device.id,event.orderId);
        // Equal millisecond boundaries are ambiguous and are isolated conservatively.
        if(original && Number(original.received_at)<=arrival)quarantineReason='Original fact belongs to an earlier custody epoch';
      }
      if(quarantineReason) {
        const payload=JSON.stringify(event);
        if(Buffer.byteLength(payload)>8192 || Number(this.db.prepare('SELECT COUNT(*) n FROM device_event_quarantine WHERE device_id=?').get(device.id)!.n)>=1000)throw new Error('Device quarantine capacity exceeded');
        this.db.prepare('INSERT INTO device_event_quarantine(device_id,workspace_id,location_id,event_id,received_at,source,reason,payload) VALUES (?,?,?,?,?,?,?,?)').run(device.id,device.workspaceId,String(registered.location_id),event.id,now,source,quarantineReason,payload);
        this.audit({id:'system:mqtt',workspaceId:device.workspaceId} as User,'device.event.quarantined',event.id,quarantineReason);
        return false;
      }
      if(event.type==='payment.request') {
        if(!this.customerPrint)throw new Error('Payment requests unavailable');
        this.customerPrint.requestDevicePayment(device,event.orderId,event.provider,event.requestKey,source);
        return true;
      }
      if(event.type==='configuration') {if(!this.configuration)throw new Error('Configuration tracking unavailable');return this.configuration.receipt(device,event,source,now);}
      if(event.type==='supplies') {if(!this.supplies)throw new Error('Supplies tracking unavailable');return this.supplies.ingestReport(device,event,source,now);}
      if (event.type === 'order') return this.orders.ingest(device, event, source, now);
      if (event.type === 'refund') return this.analytics.refund(device, event, source, now);
      if (event.type === 'payment') return this.analytics.payment(device, event, source, now);
      if (event.type === 'fulfillment') {
        if (!this.workflow) throw new Error('Fulfillment workflow unavailable');
        if (this.orders.get(device.workspaceId, event.orderId).source !== source) throw new Error('Fulfillment source does not match order');
        const accepted=this.workflow.ingestFulfillment(device, event, now);
        if(accepted&&event.stage==='print')this.printJobs?.ingest(device,event,source,now);
        if(event.stage==='print' && this.supplies) {
          // Rejected older states still prove when the operation began.
          const started=Number(this.db.prepare('SELECT MIN(occurred_at) AS started FROM order_fulfillment_events WHERE workspace_id=? AND device_id=? AND order_id=? AND operation_id=?').get(device.workspaceId,device.id,event.orderId,event.operationId)!.started);
          if(accepted && (event.status==='succeeded'||event.status==='failed'))this.supplies.ingestPrint(device,event,source,started,now);
          this.supplies.reconcileOperationStart(device,event.operationId,source,started,now);
        }
        return accepted;
      }
      if (event.type === 'heartbeat') {
        this.db.prepare('UPDATE devices SET print_protocol=? WHERE id=?').run(event.printProtocol??0,device.id);
        this.analytics.heartbeat(device, event.health, source, now);
        this.db.prepare('UPDATE devices SET config_capabilities_json=? WHERE id=?').run(JSON.stringify(event.configCapabilities??[]),device.id);
        this.db.prepare('UPDATE devices SET components_json=?,components_seen_at=?,observation_source=? WHERE id=?').run(JSON.stringify(event.components??{}),now,source,device.id);
        if (event.capabilities === undefined) this.db.prepare("UPDATE devices SET last_seen_at=?,connection_state='online',availability=?,health=?,firmware_version=?,config_version=? WHERE id=?").run(now, event.availability, event.health, event.firmware, event.config, device.id);
        else this.db.prepare("UPDATE devices SET last_seen_at=?,connection_state='online',availability=?,health=?,firmware_version=?,config_version=?,capabilities_json=? WHERE id=?").run(now, event.availability, event.health, event.firmware, event.config, JSON.stringify(event.capabilities), device.id);
      } else if (event.type === 'offline') {
        this.analytics.offline(device.id, now);
        this.db.prepare("UPDATE devices SET connection_state='offline',availability='unknown',health='unknown' WHERE id=?").run(device.id);
      } else {
        const command = this.db.prepare(`SELECT ${columns} FROM device_commands WHERE id=? AND device_id=? AND workspace_id=?`).get(event.commandId, device.id, device.workspaceId) as unknown as Command | undefined;
        if (!command) throw new Error('Invalid command');
        if (command.orderId && this.orders.get(device.workspaceId, command.orderId).source !== source) throw new Error('Command receipt source does not match order');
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
