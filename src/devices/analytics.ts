import { createHash } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { Device } from './types.js';
import { RegistryError } from './types.js';

export type DataSource = 'device' | 'simulation';
export interface PaymentReport { transactionId: string; amountMinor: number; currency: string; occurredAt: number; }
export interface RefundReport extends PaymentReport { paymentTransactionId: string; }
const day = 86_400_000, offset = 8 * 3_600_000;
const localDate = (at: number) => new Date(at + offset).toISOString().slice(0, 10);
type Span = { start: number; end: number };
function merge(spans: Span[]): Span[] {
  const result: Span[] = [];
  for (const span of spans.filter(s => s.end > s.start).sort((a, b) => a.start - b.start)) {
    const previous = result.at(-1);
    if (previous && previous.end >= span.start) previous.end = Math.max(previous.end, span.end);
    else result.push({ ...span });
  }
  return result;
}
function duration(spans: Span[], start: number, end: number) {
  return spans.reduce((sum, span) => sum + Math.max(0, Math.min(end, span.end) - Math.max(start, span.start)), 0);
}
export function analyticsFilters(input: Record<string, unknown>, now = Date.now()) {
  const date = (value: unknown, fallback: string) => {
    const s = value === undefined || value === '' ? fallback : value;
    if (typeof s !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(s)) throw new RegistryError(422, 'Choose valid dates');
    const at = Date.parse(s + 'T00:00:00+08:00');
    if (!Number.isFinite(at) || localDate(at) !== s) throw new RegistryError(422, 'Choose valid dates');
    return { text: s, at };
  };
  const from = date(input.from, localDate(now - 29 * day)), to = date(input.to, localDate(now));
  const period = input.period || 'day', source = input.source || 'simulation', currency = input.currency || 'CNY';
  const deviceId = input.deviceId || '';
  if (!['day', 'week', 'month'].includes(String(period)) || !['device', 'simulation'].includes(String(source)) || !['CNY', 'USD', 'EUR'].includes(String(currency)) || typeof deviceId !== 'string') throw new RegistryError(422, 'Invalid analysis filter');
  if (to.at < from.at || to.at - from.at >= 366 * day || to.at > now) throw new RegistryError(422, 'Choose up to 366 days, ending no later than today');
  return { from: from.text, to: to.text, start: from.at, end: Math.min(to.at + day, now), period: String(period), source: source as DataSource, currency: String(currency), deviceId };
}

export class AnalyticsStore {
  constructor(private readonly db: DatabaseSync) {}
  isDemo(deviceId: string): boolean { return !!this.db.prepare('SELECT 1 FROM analytics_demo_devices WHERE device_id=?').get(deviceId); }
  payment(device: Pick<Device, 'id' | 'workspaceId'>, report: PaymentReport, source: DataSource, now: number): boolean {
    const old = this.db.prepare('SELECT device_id,amount_minor,currency,occurred_at,source FROM reported_payments WHERE workspace_id=? AND transaction_id=?').get(device.workspaceId, report.transactionId);
    if (old) {
      if (old.device_id !== device.id || old.amount_minor !== report.amountMinor || old.currency !== report.currency || old.occurred_at !== report.occurredAt || old.source !== source) throw new Error('Conflicting payment report');
      return false;
    }
    const locationId = this.db.prepare('SELECT location_id FROM devices WHERE workspace_id=? AND id=?').get(device.workspaceId, device.id)?.location_id;
    if (typeof locationId !== 'string') throw new Error('Invalid payment device');
    this.db.prepare('INSERT INTO reported_payments(workspace_id,transaction_id,device_id,amount_minor,currency,occurred_at,received_at,source,location_id) VALUES (?,?,?,?,?,?,?,?,?)')
      .run(device.workspaceId, report.transactionId, device.id, report.amountMinor, report.currency, report.occurredAt, now, source, locationId);
    return true;
  }
  refund(device: Pick<Device, 'id' | 'workspaceId'>, report: RefundReport, source: DataSource, now: number): boolean {
    const old = this.db.prepare('SELECT * FROM reported_refunds WHERE workspace_id=? AND transaction_id=?').get(device.workspaceId, report.transactionId);
    if (old) {
      if (old.device_id !== device.id || old.payment_transaction_id !== report.paymentTransactionId || old.amount_minor !== report.amountMinor || old.currency !== report.currency || old.occurred_at !== report.occurredAt || old.source !== source) throw new Error('Conflicting refund report');
      return false;
    }
    const payment = this.db.prepare('SELECT * FROM reported_payments WHERE workspace_id=? AND transaction_id=?').get(device.workspaceId, report.paymentTransactionId);
    if (!payment) throw new Error('Report the original payment before its refund');
    if (payment.device_id !== device.id || payment.currency !== report.currency || payment.source !== source || report.occurredAt < Number(payment.occurred_at)) throw new Error('Refund does not match original payment');
    const refunded = Number(this.db.prepare('SELECT COALESCE(SUM(amount_minor),0) AS total FROM reported_refunds WHERE workspace_id=? AND payment_transaction_id=?').get(device.workspaceId, report.paymentTransactionId)!.total);
    if (refunded + report.amountMinor > Number(payment.amount_minor)) throw new Error('Refund exceeds original payment');
    this.db.prepare('INSERT INTO reported_refunds(workspace_id,transaction_id,payment_transaction_id,device_id,amount_minor,currency,occurred_at,received_at,source,location_id) VALUES (?,?,?,?,?,?,?,?,?,?)')
      .run(device.workspaceId, report.transactionId, report.paymentTransactionId, device.id, report.amountMinor, report.currency, report.occurredAt, now, source, payment.location_id);
    return true;
  }
  heartbeat(device: Pick<Device, 'id' | 'workspaceId'>, health: string, source: DataSource, now: number) {
    const locationId = this.db.prepare('SELECT location_id FROM devices WHERE workspace_id=? AND id=?').get(device.workspaceId, device.id)?.location_id;
    if (typeof locationId !== 'string') throw new Error('Invalid heartbeat device');
    const previous = this.db.prepare('SELECT id,start_at,end_at,health,source,workspace_id,location_id FROM device_online_spans WHERE device_id=? ORDER BY start_at DESC,id DESC LIMIT 1').get(device.id);
    if (previous && Number(previous.start_at) > now) return;
    if (previous && previous.workspace_id === device.workspaceId && previous.health === health && previous.source === source && previous.location_id === locationId && Number(previous.end_at) >= now) {
      this.db.prepare('UPDATE device_online_spans SET end_at=? WHERE id=?').run(now + 30_000, previous.id);
    } else {
      if (previous && Number(previous.end_at) > now) this.db.prepare('UPDATE device_online_spans SET end_at=? WHERE id=?').run(now, previous.id);
      this.db.prepare('INSERT INTO device_online_spans(workspace_id,device_id,start_at,end_at,health,source,location_id) VALUES (?,?,?,?,?,?,?)').run(device.workspaceId, device.id, now, now + 30_000, health, source, locationId);
    }
  }
  offline(deviceId: string, now: number) { this.db.prepare('UPDATE device_online_spans SET end_at=MAX(start_at,?) WHERE device_id=? AND end_at>?').run(now, deviceId, now); }
  beginObservation(now: number) { this.db.prepare("INSERT INTO analytics_coverage(start_at,end_at,source) VALUES (?,?,'runtime')").run(now, now); }
  observe(now: number, source: 'runtime' | 'simulation' = 'runtime') {
    const last = this.db.prepare('SELECT id,end_at FROM analytics_coverage WHERE source=? ORDER BY end_at DESC LIMIT 1').get(source);
    if (last && Number(last.end_at) <= now && now - Number(last.end_at) <= 5000) this.db.prepare('UPDATE analytics_coverage SET end_at=? WHERE id=?').run(now, last.id);
    else if (!last || Number(last.end_at) < now) this.db.prepare('INSERT INTO analytics_coverage(start_at,end_at,source) VALUES (?,?,?)').run(now, now, source);
  }
  seedDemo(workspaceId: string, devices: { id: string }[], now = Date.now()) {
    const start = Date.parse(localDate(now - 44 * day) + 'T00:00:00+08:00');
    this.db.exec('BEGIN IMMEDIATE');
    try {
      let added = 0;
      for (let index = 0; index < devices.length; index++) {
        const device = devices[index];
        if (!this.db.prepare('SELECT 1 FROM devices WHERE id=? AND workspace_id=?').get(device.id, workspaceId)) throw new Error('Invalid demo device');
        this.db.prepare('INSERT OR IGNORE INTO analytics_demo_devices(device_id) VALUES (?)').run(device.id);
        if (this.db.prepare("SELECT 1 FROM reported_payments WHERE device_id=? AND source='simulation'").get(device.id)) continue;
        this.db.prepare('UPDATE devices SET created_at=? WHERE id=?').run(start, device.id);
        for (let d = 0; d < 45; d++) {
          const at = start + d * day, end = Math.min(at + day, now);
          if (end <= at) continue;
          const onlineStart = at + (5 + index) * 3600000, onlineEnd = Math.min(at + (23 - index) * 3600000, end);
          const faulty = (d + index * 2) % (8 - index) === 0;
          if (onlineEnd > onlineStart) {
            const split = Math.min(onlineEnd, onlineStart + 3600000);
            const locationId = this.db.prepare('SELECT location_id FROM devices WHERE workspace_id=? AND id=?').get(workspaceId, device.id)!.location_id;
            this.db.prepare('INSERT INTO device_online_spans(workspace_id,device_id,start_at,end_at,health,source,location_id) VALUES (?,?,?,?,?,?,?)').run(workspaceId, device.id, onlineStart, split, faulty ? 'fault' : 'healthy', 'simulation', locationId);
            if (onlineEnd > split) this.db.prepare('INSERT INTO device_online_spans(workspace_id,device_id,start_at,end_at,health,source,location_id) VALUES (?,?,?,?,?,?,?)').run(workspaceId, device.id, split, onlineEnd, 'healthy', 'simulation', locationId);
          }
          this.db.prepare("INSERT INTO analytics_coverage(start_at,end_at,workspace_id,source) VALUES (?,?,?,'simulation')").run(at, end, workspaceId);
          for (let payment = 0; payment < 4 + index; payment++) {
            const occurredAt = at + (10 + payment) * 3600000;
            if (occurredAt >= end) continue;
            const hash = createHash('sha256').update(`${device.id}:${d}:${payment}`).digest('hex');
            const transactionId = `${hash.slice(0,8)}-${hash.slice(8,12)}-4${hash.slice(13,16)}-a${hash.slice(17,20)}-${hash.slice(20,32)}`;
            this.payment({ id: device.id, workspaceId }, { transactionId, amountMinor: (1800 + index * 700 + ((d * 13 + payment * 7) % 11) * 100) * (faulty ? 1 : 2), currency: 'CNY', occurredAt }, 'simulation', now); added++;
          }
        }
      }
      this.db.exec('COMMIT'); return added;
    } catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }
  private identities(workspaceId: string, locationIds: readonly string[] | null = null, source: DataSource = 'device') {
    const locations = locationIds === null ? null : JSON.stringify(locationIds);
    type Identity = { id: string; name: string; locationId: string; createdAt: number; deletedAt: number | null; periods: Span[] };
    // Closed ownership snapshots remain readable independently of the mutable registry.
    // Initial demo observations predate registration; derive their generated Shanghai day
    // from that owner/location's simulation facts without rewriting ownership snapshots.
    const candidates = this.db.prepare(`
      SELECT d.id,d.name,d.location_id AS locationId,
        CASE WHEN ?='simulation' AND NOT EXISTS (SELECT 1 FROM device_ownership_history old WHERE old.device_id=d.id AND old.end_at IS NOT NULL) THEN d.created_at ELSE COALESCE((SELECT h.start_at FROM device_ownership_history h WHERE h.device_id=d.id AND h.workspace_id=d.workspace_id AND h.end_at IS NULL ORDER BY h.start_at DESC LIMIT 1),d.created_at) END AS createdAt,
        d.deleted_at AS deletedAt,1 AS current
      FROM devices d WHERE d.workspace_id=? AND (? IS NULL OR d.location_id IN (SELECT value FROM json_each(?)))
      UNION ALL
      SELECT h.device_id,h.device_name,h.location_id,
        CASE WHEN ?='simulation' AND h.id=(SELECT MIN(first.id) FROM device_ownership_history first WHERE first.device_id=h.device_id)
          THEN MIN(h.start_at,COALESCE((SELECT MIN(s.start_at-((s.start_at+28800000)%86400000)) FROM device_online_spans s WHERE s.workspace_id=h.workspace_id AND s.device_id=h.device_id AND s.location_id=h.location_id AND s.source='simulation'),h.start_at))
          ELSE h.start_at END,h.end_at,0
      FROM device_ownership_history h WHERE h.workspace_id=? AND end_at IS NOT NULL AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))
      ORDER BY current DESC,createdAt DESC
    `).all(source,workspaceId,locations,locations,source,workspaceId,locations,locations) as unknown as Omit<Identity,'periods'>[];
    const identities = new Map<string,Identity>();
    for (const candidate of candidates) {
      const period = {start:candidate.createdAt,end:candidate.deletedAt ?? Number.MAX_SAFE_INTEGER};
      const existing = identities.get(candidate.id);
      if (existing) {
        existing.periods.push(period);
        existing.createdAt=Math.min(existing.createdAt,candidate.createdAt);
        if (existing.deletedAt !== null) existing.deletedAt=Math.max(existing.deletedAt,candidate.deletedAt ?? Number.MAX_SAFE_INTEGER);
      } else identities.set(candidate.id,{...candidate,periods:[period]});
    }
    return [...identities.values()].sort((a,b)=>a.name.localeCompare(b.name));
  }
  devices(workspaceId: string, locationIds: readonly string[] | null = null) {
    return this.identities(workspaceId,locationIds).map(({id,name,locationId,deletedAt})=>({id,name,locationId,deletedAt}));
  }
  history(workspaceId: string, deviceId: string, input: Record<string, unknown>, now = Date.now(), locationIds: readonly string[] | null = null) {
    const locations = locationIds === null ? null : JSON.stringify(locationIds);
    const filters = analyticsFilters({ ...input, deviceId, source: input.source || 'device' }, now);
    const device = this.devices(workspaceId,locationIds).find(device=>device.id===deviceId);
    if (!device) throw new RegistryError(404, 'Device not found');
    const pageText = input.page === undefined ? '1' : input.page;
    if (typeof pageText !== 'string' || !/^[1-9][0-9]{0,5}$/.test(pageText)) throw new RegistryError(422, 'Invalid history page');
    const page = Number(pageText), pageSize = 50;
    const union = `SELECT 'payment' AS kind,transaction_id AS transactionId,NULL AS paymentTransactionId,amount_minor AS amountMinor,occurred_at AS occurredAt,received_at AS receivedAt FROM reported_payments WHERE workspace_id=? AND device_id=? AND source=? AND currency=? AND occurred_at>=? AND occurred_at<? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))
      UNION ALL SELECT 'refund',transaction_id,payment_transaction_id,amount_minor,occurred_at,received_at FROM reported_refunds WHERE workspace_id=? AND device_id=? AND source=? AND currency=? AND occurred_at>=? AND occurred_at<? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))`;
    const scope = [workspaceId, deviceId, filters.source, filters.currency, filters.start, filters.end, locations, locations];
    const total = Number(this.db.prepare(`SELECT COUNT(*) AS total FROM (${union})`).get(...scope, ...scope)!.total);
    const pages = Math.max(1, Math.ceil(total / pageSize));
    if (page > pages) throw new RegistryError(422, 'History page is out of range');
    const entries = this.db.prepare(`SELECT * FROM (${union}) ORDER BY occurredAt DESC,kind,transactionId LIMIT ? OFFSET ?`).all(...scope, ...scope, pageSize, (page - 1) * pageSize);
    return { device, filters, entries, total, page, pages };
  }
  seedDemoRefunds(workspaceId: string, now = Date.now()): number {
    const payments = this.db.prepare("SELECT * FROM reported_payments WHERE workspace_id=? AND source='simulation' AND device_id IN (SELECT device_id FROM analytics_demo_devices) ORDER BY occurred_at,transaction_id").all(workspaceId);
    this.db.exec('BEGIN IMMEDIATE');
    try {
      let added = 0;
      for (const payment of payments) {
        const hash = createHash('sha256').update(`refund:${payment.transaction_id}`).digest('hex');
        if (parseInt(hash.slice(0,2),16) % 5 !== 0) continue;
        const occurredAt = Number(payment.occurred_at) + 25 * 3600000;
        if (occurredAt >= now) continue;
        const transactionId = `${hash.slice(0,8)}-${hash.slice(8,12)}-4${hash.slice(13,16)}-a${hash.slice(17,20)}-${hash.slice(20,32)}`;
        if (this.refund({ id: String(payment.device_id), workspaceId }, { transactionId, paymentTransactionId: String(payment.transaction_id), amountMinor: Math.floor(Number(payment.amount_minor)/2), currency: String(payment.currency), occurredAt }, 'simulation', now)) added++;
      }
      this.db.exec('COMMIT'); return added;
    } catch (error) { this.db.exec('ROLLBACK'); throw error; }
  }
  report(workspaceId: string, input: Record<string, unknown>, now = Date.now(), locationIds: readonly string[] | null = null) {
    const filters = analyticsFilters(input, now);
    const locations = locationIds === null ? null : JSON.stringify(locationIds);
    const devices = this.identities(workspaceId,locationIds,filters.source).filter(device =>
      (!filters.deviceId || device.id===filters.deviceId) &&
      (filters.source==='simulation' || !this.isDemo(device.id)));
    if (filters.deviceId && !devices.length) throw new RegistryError(404, 'Device not found');
    if (devices.length > 500) throw new RegistryError(422, 'Select a device to analyze this fleet');
    const scopedDevice = `(? IS NULL OR location_id IN (SELECT value FROM json_each(?)))`;
    const locationArgs = [locations, locations];
    const rawPayments = this.db.prepare(`SELECT device_id AS deviceId,amount_minor AS amount,occurred_at AS at FROM reported_payments WHERE workspace_id=? AND source=? AND currency=? AND occurred_at>=? AND occurred_at<? AND (?='' OR device_id=?) AND ${scopedDevice} LIMIT 100001`)
      .all(workspaceId, filters.source, filters.currency, filters.start, filters.end, filters.deviceId, filters.deviceId, ...locationArgs) as unknown as { deviceId: string; amount: number; at: number }[];
    const online = this.db.prepare(`SELECT device_id AS deviceId,start_at AS start,end_at AS end,health FROM device_online_spans WHERE workspace_id=? AND source=? AND start_at<? AND end_at>? AND (?='' OR device_id=?) AND ${scopedDevice} LIMIT 100001`)
      .all(workspaceId, filters.source, filters.end, filters.start, filters.deviceId, filters.deviceId, ...locationArgs) as unknown as (Span & { deviceId: string; health: string })[];
    if (rawPayments.length > 100000 || online.length > 100000) throw new RegistryError(422, 'Choose a shorter date range or one device');
    const deviceIds = new Set(devices.map(device => device.id));
    const payments = rawPayments.filter(payment => deviceIds.has(payment.deviceId));
    const rawRefunds = this.db.prepare(`SELECT device_id AS deviceId,amount_minor AS amount,occurred_at AS at FROM reported_refunds WHERE workspace_id=? AND source=? AND currency=? AND occurred_at>=? AND occurred_at<? AND (?='' OR device_id=?) AND ${scopedDevice} LIMIT 100001`)
      .all(workspaceId, filters.source, filters.currency, filters.start, filters.end, filters.deviceId, filters.deviceId, ...locationArgs) as unknown as { deviceId: string; amount: number; at: number }[];
    if (rawRefunds.length > 100000) throw new RegistryError(422, 'Choose a shorter date range or one device');
    const refunds = rawRefunds.filter(refund => deviceIds.has(refund.deviceId));
    const rawCoverage = this.db.prepare("SELECT start_at AS start,end_at AS end FROM analytics_coverage WHERE (source='runtime' OR (?='simulation' AND workspace_id=?)) AND start_at<? AND end_at>? LIMIT 10001").all(filters.source, workspaceId, filters.end, filters.start) as unknown as Span[];
    if (rawCoverage.length > 10000) throw new RegistryError(422, 'Choose a shorter date range');
    const coverage = merge(rawCoverage);
    const buckets: { label: string; start: number; end: number; revenueMinor: number; refundMinor: number; netMinor: number; refunds: number; payments: number; onlineMs: number; offlineMs: number; unknownMs: number; faultMs: number }[] = [];
    for (let cursor = filters.start; cursor < filters.end;) {
      const date = new Date(cursor + offset);
      if (filters.period === 'month') date.setUTCDate(1);
      if (filters.period === 'week') date.setUTCDate(date.getUTCDate() - (date.getUTCDay() + 6) % 7);
      const label = date.toISOString().slice(0, filters.period === 'month' ? 7 : 10);
      if (filters.period === 'month') date.setUTCMonth(date.getUTCMonth() + 1); else date.setUTCDate(date.getUTCDate() + (filters.period === 'week' ? 7 : 1));
      const end = Math.min(filters.end, date.getTime() - offset);
      buckets.push({ label, start: cursor, end, revenueMinor: 0, refundMinor: 0, netMinor: 0, refunds: 0, payments: 0, onlineMs: 0, offlineMs: 0, unknownMs: 0, faultMs: 0 }); cursor = end;
    }
    const rows = devices.map(device => {
      const spans = online.filter(span => span.deviceId === device.id);
      const observed = (this.db.prepare('SELECT MIN(start_at) AS at FROM device_online_spans WHERE workspace_id=? AND device_id=? AND source=? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))').get(workspaceId, device.id, filters.source, locations, locations)?.at as number | null) ?? filters.end;
      const covered = merge(coverage.flatMap(span => device.periods.map(period => ({ start: Math.max(span.start, observed, period.start), end: Math.min(span.end, period.end, now) }))));
      const intersect = (values: Span[]) => {
        const sorted = merge(values), result: Span[] = []; let i = 0, j = 0;
        while (i < sorted.length && j < covered.length) {
          const start = Math.max(sorted[i].start, covered[j].start), end = Math.min(sorted[i].end, covered[j].end);
          if (end > start) result.push({ start, end });
          if (sorted[i].end < covered[j].end) i++; else j++;
        }
        return result;
      };
      const up = intersect(spans), faults = intersect(spans.filter(span => span.health === 'fault'));
      const ownPayments = payments.filter(payment => payment.deviceId === device.id);
      const ownRefunds = refunds.filter(refund => refund.deviceId === device.id);
      const row = { id: device.id, name: device.name + (device.deletedAt ? ' (archived)' : ''), revenueMinor: 0, refundMinor: 0, netMinor: 0, refunds: ownRefunds.length, payments: ownPayments.length, onlineMs: 0, offlineMs: 0, unknownMs: 0, faultMs: 0, faultPeriods: spans.filter(s => s.health === 'fault' && s.start >= filters.start).length };
      for (const bucket of buckets) {
        const start = Math.max(bucket.start, device.createdAt), end = Math.min(bucket.end, device.deletedAt ?? now);
        const eligible = duration(merge(device.periods), start, end), observedMs = duration(covered, start, end), onlineMs = duration(up, start, end), faultMs = duration(faults, start, end);
        const revenue = ownPayments.filter(p => p.at >= bucket.start && p.at < bucket.end);
        const amount = revenue.reduce((sum, p) => sum + p.amount, 0);
        bucket.revenueMinor += amount; bucket.payments += revenue.length; row.revenueMinor += amount;
        const returned = ownRefunds.filter(refund => refund.at >= bucket.start && refund.at < bucket.end);
        const refundAmount = returned.reduce((sum, refund) => sum + refund.amount, 0);
        bucket.refundMinor += refundAmount; bucket.refunds += returned.length; bucket.netMinor += amount-refundAmount;
        row.refundMinor += refundAmount; row.netMinor += amount-refundAmount;
        for (const [key, value] of Object.entries({ onlineMs, offlineMs: Math.max(0, observedMs - onlineMs), unknownMs: Math.max(0, eligible - observedMs), faultMs })) {
          bucket[key as 'onlineMs'] += value; row[key as 'onlineMs'] += value;
        }
      }
      return row;
    });
    const revenueMinor = rows.reduce((sum, row) => sum + row.revenueMinor, 0);
    const refundMinor = rows.reduce((sum, row) => sum + row.refundMinor, 0), netMinor = revenueMinor-refundMinor;
    if (![revenueMinor,refundMinor,netMinor].every(Number.isSafeInteger)) throw new RegistryError(422, 'Revenue exceeds the supported calculation range');
    return { filters, timezone: 'Asia/Shanghai', generatedAt: now, revenueMinor, refundMinor, netMinor, refunds: refunds.length, payments: payments.length, rows: rows.sort((a,b) => b.revenueMinor-a.revenueMinor), buckets };
  }
}
