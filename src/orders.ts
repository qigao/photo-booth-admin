import type { DatabaseSync } from 'node:sqlite';
import type { AnalyticsStore, DataSource } from './devices/analytics.js';
import type { Device } from './devices/types.js';
import { RegistryError } from './devices/types.js';
import { analyticsFilters } from './devices/analytics.js';
export interface OrderReport { orderId: string; transactionId: string; amountMinor: number; currency: string; paidAt: number; photoCount: number; photos: string[]; }
export interface Order extends OrderReport { deviceId: string; deviceName: string; serial: string; source: DataSource; receivedAt: number; }
const columns = `o.order_id AS orderId,o.device_id AS deviceId,d.name AS deviceName,d.serial,o.transaction_id AS transactionId,o.photo_count AS photoCount,o.photos_json AS photos,p.amount_minor AS amountMinor,p.currency,p.occurred_at AS paidAt,p.source,o.received_at AS receivedAt`;
const joins = `device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id JOIN devices d ON d.id=o.device_id AND d.workspace_id=o.workspace_id`;
function decode(row: unknown): Order { const value = row as Order & { photos: string }; return {...value, photos: JSON.parse(value.photos) as string[]}; }
export class OrderStore {
  constructor(private readonly db: DatabaseSync, private readonly analytics: AnalyticsStore) {}
  // Caller supplies the telemetry transaction, so order, payment and message dedupe commit together.
  ingest(device: Pick<Device,'id'|'workspaceId'>, event: OrderReport, source: DataSource, now: number): boolean {
    const prefix = `${device.workspaceId}/${device.id}/${event.orderId}/`;
    if (event.photos.some(key => !key.startsWith(prefix))) throw new Error('Photo key must belong to this device and order');
    const old = this.db.prepare(`SELECT ${columns} FROM ${joins} WHERE o.workspace_id=? AND o.order_id=?`).get(device.workspaceId,event.orderId);
    if (old) {
      const order = decode(old);
      if (order.deviceId!==device.id || order.transactionId!==event.transactionId || order.amountMinor!==event.amountMinor || order.currency!==event.currency || order.paidAt!==event.paidAt || order.source!==source || order.photoCount!==event.photoCount) throw new Error('Conflicting order report');
      if (event.photos.some((key,index)=>index<order.photos.length && key!==order.photos[index])) throw new Error('Conflicting order photos');
      if (event.photos.length<=order.photos.length) return false;
      this.db.prepare('UPDATE device_orders SET photos_json=?,updated_at=? WHERE workspace_id=? AND order_id=?').run(JSON.stringify(event.photos),now,device.workspaceId,event.orderId);
      return true;
    }
    this.analytics.payment(device,{transactionId:event.transactionId,amountMinor:event.amountMinor,currency:event.currency,occurredAt:event.paidAt},source,now);
    this.db.prepare('INSERT INTO device_orders(workspace_id,order_id,device_id,transaction_id,photo_count,photos_json,received_at,updated_at) VALUES (?,?,?,?,?,?,?,?)').run(device.workspaceId,event.orderId,device.id,event.transactionId,event.photoCount,JSON.stringify(event.photos),now,now);
    return true;
  }
  get(workspaceId: string, orderId: string): Order {
    const row=this.db.prepare(`SELECT ${columns} FROM ${joins} WHERE o.workspace_id=? AND o.order_id=?`).get(workspaceId,orderId);
    if(!row) throw new RegistryError(404,'Order not found'); return decode(row);
  }
  list(workspaceId: string, input: Record<string,unknown>, now=Date.now()) {
    const filters=analyticsFilters({...input,source:input.source||'device'},now);
    const q=input.q===undefined?'':input.q;
    const pageValue=input.page===undefined?'1':input.page;
    if(typeof q!=='string'||q.length>100||typeof pageValue!=='string'||!/^[1-9][0-9]{0,5}$/.test(pageValue)) throw new RegistryError(422,'Invalid order filter');
    const page=Number(pageValue), photosOnly=input.photosOnly===true;
    const where=`o.workspace_id=? AND p.source=? AND p.currency=? AND p.occurred_at>=? AND p.occurred_at<? AND (?='' OR o.device_id=?) AND (?='' OR instr(lower(o.order_id || ' ' || o.device_id || ' ' || d.name || ' ' || d.serial),lower(?))>0) AND (?=0 OR o.photo_count>0)`;
    const args=[workspaceId,filters.source,filters.currency,filters.start,filters.end,filters.deviceId,filters.deviceId,q,q,Number(photosOnly)];
    const total=Number(this.db.prepare(`SELECT COUNT(*) AS total FROM ${joins} WHERE ${where}`).get(...args)!.total);
    const pages=Math.max(1,Math.ceil(total/50)); if(page>pages) throw new RegistryError(422,'Order page out of range');
    const rows=this.db.prepare(`SELECT ${columns} FROM ${joins} WHERE ${where} ORDER BY p.occurred_at DESC,o.order_id LIMIT 50 OFFSET ?`).all(...args,(page-1)*50).map(decode);
    return {rows,total,pages,page,filters,q};
  }
}
