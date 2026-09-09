import type { ConfigurationStore } from './configuration.js';
import type { Permission } from './permissions.js';
import type { User } from './types.js';
import type { DatabaseSync } from 'node:sqlite';
import type { AnalyticsStore, DataSource } from './devices/analytics.js';
import type { Device } from './devices/types.js';
import { RegistryError } from './devices/types.js';
import { analyticsFilters } from './devices/analytics.js';
export interface OrderReport { orderId: string; transactionId: string; amountMinor: number; currency: string; paidAt: number; photoCount: number; photos: string[]; pricing?: {versionId:string;packageId:string}; }
export interface Order extends OrderReport { pricingSnapshot: {versionId:string;packageId:string;packageName:string;copies:number;priceMinor:number;currency:string;reportedAmountMinor:number}|null; deviceId: string; deviceName: string; serial: string; locationId: string; source: DataSource; receivedAt: number; photoStates: Record<number,'pending'|'deleted'>; collectionState?: 'pending'|'deleted'; }
const columns = `o.order_id AS orderId,o.device_id AS deviceId,o.device_name AS deviceName,o.device_serial AS serial,o.location_id AS locationId,o.transaction_id AS transactionId,o.photo_count AS photoCount,o.photos_json AS photos,p.amount_minor AS amountMinor,p.currency,p.occurred_at AS paidAt,p.source,o.received_at AS receivedAt,o.pricing_snapshot_json AS pricingSnapshot,o.pricing_report_json AS pricing`;
const joins = `device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id`;
function decode(row: unknown): Order { const value = row as Order & { photos: string;pricingSnapshot:string;pricing:string }; return {...value, photoStates:{}, pricingSnapshot:JSON.parse(value.pricingSnapshot),pricing:JSON.parse(value.pricing)??undefined, photos: JSON.parse(value.photos) as string[]}; }
export class OrderStore {
  private invalidatePhoto: (key:string)=>void=()=>{};
  setPhotoInvalidator(invalidate:(key:string)=>void):void {this.invalidatePhoto=invalidate;}
  constructor(private readonly db: DatabaseSync, private readonly analytics: AnalyticsStore, private readonly audit: (actor: User, action: string, target: string, outcome: string)=>void, private readonly authorize: (actor: User, permission: Permission, locationId?: string)=>void = actor => { if(actor.role!=='admin') throw new RegistryError(403,'Administrator role required'); }, private readonly configuration?:ConfigurationStore) {}
  // Caller supplies the telemetry transaction, so order, payment and message dedupe commit together.
  ingest(device: Pick<Device,'id'|'workspaceId'>, event: OrderReport, source: DataSource, now: number): boolean {
    const prefix = `${device.workspaceId}/${device.id}/${event.orderId}/`;
    if (event.photos.some(key => !key.startsWith(prefix))) throw new Error('Photo key must belong to this device and order');
    const old = this.db.prepare(`SELECT ${columns} FROM ${joins} WHERE o.workspace_id=? AND o.order_id=?`).get(device.workspaceId,event.orderId);
    if (old) {
      const order = decode(old);
      if (order.deviceId!==device.id || order.transactionId!==event.transactionId || order.amountMinor!==event.amountMinor || order.currency!==event.currency || order.paidAt!==event.paidAt || order.source!==source || order.photoCount!==event.photoCount) throw new Error('Conflicting order report');
      if(order.pricing?.versionId!==event.pricing?.versionId||order.pricing?.packageId!==event.pricing?.packageId)throw new Error('Conflicting order pricing');
      if(this.db.prepare('SELECT 1 FROM order_collection_deletions WHERE workspace_id=? AND order_id=?').get(device.workspaceId,event.orderId)) return false;
      if (event.photos.some((key,index)=>index<order.photos.length && key!==order.photos[index])) throw new Error('Conflicting order photos');
      if (event.photos.length<=order.photos.length) return false;
      this.db.prepare('UPDATE device_orders SET photos_json=?,updated_at=? WHERE workspace_id=? AND order_id=?').run(JSON.stringify(event.photos),now,device.workspaceId,event.orderId);
      return true;
    }
    const pricing=this.configuration?.snapshotForOrder(device,source,event.pricing,event.paidAt)??null;
    this.analytics.payment(device,{transactionId:event.transactionId,amountMinor:event.amountMinor,currency:event.currency,occurredAt:event.paidAt},source,now);
    const locationId=this.db.prepare('SELECT location_id FROM reported_payments WHERE workspace_id=? AND transaction_id=?').get(device.workspaceId,event.transactionId)?.location_id;
    if(typeof locationId!=='string') throw new Error('Invalid order payment');
    const identity=this.db.prepare('SELECT name,serial FROM devices WHERE workspace_id=? AND id=? AND location_id=?').get(device.workspaceId,device.id,locationId)
      ?? this.db.prepare('SELECT device_name AS name,device_serial AS serial FROM device_ownership_history WHERE workspace_id=? AND device_id=? AND location_id=? ORDER BY CASE WHEN start_at<=? THEN 0 ELSE 1 END,start_at DESC LIMIT 1').get(device.workspaceId,device.id,locationId,event.paidAt);
    if(!identity) throw new Error('Invalid order device');
    this.db.prepare('INSERT INTO device_orders(workspace_id,order_id,device_id,transaction_id,photo_count,photos_json,received_at,updated_at,location_id,device_name,device_serial,pricing_snapshot_json,pricing_report_json) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)').run(device.workspaceId,event.orderId,device.id,event.transactionId,event.photoCount,JSON.stringify(event.photos),now,now,locationId,identity.name,identity.serial,JSON.stringify(pricing?{...pricing,reportedAmountMinor:event.amountMinor}:null),JSON.stringify(event.pricing??null));
    return true;
  }
  get(workspaceId: string, orderId: string, locationIds: readonly string[] | null = null): Order {
    const locations=locationIds===null?null:JSON.stringify(locationIds);
    const row=this.db.prepare(`SELECT ${columns} FROM ${joins} WHERE o.workspace_id=? AND o.order_id=? AND (? IS NULL OR o.location_id IN (SELECT value FROM json_each(?)))`).get(workspaceId,orderId,locations,locations);
    if(!row) throw new RegistryError(404,'Order not found'); return this.withPhotoStates(workspaceId,decode(row));
  }
  private withPhotoStates(workspaceId: string, order: Order): Order {
    for(const row of this.db.prepare('SELECT photo_index,status FROM order_photo_deletions WHERE workspace_id=? AND order_id=?').all(workspaceId,order.orderId)) order.photoStates[Number(row.photo_index)]=row.status as 'pending'|'deleted';
    const collection=this.db.prepare('SELECT status FROM order_collection_deletions WHERE workspace_id=? AND order_id=?').get(workspaceId,order.orderId);
    if(collection) order.collectionState=collection.status as 'pending'|'deleted';
    return order;
  }
  photo(workspaceId: string,orderId: string,index: number,allowDeleted=false,locationIds: readonly string[] | null = null) {
    const order=this.get(workspaceId,orderId,locationIds),key=order.photos[index];
    if(!Number.isInteger(index)||index<0||!key) throw new RegistryError(404,'Photo not found');
    if(!key.startsWith(`${workspaceId}/${order.deviceId}/${orderId}/`)) throw new RegistryError(403,'Photo does not belong to this order');
    if(!allowDeleted && (order.photoStates[index] || order.collectionState)) throw new RegistryError(410,'Photo removed or awaiting deletion');
    return {key,status:order.photoStates[index]};
  }
  private transaction<T>(operation:()=>T):T {
    this.db.exec('BEGIN IMMEDIATE');
    try{const result=operation();this.db.exec('COMMIT');return result;}
    catch(error){this.db.exec('ROLLBACK');throw error;}
  }
  beginDelete(actor: User,orderId: string,index: number) {
    return this.transaction(()=>{
      this.authorize(actor,'photo.delete',this.get(actor.workspaceId,orderId).locationId);
      const photo=this.photo(actor.workspaceId,orderId,index,true);
      if(photo.status)return photo;
      this.db.prepare("INSERT INTO order_photo_deletions(workspace_id,order_id,photo_index,status,actor_id,requested_at) VALUES (?,?,?,'pending',?,?)").run(actor.workspaceId,orderId,index,actor.id,Date.now());
      this.invalidatePhoto(photo.key);
      this.audit(actor,'order.photo.delete.requested',`${orderId}:${index}`,'pending');
      return {...photo,status:'pending' as const};
    });
  }
  finishDelete(actor: User,orderId: string,index: number) {
    this.transaction(()=>{
      this.authorize(actor,'photo.delete',this.get(actor.workspaceId,orderId).locationId);
      const changed=this.db.prepare("UPDATE order_photo_deletions SET status='deleted',deleted_at=? WHERE workspace_id=? AND order_id=? AND photo_index=? AND status='pending'").run(Date.now(),actor.workspaceId,orderId,index);
      if(changed.changes)this.audit(actor,'order.photo.deleted',`${orderId}:${index}`,'succeeded');
    });
  }
  beginCollectionDelete(actor: User,orderId: string) {
    return this.transaction(()=>this.beginCollectionDeleteInTransaction(actor,orderId));
  }
  /** Caller must own the SQLite transaction (retention checks and tombstone commit together). */
  beginCollectionDeleteInTransaction(actor:User,orderId:string) {
      const order=this.get(actor.workspaceId,orderId);
      this.authorize(actor,'photo.delete',order.locationId);
      if(order.collectionState)return order;
      const now=Date.now();
      this.db.prepare("INSERT INTO order_collection_deletions(workspace_id,order_id,status,actor_id,requested_at) VALUES (?,?,'pending',?,?)").run(actor.workspaceId,orderId,actor.id,now);
      order.photos.forEach((_,index)=>this.db.prepare("INSERT OR IGNORE INTO order_photo_deletions(workspace_id,order_id,photo_index,status,actor_id,requested_at) VALUES (?,?,?,'pending',?,?)").run(actor.workspaceId,orderId,index,actor.id,now));
      for(const key of order.photos)this.invalidatePhoto(key);
      this.audit(actor,'order.collection.delete.requested',orderId,'pending');
      return this.get(actor.workspaceId,orderId);
  }
  finishCollectionDelete(actor: User,orderId: string) {
    this.transaction(()=>{
      const order=this.get(actor.workspaceId,orderId);
      this.authorize(actor,'photo.delete',order.locationId);
      if(order.photos.some((_,index)=>order.photoStates[index]!=='deleted'))throw new RegistryError(409,'Collection deletion is incomplete');
      const changed=this.db.prepare("UPDATE order_collection_deletions SET status='deleted',deleted_at=? WHERE workspace_id=? AND order_id=? AND status='pending'").run(Date.now(),actor.workspaceId,orderId);
      if(changed.changes)this.audit(actor,'order.collection.deleted',orderId,'succeeded');
    });
  }
  list(workspaceId: string, input: Record<string,unknown>, now=Date.now(), locationIds: readonly string[] | null = null) {
    const filters=analyticsFilters({...input,source:input.source||'device'},now);
    const q=input.q===undefined?'':input.q;
    const pageValue=input.page===undefined?'1':input.page;
    if(typeof q!=='string'||q.length>100||typeof pageValue!=='string'||!/^[1-9][0-9]{0,5}$/.test(pageValue)) throw new RegistryError(422,'Invalid order filter');
    const page=Number(pageValue), photosOnly=input.photosOnly===true;
    const locations=locationIds===null?null:JSON.stringify(locationIds);
    const where=`o.workspace_id=? AND (? IS NULL OR o.location_id IN (SELECT value FROM json_each(?))) AND p.source=? AND p.currency=? AND p.occurred_at>=? AND p.occurred_at<? AND (?='' OR o.device_id=?) AND (?='' OR instr(lower(o.order_id || ' ' || o.device_id || ' ' || o.device_name || ' ' || o.device_serial),lower(?))>0) AND (?=0 OR (o.photo_count>0 AND NOT EXISTS (SELECT 1 FROM order_collection_deletions c WHERE c.workspace_id=o.workspace_id AND c.order_id=o.order_id AND c.status='deleted')))`;
    const args=[workspaceId,locations,locations,filters.source,filters.currency,filters.start,filters.end,filters.deviceId,filters.deviceId,q,q,Number(photosOnly)];
    const total=Number(this.db.prepare(`SELECT COUNT(*) AS total FROM ${joins} WHERE ${where}`).get(...args)!.total);
    const pages=Math.max(1,Math.ceil(total/50)); if(page>pages) throw new RegistryError(422,'Order page out of range');
    const rows=this.db.prepare(`SELECT ${columns} FROM ${joins} WHERE ${where} ORDER BY p.occurred_at DESC,o.order_id LIMIT 50 OFFSET ?`).all(...args,(page-1)*50).map(row=>this.withPhotoStates(workspaceId,decode(row)));
    return {rows,total,pages,page,filters,q};
  }
}
