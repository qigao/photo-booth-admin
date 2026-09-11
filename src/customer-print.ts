import { createHash, randomBytes, randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { Order, OrderStore } from './orders.js';
import type { OrderWorkflowStore } from './order-workflows.js';
import type { PrintJobStore } from './print-jobs.js';
import type { Permission } from './permissions.js';
import type { User } from './types.js';
import type { DataSource } from './devices/analytics.js';
import { RegistryError, type Device } from './devices/types.js';
import { simulatedPaymentChannel, type PaymentProvider } from './simulated-payment-channel.js';

type Identity = Pick<Device, 'id' | 'workspaceId'>;
type PrintSnapshot = { mode: 'immediate' | 'deferred'; copies: number; operatorId: string; ownershipStartedAt: number; locationId: string };
type PaymentRequest = { id: string; workspace_id: string; order_id: string; kind: 'customer' | 'automation' | 'device'; requester_id: string; request_key: string; actor_id: string; provider: PaymentProvider; amount_minor: number; currency: string; merchant_id: string; source: 'simulation'; status: 'pending' | 'confirmed' | 'failed' | 'expired'; expires_at: number };
type Customer = { id: string; csrf: string; expiresAt: number };
const hash = (value: string) => createHash('sha256').update(value).digest('hex');
const token = () => randomBytes(32).toString('base64url');
const tokenHash = (value: unknown) => typeof value === 'string' && /^[A-Za-z0-9_-]{43}$/.test(value) ? hash(value) : '';
const missing = () => new RegistryError(404, 'Album or code is unavailable');
const requestKey = (value: unknown): string => {
  if (typeof value !== 'string' || !/^[A-Za-z0-9:_-]{1,128}$/.test(value)) throw new RegistryError(422, 'Invalid request key');
  return value;
};

export class CustomerPrintStore {
  constructor(private readonly db: DatabaseSync, private readonly deps: {
    orders: OrderStore; workflows: OrderWorkflowStore; printJobs: PrintJobStore;
    user: (id: string) => User | null;
    authorize: (actor: User, permission: Permission, locationId?: string) => void;
    audit: (actor: User, action: string, target: string, outcome: string) => void;
  }) {}
  private tx<T>(fn: () => T): T {
    if (this.db.isTransaction) return fn();
    this.db.exec('BEGIN IMMEDIATE');
    try { const result = fn(); this.db.exec('COMMIT'); return result; }
    catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }
  private device(workspaceId: string, deviceId: string) {
    const value = this.db.prepare(`SELECT d.id,d.name,d.location_id,d.ownership_started_at,d.lifecycle_state,l.name AS location_name FROM devices d JOIN locations l ON l.id=d.location_id AND l.workspace_id=d.workspace_id WHERE d.id=? AND d.workspace_id=? AND d.deleted_at IS NULL AND l.deleted_at IS NULL`).get(deviceId, workspaceId);
    if (!value || value.lifecycle_state === 'disabled') throw missing();
    return value;
  }
  private snapshot(workspaceId: string, orderId: string): PrintSnapshot | null {
    const row = this.db.prepare('SELECT print_snapshot_json FROM device_orders WHERE workspace_id=? AND order_id=?').get(workspaceId, orderId);
    if (!row) throw missing();
    return JSON.parse(String(row.print_snapshot_json)) as PrintSnapshot | null;
  }
  private currentOrder(workspaceId: string, orderId: string): Order {
    const order = this.deps.orders.get(workspaceId, orderId);
    const device = this.device(workspaceId, order.deviceId), snapshot = this.snapshot(workspaceId, orderId);
    if (device.location_id !== order.locationId || order.receivedAt < Number(device.ownership_started_at)
      || (snapshot && (snapshot.ownershipStartedAt !== Number(device.ownership_started_at) || snapshot.locationId !== String(device.location_id)))) throw new RegistryError(409, 'Order device ownership changed');
    if (order.collectionState) throw new RegistryError(410, 'Album has been removed');
    return order;
  }
  private actor(id: string, workspaceId: string, locationId: string, permission: Permission = 'order.manage') {
    const user = this.deps.user(id);
    if (!user || user.mustChangePassword) throw new RegistryError(403, 'Operator is unavailable');
    const actor = { ...user, workspaceId };
    this.deps.authorize(actor, permission, locationId);
    return actor;
  }
  settings(actor: User, deviceId: string) {
    const device = this.device(actor.workspaceId, deviceId);
    this.deps.authorize(actor, 'device.read', String(device.location_id));
    const row = this.db.prepare('SELECT * FROM device_print_settings WHERE workspace_id=? AND device_id=? AND location_id=? AND ownership_started_at=?').get(actor.workspaceId, deviceId, device.location_id!, device.ownership_started_at!);
    return row ? { mode: row.mode as 'immediate' | 'deferred', copies: Number(row.copies), enabledPrinter: !!row.enabled_printer, revision: Number(row.revision) }
      : { mode: 'immediate' as const, copies: 2, enabledPrinter: false, revision: 0 };
  }
  saveSettings(actor: User, deviceId: string, input: { mode: unknown; copies: unknown; enabledPrinter: unknown; expectedRevision: unknown }) {
    return this.tx(() => {
      const device = this.device(actor.workspaceId, deviceId);
      this.deps.authorize(actor, 'device.configure', String(device.location_id));
      this.deps.authorize(actor, 'order.manage', String(device.location_id));
      if (!['immediate', 'deferred'].includes(String(input.mode)) || typeof input.mode !== 'string' || !Number.isInteger(input.copies) || Number(input.copies) < 1 || Number(input.copies) > 20 || typeof input.enabledPrinter !== 'boolean' || !Number.isInteger(input.expectedRevision)) throw new RegistryError(422, 'Invalid print settings');
      const old = this.settings(actor, deviceId);
      if (input.expectedRevision !== old.revision) throw new RegistryError(409, 'Print settings changed; refresh first');
      this.db.prepare(`INSERT INTO device_print_settings(workspace_id,device_id,mode,copies,enabled_printer,revision,operator_id,ownership_started_at,location_id) VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT(workspace_id,device_id) DO UPDATE SET mode=excluded.mode,copies=excluded.copies,enabled_printer=excluded.enabled_printer,revision=excluded.revision,operator_id=excluded.operator_id,ownership_started_at=excluded.ownership_started_at,location_id=excluded.location_id`).run(actor.workspaceId, deviceId, input.mode, Number(input.copies), Number(input.enabledPrinter), old.revision + 1, actor.id, device.ownership_started_at!, device.location_id!);
      if (!input.enabledPrinter) this.db.prepare('DELETE FROM customer_printer_codes WHERE workspace_id=? AND device_id=?').run(actor.workspaceId, deviceId);
      this.deps.audit(actor, 'device.print.settings', deviceId, 'succeeded');
      return this.settings(actor, deviceId);
    });
  }
  createCustomer() {
    if (Number(this.db.prepare('SELECT COUNT(*) AS n FROM customer_sessions WHERE revoked_at IS NULL AND expires_at>?').get(Date.now())!.n) >= 10000) throw new RegistryError(429, 'Customer session capacity reached');
    const id = randomUUID(), value = token(), csrf = token(), expiresAt = Date.now() + 7 * 86400000;
    this.db.prepare('INSERT INTO customer_sessions(id,token_hash,csrf,expires_at) VALUES (?,?,?,?)').run(id, hash(value), csrf, expiresAt);
    return { token: value, csrf, id, expiresAt };
  }
  customer(value: unknown): Customer | null {
    return this.db.prepare('SELECT id,csrf,expires_at AS expiresAt FROM customer_sessions WHERE token_hash=? AND revoked_at IS NULL AND expires_at>?').get(tokenHash(value), Date.now()) as unknown as Customer ?? null;
  }
  revokeCustomer(value: unknown) { this.db.prepare('UPDATE customer_sessions SET revoked_at=? WHERE token_hash=? AND revoked_at IS NULL').run(Date.now(), tokenHash(value)); }
  private assertCustomer(id: string) {
    if (!this.db.prepare('SELECT 1 FROM customer_sessions WHERE id=? AND revoked_at IS NULL AND expires_at>?').get(id, Date.now())) throw new RegistryError(401, 'Customer session expired');
  }
  issueAlbumClaim(actor: User, orderId: string) {
    return this.tx(() => {
      const order = this.currentOrder(actor.workspaceId, orderId);
      this.deps.authorize(actor, 'photo.share', order.locationId);
      if (this.db.prepare('SELECT 1 FROM customer_albums WHERE workspace_id=? AND order_id=?').get(actor.workspaceId, orderId)) throw new RegistryError(409, 'Album already claimed');
      const value = token(), expiresAt = Date.now() + 10 * 60000;
      this.db.prepare('DELETE FROM customer_album_claims WHERE workspace_id=? AND order_id=? AND consumed_by IS NULL').run(actor.workspaceId, orderId);
      this.db.prepare('INSERT INTO customer_album_claims(token_hash,workspace_id,order_id,issuer_id,expires_at) VALUES (?,?,?,?,?)').run(hash(value), actor.workspaceId, orderId, actor.id, expiresAt);
      this.deps.audit(actor, 'customer.album.claim.issued', orderId, 'succeeded');
      return { token: value, expiresAt };
    });
  }
  claimAlbum(customerId: string, value: unknown) {
    return this.tx(() => {
      this.assertCustomer(customerId);
      const claim = this.db.prepare('SELECT * FROM customer_album_claims WHERE token_hash=? AND expires_at>?').get(tokenHash(value), Date.now());
      if (!claim || (claim.consumed_by !== null && claim.consumed_by !== customerId)) throw missing();
      const workspaceId = String(claim.workspace_id), orderId = String(claim.order_id), order = this.currentOrder(workspaceId, orderId);
      const issuer = this.actor(String(claim.issuer_id), workspaceId, order.locationId, 'photo.share');
      if (claim.consumed_by === customerId) {
        if (!this.db.prepare('SELECT 1 FROM customer_albums WHERE workspace_id=? AND order_id=? AND customer_id=?').get(workspaceId, orderId, customerId)) throw missing();
        return { workspaceId, orderId };
      }
      if (this.db.prepare('SELECT 1 FROM customer_albums WHERE workspace_id=? AND order_id=?').get(workspaceId, orderId)) throw new RegistryError(409, 'Album already claimed');
      this.db.prepare('INSERT INTO customer_albums(workspace_id,order_id,customer_id,operator_id,created_at) VALUES (?,?,?,?,?)').run(workspaceId, orderId, customerId, issuer.id, Date.now());
      this.db.prepare('UPDATE customer_album_claims SET consumed_by=?,consumed_at=? WHERE token_hash=?').run(customerId, Date.now(), tokenHash(value));
      this.deps.audit(issuer, 'customer.album.claimed', orderId, 'succeeded');
      return { workspaceId, orderId };
    });
  }
  private associated(customerId: string, orderId: string) {
    this.assertCustomer(customerId);
    const rows = this.db.prepare('SELECT workspace_id,operator_id FROM customer_albums WHERE customer_id=? AND order_id=? LIMIT 2').all(customerId, orderId);
    if (rows.length !== 1) throw missing();
    const row = rows[0]!;
    const workspaceId = String(row.workspace_id), order = this.currentOrder(workspaceId, orderId);
    this.actor(String(row.operator_id), workspaceId, order.locationId, 'photo.share');
    return { order, workspaceId, operatorId: this.snapshot(workspaceId, orderId)?.operatorId ?? String(row.operator_id) };
  }
  album(customerId: string, orderId: string) {
    const { order, workspaceId } = this.associated(customerId, orderId), snapshot = this.snapshot(workspaceId, orderId);
    const photoIndices = order.photos.flatMap((_, index) => order.photoStates[index] ? [] : [index]);
    const payments = this.deps.workflows.summary(workspaceId, orderId), print = this.deps.printJobs.summary(workspaceId, orderId);
    const status = this.db.prepare('SELECT status FROM customer_payment_requests WHERE workspace_id=? AND order_id=? ORDER BY created_at DESC,rowid DESC LIMIT 1').get(workspaceId, orderId)?.status;
    const confirmed = payments.channelPayments.filter(payment => payment.status === 'confirmed');
    const paid = confirmed.length === 1 && confirmed[0]!.amountMinor === order.amountMinor && confirmed[0]!.currency === order.currency && confirmed[0]!.source === (order.source === 'simulation' ? 'simulation' : 'channel');
    const held = payments.refunds.some(refund => ['requested','approved','processing','succeeded'].includes(refund.status));
    return { orderId, workspaceId, deviceId: order.deviceId, deviceName: order.deviceName, mode: snapshot?.mode ?? 'immediate', copies: print?.expectedCopies ?? order.pricingSnapshot?.copies ?? snapshot?.copies ?? 2, amountMinor: order.amountMinor, currency: order.currency, photoCount: order.photoCount, availablePhotos: photoIndices.length, photoIndices, paid, ready: paid && !held && print?.state === 'awaiting_scan' && order.photoCount > 0 && photoIndices.length === order.photoCount, printState: print?.state ?? 'unpaid', paymentStatus: status ? String(status) : paid ? 'confirmed' : 'unpaid' };
  }
  albums(customerId: string, printerToken?: string) {
    this.assertCustomer(customerId);
    const printer = printerToken ? this.printer(printerToken) : null;
    return this.db.prepare('SELECT order_id FROM customer_albums WHERE customer_id=? ORDER BY created_at DESC LIMIT 200').all(customerId).flatMap(row => {
      try { const album = this.album(customerId, String(row.order_id)); return !printer || album.workspaceId === printer.workspaceId ? [album] : []; }
      catch (error) { if (error instanceof RegistryError) return []; throw error; }
    });
  }
  photo(customerId: string, orderId: string, index: number) {
    const { workspaceId } = this.associated(customerId, orderId);
    return { key: this.deps.orders.photo(workspaceId, orderId, index).key };
  }
  issuePrinterCode(actor: User, deviceId: string) {
    return this.tx(() => {
      const device = this.device(actor.workspaceId, deviceId);
      this.deps.authorize(actor, 'device.configure', String(device.location_id));
      if (!this.settings(actor, deviceId).enabledPrinter) throw new RegistryError(409, 'Printer is disabled');
      const value = token();
      this.db.prepare('DELETE FROM customer_printer_codes WHERE workspace_id=? AND device_id=?').run(actor.workspaceId, deviceId);
      this.db.prepare('INSERT INTO customer_printer_codes(token_hash,workspace_id,device_id,location_id,ownership_started_at,created_at) VALUES (?,?,?,?,?,?)').run(hash(value), actor.workspaceId, deviceId, device.location_id!, device.ownership_started_at!, Date.now());
      this.deps.audit(actor, 'customer.printer.code.issued', deviceId, 'succeeded');
      return { token: value };
    });
  }
  printer(value: unknown) {
    const code = this.db.prepare('SELECT * FROM customer_printer_codes WHERE token_hash=?').get(tokenHash(value));
    if (!code) throw missing();
    const deviceId = String(code.device_id), workspaceId = String(code.workspace_id), device = this.device(workspaceId, deviceId);
    if (device.location_id !== code.location_id || device.ownership_started_at !== code.ownership_started_at || !this.db.prepare('SELECT 1 FROM device_print_settings WHERE workspace_id=? AND device_id=? AND enabled_printer=1 AND location_id=? AND ownership_started_at=?').get(workspaceId, deviceId, code.location_id!, code.ownership_started_at!)) throw missing();
    return { deviceId, workspaceId, name: String(device.name), locationName: String(device.location_name) };
  }
  private paymentOrder(actor: User, orderId: string) {
    const order = this.currentOrder(actor.workspaceId, orderId);
    this.actor(actor.id, actor.workspaceId, order.locationId);
    if (order.source !== 'simulation') throw new RegistryError(409, 'Payment simulation requires a simulation order');
    if (Object.keys(order.photoStates).length || this.db.prepare("SELECT 1 FROM refund_requests WHERE workspace_id=? AND order_id=? AND status IN ('requested','approved','processing','succeeded')").get(actor.workspaceId, orderId)) throw new RegistryError(409, 'Order is on deletion or refund hold');
    if (order.pricingSnapshot && (order.pricingSnapshot.priceMinor !== order.amountMinor || order.pricingSnapshot.currency !== order.currency)) throw new RegistryError(409, 'Order price does not match its approved package');
    return order;
  }
  private queue(actor: User, orderId: string, provider: unknown, keyInput: unknown, kind: PaymentRequest['kind'], requesterId: string) {
    return this.tx(() => {
      const key = requestKey(keyInput), order = this.paymentOrder(actor, orderId), route = simulatedPaymentChannel(actor.workspaceId, orderId, provider);
      const existing = this.db.prepare('SELECT * FROM customer_payment_requests WHERE kind=? AND requester_id=? AND request_key=?').get(kind, requesterId, key) as unknown as PaymentRequest | undefined;
      if (existing) {
        if (existing.workspace_id !== actor.workspaceId || existing.order_id !== orderId || existing.provider !== route.provider || existing.actor_id !== actor.id || existing.amount_minor !== order.amountMinor || existing.currency !== order.currency) throw new RegistryError(409, 'Conflicting payment request');
        return { id: existing.id, status: existing.status };
      }
      const summary = this.deps.workflows.summary(actor.workspaceId, orderId);
      if (summary.confirmedAmountMinor >= order.amountMinor) throw new RegistryError(409, 'Order is already paid');
      const pending = this.db.prepare("SELECT id FROM customer_payment_requests WHERE workspace_id=? AND order_id=? AND status='pending'").get(actor.workspaceId, orderId);
      if (pending) throw new RegistryError(409, 'Payment is already pending');
      const id = randomUUID(), now = Date.now();
      this.db.prepare("INSERT INTO customer_payment_requests(id,workspace_id,order_id,kind,requester_id,request_key,actor_id,provider,amount_minor,currency,merchant_id,source,status,created_at,expires_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,'simulation','pending',?,?,?)").run(id, actor.workspaceId, orderId, kind, requesterId, key, actor.id, route.provider, order.amountMinor, order.currency, route.merchantId, now, now + 10 * 60000, now);
      this.deps.audit(actor, 'customer.payment.requested', id, 'pending');
      return { id, status: 'pending' as const };
    });
  }
  requestPayment(customerId: string, orderId: string, provider: unknown, key: unknown) {
    return this.tx(() => {
      const { workspaceId, operatorId, order } = this.associated(customerId, orderId);
      return this.queue(this.actor(operatorId, workspaceId, order.locationId), orderId, provider, key, 'customer', customerId);
    });
  }
  requestAutomationPayment(actor: User, orderId: string, input: { requestKey: unknown; provider?: unknown }) {
    return this.queue(actor, orderId, input.provider, input.requestKey, 'automation', actor.id);
  }
  requestDevicePayment(device: Identity, orderId: string, provider: unknown, key: unknown, source: DataSource) {
    const order = this.currentOrder(device.workspaceId, orderId), snapshot = this.snapshot(device.workspaceId, orderId);
    if (order.deviceId !== device.id || source !== 'simulation' || order.source !== source || !snapshot) throw new RegistryError(403, 'Device payment scope does not match order');
    return this.queue(this.actor(snapshot.operatorId, device.workspaceId, order.locationId), orderId, provider, key, 'device', device.id);
  }
  pendingPayments(): { id: string }[] {
    this.db.prepare("UPDATE customer_payment_requests SET status='expired',updated_at=? WHERE status='pending' AND expires_at<=?").run(Date.now(), Date.now());
    return this.db.prepare("SELECT id FROM customer_payment_requests WHERE status='pending' ORDER BY created_at,rowid LIMIT 100").all() as { id: string }[];
  }
  processPayment(id: string): void {
    this.tx(() => {
      const request = this.db.prepare('SELECT * FROM customer_payment_requests WHERE id=?').get(id) as unknown as PaymentRequest | undefined;
      if (!request || request.status !== 'pending') return;
      if (request.expires_at <= Date.now()) { this.db.prepare("UPDATE customer_payment_requests SET status='expired',updated_at=? WHERE id=?").run(Date.now(), id); return; }
      this.db.exec('SAVEPOINT customer_payment_confirmation');
      try {
        const order = this.currentOrder(request.workspace_id, request.order_id), actor = this.actor(request.actor_id, request.workspace_id, order.locationId);
        this.paymentOrder(actor, request.order_id);
        if (request.kind === 'customer') {
          const association = this.associated(request.requester_id, request.order_id);
          if (association.workspaceId !== request.workspace_id || association.operatorId !== actor.id) throw new RegistryError(403, 'Customer payment authorization changed');
        } else if (request.kind === 'device') {
          if (request.requester_id !== order.deviceId || this.snapshot(request.workspace_id, request.order_id)?.operatorId !== actor.id) throw new RegistryError(403, 'Device payment authorization changed');
        }
        const route = simulatedPaymentChannel(request.workspace_id, request.order_id, request.provider);
        if (route.merchantId !== request.merchant_id || order.amountMinor !== request.amount_minor || order.currency !== request.currency) throw new RegistryError(409, 'Payment binding changed');
        if (this.deps.workflows.summary(request.workspace_id, request.order_id).confirmedAmountMinor >= order.amountMinor) throw new RegistryError(409, 'Order is already paid');
        this.deps.workflows.simulatePayment(actor, request.order_id, { requestKey: `customer-mqtt:${id}`, provider: request.provider, amountMinor: request.amount_minor });
        this.db.prepare("UPDATE customer_payment_requests SET status='confirmed',updated_at=? WHERE id=?").run(Date.now(), id);
        this.db.exec('RELEASE customer_payment_confirmation');
      } catch (error) {
        this.db.exec('ROLLBACK TO customer_payment_confirmation; RELEASE customer_payment_confirmation');
        if (!(error instanceof RegistryError) || error.status >= 500) throw error;
        this.db.prepare("UPDATE customer_payment_requests SET status='failed',updated_at=? WHERE id=?").run(Date.now(), id);
      }
    });
  }
  requestPrint(customerId: string, orderId: string, printerToken: unknown, key: unknown) {
    return this.tx(() => {
      const { workspaceId, operatorId, order } = this.associated(customerId, orderId), printer = this.printer(printerToken);
      if (printer.workspaceId !== workspaceId) throw new RegistryError(403, 'Printer belongs to another dealer');
      if (this.snapshot(workspaceId, orderId)?.mode !== 'deferred') throw new RegistryError(409, 'Order does not use customer-selected printing');
      if (!order.photoCount || order.photos.length !== order.photoCount || Object.keys(order.photoStates).length) throw new RegistryError(409, 'All photos must be available before printing');
      const actor = this.actor(operatorId, workspaceId, order.locationId);
      return this.deps.printJobs.releaseDeferred(actor, orderId, printer.deviceId, requestKey(key));
    });
  }
  printMaterials(device: Identity, source: DataSource, orderId: string, attemptId: string) {
    return this.deps.printJobs.printMaterials(device, source, orderId, attemptId);
  }
}
