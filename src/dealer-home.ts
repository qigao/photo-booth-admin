import type { DatabaseSync } from 'node:sqlite';
import type { User } from './types.js';
import type { Permission } from './permissions.js';
import type { OperationsStore } from './operations.js';
import type { OrderWorkflowStore } from './order-workflows.js';
import type { SettlementStore } from './settlements.js';
import { RegistryError } from './devices/types.js';
export type DealerHomeMetric = 'today-payments' | 'today-refunds' | 'payments' | 'refunds' | 'orders' | 'exceptions' | 'settlements' | 'readiness';
export interface DealerHomeFilter {
    from: string;
    to: string;
    timezone: 'UTC' | 'Asia/Shanghai';
    period: 'day' | 'week' | 'month';
    source: 'channel' | 'simulation';
    currency: 'CNY' | 'USD' | 'EUR';
    locationId?: string;
    asOf?: number;
    startAt: number;
    endAt: number;
}
export interface DealerHomeFinancial {
    grossMinor: number;
    refundMinor: number;
    netMinor: number;
    paidOrders: number;
    refundedOrders: number;
    averageOrderMinor: number | null;
    refundRate: number | null;
    earningDevices: number;
    revenuePerEarningDeviceMinor: number | null;
}
export interface DealerHomeReadiness {
    available: number;
    busy: number;
    blocked: number;
    unknown: number;
    total: number;
    serviceable: number;
    availableMs: number;
    busyMs: number;
    blockedMs: number;
    unknownMs: number;
    eligibleMs: number;
    coverage: number | null;
    serviceability: number | null;
}
export interface DealerHomeReport {
    filters: DealerHomeFilter;
    updatedAt: number;
    locations: {
        id: string;
        name: string;
    }[];
    finance?: DealerHomeFinancial & {
        todayGrossMinor: number;
        trend: {
            period: string;
            grossMinor: number;
            refundMinor: number;
        }[];
        locations: (DealerHomeFinancial & {
            locationId: string;
            name: string;
        })[];
    };
    orders?: {
        count: number;
        exceptions: number;
    };
    devices?: DealerHomeReadiness & {
        note: string;
        locations: (DealerHomeReadiness & {
            locationId: string;
            name: string;
        })[];
    };
    settlements?: {
        pendingMinor: number | null;
        note: string;
    };
}
export interface DealerHomeDetailRow {
    [key: string]: string | number | null | undefined;
    id: string;
    locationId: string;
    locationName: string;
    orderId?: string;
    deviceId?: string;
    deviceName?: string;
    at?: number;
    amountMinor?: number | null;
    status?: string;
    source?: string;
    orderUrl?: string;
    deviceUrl?: string;
    billUrl?: string;
    ticketUrl?: string;
}
export interface DealerHomeDetails {
    locations: {id:string;name:string}[];
    filters: DealerHomeFilter;
    metric: DealerHomeMetric;
    page: number;
    pageSize: 50;
    total: number;
    rows: DealerHomeDetailRow[];
}
type Scope = readonly string[] | null;
type Options = {
    scope: (actor: User, permission: Permission) => Scope;
    authorize: (actor: User, permission: Permission, locationId?: string) => void;
    operations: OperationsStore;
    workflows: OrderWorkflowStore;
    settlements: SettlementStore;
};
const fail = (s: string, status = 422): never => { throw new RegistryError(status, s); };
const DAY = 86400000;
const iso = (n: number) => new Date(n).toISOString().slice(0, 10);
const ratio = (n: number, d: number) => d ? n / d : null;
const sum = (rows: DealerHomeDetailRow[]) => { const n = rows.reduce((n, r) => n + BigInt(Number(r.amountMinor ?? 0)), 0n); if (n > BigInt(Number.MAX_SAFE_INTEGER) || n < BigInt(Number.MIN_SAFE_INTEGER))
    fail('Currency total exceeds safe integer range'); return Number(n); };
export function normalizeDealerHomeFilter(input: Record<string, unknown> = {}, now = Date.now()): DealerHomeFilter {
    const scalar = (key: string, fallback: string) => input[key] === undefined ? fallback : typeof input[key] === 'string' ? input[key] as string : fail(`Invalid ${key}`);
    const timezone = scalar('timezone', 'Asia/Shanghai');
    if (timezone !== 'UTC' && timezone !== 'Asia/Shanghai')
        fail('Invalid timezone');
    const offset = timezone === 'UTC' ? 0 : 28800000, today = iso(now + offset);
    const from = scalar('from', iso(Date.parse(today + 'T00:00:00Z') - 29 * DAY)), to = scalar('to', today), period = scalar('period', 'day'), source = scalar('source', 'channel'), currency = scalar('currency', 'CNY');
    const date = (s: string) => { const n = Date.parse(s + 'T00:00:00Z'); if (!/^\d{4}-\d{2}-\d{2}$/.test(s) || !Number.isFinite(n) || iso(n) !== s)
        fail('Invalid date'); return n - offset; };
    const startAt = date(from), endAt = date(to) + DAY;
    if (endAt <= startAt || endAt - startAt > 366 * DAY || to > today)
        fail('Invalid date window');
    if (!['day', 'week', 'month'].includes(period))
        fail('Invalid period');
    if (!['channel', 'simulation'].includes(source))
        fail('Invalid source');
    if (!['CNY', 'USD', 'EUR'].includes(currency))
        fail('Invalid currency');
    const locationId = input.locationId === undefined || input.locationId === '' ? undefined : scalar('locationId', '');
    if (locationId && locationId.length > 128)
        fail('Invalid location');
    return { from, to, timezone, period, source, currency, locationId, startAt, endAt } as DealerHomeFilter;
}
export class DealerHomeStore {
    constructor(private readonly db: DatabaseSync, private readonly options: Options) { }
    todayWorkload(actor: User, source: 'channel' | 'simulation', now = Date.now()) {
        const today=iso(now+28800000),filters=normalizeDealerHomeFilter({from:today,to:today,source},now);
        const result:{exceptions?:{count:number|null};settlements?:{pendingMinor:number|null}}={};
        const orders=this.scope(actor,'order.read',filters),settlement=this.scope(actor,'settlement.read',filters);
        if(this.allowed(orders)) {
            result.exceptions={count:null};
            try { result.exceptions.count=this.exceptionRows(actor,this.rows(actor,filters,'orders',orders),now).length; }
            catch { /* Keep an unavailable metric distinct from zero while live monitoring continues. */ }
        }
        if(this.allowed(settlement)) {
            result.settlements={pendingMinor:null};
            try {
                const report=this.options.settlements.report(actor.workspaceId,{from:filters.startAt,to:filters.endAt,currency:filters.currency,source},settlement);
                const total=report.rows.reduce((n,row)=>n+BigInt(row.pendingMinor),0n);
                if(total<=BigInt(Number.MAX_SAFE_INTEGER)&&total>=BigInt(Number.MIN_SAFE_INTEGER))result.settlements.pendingMinor=Number(total);
            } catch { /* Missing fee rules and unavailable reports must not look settled. */ }
        }
        return result;
    }
    todayFinance(actor: User, source: 'channel' | 'simulation', now = Date.now()) {
        const today=iso(now+28800000),filters=normalizeDealerHomeFilter({from:today,to:today,source},now);
        filters.endAt=now+1;
        const scope=this.scope(actor,'analytics.read',filters);
        if(!this.allowed(scope))return null;
        const grossMinor=sum(this.rows(actor,filters,'payments',scope)),refundMinor=sum(this.rows(actor,filters,'refunds',scope));
        const netMinor=grossMinor-refundMinor;
        if(!Number.isSafeInteger(netMinor))fail('Currency total exceeds safe integer range');
        return {grossMinor,refundMinor,netMinor};
    }
    private scope(actor: User, p: Permission, f: DealerHomeFilter): Scope { const ids = this.options.scope(actor, p); return f.locationId ? (ids === null || ids.includes(f.locationId) ? [f.locationId] : []) : ids; }
    private locations(actor: User, f: DealerHomeFilter) { const scopes = (['analytics.read', 'settlement.read', 'order.read', 'device.read', 'ticket.read'] as Permission[]).map(p => this.options.scope(actor, p)); const rows = this.db.prepare('SELECT id,name FROM locations WHERE workspace_id=? ORDER BY name,id').all(actor.workspaceId) as unknown as {
        id: string;
        name: string;
    }[]; const visible = rows.filter(r => scopes.some(s => s === null || s.includes(r.id))); if (f.locationId && !visible.some(r => r.id === f.locationId))
        fail('Location not found', 404); return visible; }
    private allowed(ids: Scope) { return ids === null || ids.length > 0; }
    private rows(actor: User, f: DealerHomeFilter, metric: 'payments' | 'refunds' | 'orders', ids: Scope): DealerHomeDetailRow[] {
        const s = ids === null ? null : JSON.stringify(ids), physical = f.source === 'channel' ? 'device' : 'simulation';
        const select = 'o.location_id locationId,l.name locationName,o.order_id orderId,o.device_id deviceId,o.device_name deviceName';
        const common = " JOIN device_orders o ON o.workspace_id=p.workspace_id AND o.order_id=p.order_id JOIN locations l ON l.workspace_id=o.workspace_id AND l.id=o.location_id";
        let sql: string, args: (string | number | null)[];
        if (metric === 'orders') {
            sql = `SELECT o.order_id id,${select},p.occurred_at at,p.source FROM device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id JOIN locations l ON l.workspace_id=o.workspace_id AND l.id=o.location_id WHERE o.workspace_id=? AND p.source=? AND p.currency=? AND p.occurred_at>=? AND p.occurred_at<?`;
            args = [actor.workspaceId, physical, f.currency, f.startAt, f.endAt];
        }
        else {
            const refund = metric === 'refunds';
            sql = `SELECT p.id,${select},p.updated_at at,p.amount_minor amountMinor,${refund ? 'p.processor_source' : 'p.source'} source,p.status FROM ${refund ? 'refund_requests' : 'channel_payments'} p ${common} WHERE p.workspace_id=? AND ${refund ? 'p.processor_source' : 'p.source'}=? AND p.currency=? AND p.status=? AND p.updated_at>=? AND p.updated_at<?`;
            args = [actor.workspaceId, f.source, f.currency, refund ? 'succeeded' : 'confirmed', f.startAt, f.endAt];
        }
        sql += ' AND (? IS NULL OR o.location_id IN (SELECT value FROM json_each(?))) ORDER BY at,1';
        args.push(s, s);
        return this.db.prepare(sql).all(...args) as unknown as DealerHomeDetailRow[];
    }
    private financial(actor: User, f: DealerHomeFilter, ids: Scope, now: number): DealerHomeFinancial { const payments = this.rows(actor, f, 'payments', ids), refunds = this.rows(actor, f, 'refunds', ids), cohort = new Set(payments.map(r => r.orderId)); const confirmedRefunds = this.rows(actor, { ...f, startAt: 0, endAt: now + 1 }, 'refunds', ids); const refundedOrders = new Set(confirmedRefunds.filter(r => cohort.has(r.orderId)).map(r => r.orderId)).size; const grossMinor = sum(payments), refundMinor = sum(refunds), paidOrders = cohort.size, earningDevices = new Set(payments.map(r => r.deviceId)).size; return { grossMinor, refundMinor, netMinor: grossMinor - refundMinor, paidOrders, refundedOrders, averageOrderMinor: ratio(grossMinor, paidOrders), refundRate: ratio(refundedOrders, paidOrders), earningDevices, revenuePerEarningDeviceMinor: ratio(grossMinor, earningDevices) }; }
    private bucket(at: number, f: DealerHomeFilter) { const d = new Date(at + (f.timezone === 'UTC' ? 0 : 28800000)); if (f.period === 'month')
        return d.toISOString().slice(0, 7); if (f.period === 'week')
        d.setUTCDate(d.getUTCDate() - (d.getUTCDay() + 6) % 7); return iso(d.getTime()); }
    report(actor: User, input: Record<string, unknown> = {}, now = Date.now()): DealerHomeReport {
        const filters = normalizeDealerHomeFilter(input, now), locations = this.locations(actor, filters), f = filters;
        const result: DealerHomeReport = { filters, updatedAt: now, locations };
        const finance = this.scope(actor, 'analytics.read', f), orders = this.scope(actor, 'order.read', f), devices = this.scope(actor, 'device.read', f), settlement = this.scope(actor, 'settlement.read', f);
        if (this.allowed(finance)) {
            const trend = new Map<string, {
                period: string;
                grossMinor: number;
                refundMinor: number;
            }>();
            for (let at = f.startAt; at < f.endAt; at += DAY) {
                const period = this.bucket(at, f);
                trend.set(period, { period, grossMinor: 0, refundMinor: 0 });
            }
            for (const kind of ['payments', 'refunds'] as const)
                for (const r of this.rows(actor, f, kind, finance)) {
                    const row = trend.get(this.bucket(r.at!, f))!;
                    row[kind === 'payments' ? 'grossMinor' : 'refundMinor'] += r.amountMinor!;
                }
            const offset = f.timezone === 'UTC' ? 0 : 28800000, todayAt = Math.floor((now + offset) / DAY) * DAY - offset;
            result.finance = { ...this.financial(actor, f, finance, now), todayGrossMinor: sum(this.rows(actor, { ...f, startAt: todayAt, endAt: now + 1 }, 'payments', finance)), trend: [...trend.values()], locations: locations.filter(l => (!f.locationId || f.locationId === l.id) && (finance === null || finance.includes(l.id))).map(l => ({ locationId: l.id, name: l.name, ...this.financial(actor, f, [l.id], now) })) };
        }
        if (this.allowed(orders)) {
            const rows = this.rows(actor, f, 'orders', orders);
            result.orders = { count: rows.length, exceptions: this.exceptionRows(actor, rows, now).length };
        }
        if (this.allowed(devices))
            result.devices = { ...this.readiness(actor, f, devices, now).summary, note: 'Coverage uses all eligible inventory ownership time; missing or other-source observations remain unknown.', locations: locations.filter(l => (!f.locationId || f.locationId === l.id) && (devices === null || devices.includes(l.id))).map(l => ({ locationId: l.id, name: l.name, ...this.readiness(actor, f, [l.id], now).summary })) };
        if (this.allowed(settlement)) {
            try {
                const r = this.options.settlements.report(actor.workspaceId, { from: f.startAt, to: f.endAt, currency: f.currency, source: f.source, locationId: f.locationId }, settlement);
                result.settlements = { pendingMinor: r.rows.reduce((n, r) => n + r.pendingMinor, 0), note: r.note };
            }
            catch (e) {
                if (e instanceof RegistryError && e.status === 409)
                    result.settlements = { pendingMinor: null, note: e.message };
                else
                    throw e;
            }
        }
        return result;
    }
    private exceptionRows(actor: User, rows: DealerHomeDetailRow[], now: number) { return rows.filter(r => this.options.workflows.summary(actor.workspaceId, r.orderId!, now).exceptions.length > 0).map(r => ({ ...r, status: 'exception' })); }
    private link(actor: User, p: Permission, locationId: string, url: string): string | undefined { const ids = this.options.scope(actor, p); if (ids !== null && !ids.includes(locationId))
        return; try {
        this.options.authorize(actor, p, locationId);
        return url;
    }
    catch (e) {
        if (e instanceof RegistryError && (e.status === 403 || e.status === 404))
            return;
        throw e;
    } }
    details(actor: User, input: Record<string, unknown>, metric: DealerHomeMetric, page = 1, now = Date.now()): DealerHomeDetails {
        if (!['today-payments', 'today-refunds', 'payments', 'refunds', 'orders', 'exceptions', 'settlements', 'readiness'].includes(metric))
            fail('Metric not found', 404);
        if (!Number.isSafeInteger(page) || page < 1)
            fail('Invalid page');
        const filters = normalizeDealerHomeFilter(input, now);
        if (metric === 'today-payments' || metric === 'today-refunds') {
            const raw = input.asOf;
            const at = raw === undefined ? now : typeof raw === 'string' && /^\d+$/.test(raw) ? Number(raw) : fail('Invalid asOf');
            if (!Number.isSafeInteger(at) || at > now || at < 0)
                fail('Invalid asOf');
            const offset = filters.timezone === 'UTC' ? 0 : 28800000;
            filters.from = filters.to = iso(at + offset);
            filters.startAt = Math.floor((at + offset) / DAY) * DAY - offset;
            filters.endAt = at + 1;
            filters.asOf = at;
        }
        this.locations(actor, filters);
        const permission: Permission = metric === 'today-payments' || metric === 'today-refunds' || metric === 'payments' || metric === 'refunds' ? 'analytics.read' : metric === 'settlements' ? 'settlement.read' : metric === 'readiness' ? 'device.read' : 'order.read', ids = this.scope(actor, permission, filters);
        if (!this.allowed(ids))
            fail('Missing metric permission', 403);
        let rows: DealerHomeDetailRow[];
        if (metric === 'readiness')
            rows = this.readiness(actor, filters, ids, now).rows;
        else if (metric === 'settlements') {
            rows = [];
            for (const l of this.locations(actor, filters).filter(l => (ids === null || ids.includes(l.id)) && (!filters.locationId || l.id === filters.locationId))) {
                try {
                    const totals = this.options.settlements.report(actor.workspaceId, { from: filters.startAt, to: filters.endAt, currency: filters.currency, source: filters.source, locationId: l.id }, [l.id]);
                    for (const r of totals.rows)
                        rows.push({ id: l.id, locationId: l.id, locationName: l.name, amountMinor: r.pendingMinor, pendingMinor: r.pendingMinor, status: 'location_total', source: filters.source });
                }
                catch (e) {
                    if (e instanceof RegistryError && e.status === 409)
                        rows.push({ id: l.id, locationId: l.id, locationName: l.name, amountMinor: null, status: 'unavailable', note: e.message });
                    else
                        throw e;
                }
            }
        }
        else {
            rows = this.rows(actor, filters, metric === 'exceptions' ? 'orders' : metric === 'today-payments' ? 'payments' : metric === 'today-refunds' ? 'refunds' : metric, ids);
            if (metric === 'exceptions')
                rows = this.exceptionRows(actor, rows, now);
        }
        if (metric === 'payments' || metric === 'today-payments') {
            const refunded = new Set(this.rows(actor, { ...filters, startAt: 0, endAt: now + 1 }, 'refunds', ids).map(r => r.orderId));
            rows = rows.map(r => ({ ...r, refundConfirmed: refunded.has(r.orderId) ? 1 : 0 }));
        }
        const total = rows.length;
        rows = rows.slice((page - 1) * 50, page * 50).map(r => { const out = { ...r }; if (r.orderId)
            out.orderUrl = this.link(actor, 'order.read', r.locationId, '/bookings/' + encodeURIComponent(r.orderId)); if (r.deviceId)
            out.deviceUrl = this.link(actor, 'analytics.read', r.locationId, '/devices/' + encodeURIComponent(r.deviceId) + '/data?' + new URLSearchParams({source: filters.source==='channel'?'device':'simulation',currency:filters.currency})); if (metric === 'readiness' && r.deviceId) {
            const ticket = this.db.prepare("SELECT id FROM operations_tickets WHERE workspace_id=? AND location_id=? AND json_extract(payload,'$.deviceId')=? AND json_extract(payload,'$.source')=? AND json_extract(payload,'$.status') NOT IN ('resolved','closed') AND json_extract(payload,'$.createdAt')<=? ORDER BY json_extract(payload,'$.updatedAt') DESC,id LIMIT 1").get(actor.workspaceId, r.locationId, r.deviceId, r.source ?? '', now);
            if (ticket)
                out.ticketUrl = this.link(actor, 'ticket.read', r.locationId, '/operations/tickets/' + encodeURIComponent(String(ticket.id)));
        } if (metric === 'settlements') out.billUrl=this.link(actor,'settlement.read',r.locationId,'/settlements?'+new URLSearchParams({locationId:r.locationId,source:filters.source,currency:filters.currency,from:String(filters.startAt),to:String(filters.endAt)})); if (r.billId)
            out.billUrl = this.link(actor, 'settlement.read', r.locationId, '/settlements/' + encodeURIComponent(String(r.billId))); return out; });
        const fullScope=this.options.scope(actor,permission);
        const locations=this.locations(actor,{...filters,locationId:undefined}).filter(l=>fullScope===null||fullScope.includes(l.id));
        return { filters, metric, page, pageSize: 50, total, rows, locations };
    }
    observe(now = Date.now()): void {
        const runtime = this.db.prepare('SELECT * FROM operations_runtime WHERE id=1').get();
        if (runtime?.healthy !== 1 || now < Number(runtime.seen_at) || now - Number(runtime.seen_at) > 5000)
            return;
        this.db.exec('BEGIN IMMEDIATE');
        try {
            const devices = this.db.prepare('SELECT * FROM devices WHERE deleted_at IS NULL').all();
            for (const d of devices) {
                const status = this.options.operations.deviceStatus(String(d.workspace_id), String(d.id), null, now);
                const source = d.observation_source as 'device' | 'simulation';
                if (status.source !== source)
                    continue;
                const ownership = this.db.prepare('SELECT id,start_at FROM device_ownership_history WHERE device_id=? AND end_at IS NULL').get(d.id!);
                const custody = ownership ? Number(ownership.id) : 0;
                const start = Math.max(Number(d.created_at), Number(d.ownership_started_at), Number(ownership?.start_at ?? 0));
                if (now < start)
                    continue;
                const previous = this.db.prepare('SELECT * FROM dealer_readiness_spans WHERE device_id=? ORDER BY id DESC LIMIT 1').get(d.id!);
                const extend = previous && previous.workspace_id === d.workspace_id && previous.location_id === d.location_id && previous.source === source && previous.custody_id === custody && previous.state === status.readiness && Number(previous.end_at) >= Number(runtime.since_at) && now >= Number(previous.end_at) && now - Number(previous.end_at) <= 5000;
                if (extend)
                    this.db.prepare('UPDATE dealer_readiness_spans SET end_at=? WHERE id=?').run(now, previous.id!);
                else
                    this.db.prepare('INSERT INTO dealer_readiness_spans(device_id,workspace_id,location_id,device_name,source,custody_id,state,start_at,end_at) VALUES (?,?,?,?,?,?,?,?,?)').run(d.id!, d.workspace_id!, d.location_id!, d.name!, source, custody, status.readiness, now, now);
            }
            this.db.exec('COMMIT');
        }
        catch (e) {
            this.db.exec('ROLLBACK');
            throw e;
        }
    }
    private readiness(actor: User, f: DealerHomeFilter, ids: Scope, now: number): {
        summary: DealerHomeReadiness;
        rows: DealerHomeDetailRow[];
    } {
        const s = ids === null ? null : JSON.stringify(ids), source = f.source === 'channel' ? 'device' : 'simulation';
        const current = this.db.prepare('SELECT * FROM devices WHERE workspace_id=? AND deleted_at IS NULL AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))').all(actor.workspaceId, s, s);
        const summary: DealerHomeReadiness = { available: 0, busy: 0, blocked: 0, unknown: 0, total: current.length, serviceable: 0, availableMs: 0, busyMs: 0, blockedMs: 0, unknownMs: 0, eligibleMs: 0, coverage: null, serviceability: null };
        for (const d of current) {
            const status = this.options.operations.deviceStatus(actor.workspaceId, String(d.id), ids, now);
            summary[status.source === source ? status.readiness : 'unknown']++;
        }
        summary.serviceable = summary.available + summary.busy;
        const end = Math.min(f.endAt, now);
        const histories = this.db.prepare(`SELECT h.device_id,h.workspace_id,h.location_id,h.device_name,h.start_at,COALESCE(h.end_at,d.deleted_at,?) end_at,d.observation_source FROM device_ownership_history h JOIN devices d ON d.id=h.device_id WHERE h.workspace_id=? AND (? IS NULL OR h.location_id IN (SELECT value FROM json_each(?))) UNION ALL SELECT d.id,d.workspace_id,d.location_id,d.name,MAX(d.created_at,d.ownership_started_at),COALESCE(d.deleted_at,?),d.observation_source FROM devices d WHERE d.workspace_id=? AND NOT EXISTS(SELECT 1 FROM device_ownership_history h WHERE h.device_id=d.id) AND (? IS NULL OR d.location_id IN (SELECT value FROM json_each(?)))`).all(end, actor.workspaceId, s, s, end, actor.workspaceId, s, s);
        for (const h of histories)
            summary.eligibleMs += Math.max(0, Math.min(end, Number(h.end_at)) - Math.max(f.startAt, Number(h.start_at)));
        const rows = this.db.prepare(`SELECT r.id,r.device_id deviceId,r.device_name deviceName,r.location_id locationId,l.name locationName,r.source,r.state status,r.start_at at,r.end_at endAt FROM dealer_readiness_spans r JOIN locations l ON l.workspace_id=r.workspace_id AND l.id=r.location_id WHERE r.workspace_id=? AND r.source=? AND r.end_at>=? AND r.start_at<? AND (? IS NULL OR r.location_id IN (SELECT value FROM json_each(?))) ORDER BY r.start_at,r.id`).all(actor.workspaceId, source, f.startAt, end, s, s) as unknown as DealerHomeDetailRow[];
        for (const r of rows) {
            r.id = String(r.id);
            r.durationMs = Math.max(0, Math.min(end, Number(r.endAt)) - Math.max(f.startAt, r.at!));
            if (r.status === 'available' || r.status === 'busy' || r.status === 'blocked')
                summary[`${r.status}Ms`] += r.durationMs;
        }
        const known = summary.availableMs + summary.busyMs + summary.blockedMs;
        summary.unknownMs = Math.max(0, summary.eligibleMs - known);
        summary.coverage = ratio(known, summary.eligibleMs);
        summary.serviceability = ratio(summary.availableMs + summary.busyMs, known);
        return { summary, rows };
    }
}
