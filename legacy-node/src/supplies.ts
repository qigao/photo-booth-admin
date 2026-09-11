import { randomUUID, createHash } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { Permission } from './permissions.js';
import type { User } from './types.js';
import { RegistryError } from './devices/types.js';
export type SupplySource = 'device' | 'simulation';
export const supplyHistoryActions = ['configure','stock','service-receipt','replace','inspect','observation','ignored'] as const;
export type SupplyView = 'devices' | 'stock' | 'history' | 'models';
export interface SupplyWorkspaceQuery {
    source: SupplySource; view: SupplyView; locationId: string; model: string; q: string;
    status: 'all'|'low'|'uncertain'|'unknown'|'healthy'; historyAction: string;
    page: number; pageSize: number; detailPage: number; from?: string; to?: string;
}
export interface SupplyPage<T> { rows:T[]; total:number; page:number; pages:number; pageSize:number; }
export function supplyHistoryRange(from = '', to = '') {
    const date=(value:string)=>{
        if(!/^[1-9][0-9]{3}-[0-9]{2}-[0-9]{2}$/.test(value))throw new RegistryError(422,'Invalid history date');
        const time=Date.parse(value+'T00:00:00.000Z');
        if(!Number.isFinite(time)||new Date(time).toISOString().slice(0,10)!==value)throw new RegistryError(422,'Invalid history date');
        return time-8*3600000;
    };
    const start=from?date(from):null,end=to?date(to)+86400000:null;
    if(start!==null&&end!==null&&start>=end)throw new RegistryError(422,'Invalid history date range');
    return {start,end};
}
export interface SupplyProfile {
    workspaceId: string;
    model: string;
    source: SupplySource;
    paperCapacity: number;
    ribbonCapacity: number;
    paperPerCopy: number;
    ribbonPerCopy: number;
    lowThresholdPercent: number;
}
export interface SupplyInventory {
    workspaceId: string;
    locationId: string;
    model: string;
    source: SupplySource;
    paper: number;
    ribbon: number;
}
export interface SupplyHistory {
    observation?: Record<string, string | number>;
    model?: string;
    id: string;
    workspaceId: string;
    locationId: string;
    deviceId?: string;
    source: SupplySource;
    action: string;
    actorId: string;
    reason: string;
    before: unknown;
    after: unknown;
    at: number;
}
export interface SupplyAlert {
    model: string;
    id: string;
    workspaceId: string;
    locationId: string;
    loadId: string;
    deviceId: string;
    source: SupplySource;
    status: 'open' | 'resolved';
    createdAt: number;
    resolvedAt?: number;
}
interface Device {
    id: string;
    workspace_id: string;
    location_id: string;
    name: string;
    model: string;
    location_name: string;
    ownership_started_at: number;
    ownership_id: number | null;
}
interface Load {
    id: string;
    workspaceId: string;
    locationId: string;
    deviceId: string;
    source: SupplySource;
    ownershipStartedAt: number;
    ownershipId: number | null;
    installedAt: number;
    paper: number;
    ribbon: number;
    profile: SupplyProfile;
    observedAt: number;
    baselineAt: number;
    lastPrintAt: number;
    sequence: number;
    counter: number | null;
    provenance: 'manual' | 'device' | 'estimated';
    confidence: 'counted' | 'estimated' | 'uncertain';
    requiresInspection: boolean;
}
export interface DeviceSupply {
    deviceId: string;
    deviceName: string;
    model: string;
    locationId: string;
    locationName: string;
    source: SupplySource;
    profile: SupplyProfile | null;
    loadId: string | null;
    paperRemaining: number | null;
    ribbonRemaining: number | null;
    availableCopies: number | null;
    observedAt: number | null;
    provenance: 'unknown' | 'manual' | 'device' | 'estimated';
    confidence: 'unknown' | 'counted' | 'estimated' | 'uncertain';
    low: boolean;
    history: SupplyHistory[];
    alerts: SupplyAlert[];
}
const fail = (message: string, status = 422): never => { throw new RegistryError(status, message); };
const str = (v: unknown, name: string, max = 256) => typeof v === 'string' && v.trim() && v.length <= max ? v.trim() : fail(`Invalid ${name}`);
const int = (v: unknown, name: string, min = 0, max = Number.MAX_SAFE_INTEGER) => typeof v === 'number' && Number.isSafeInteger(v) && v >= min && v <= max ? v : fail(`Invalid ${name}`);
const source = (v: unknown): SupplySource => v === 'device' || v === 'simulation' ? v : fail('Invalid source');
const parse = <T>(row: Record<string, unknown>): T => JSON.parse(String(row.payload)) as T;
export class SuppliesStore {
    constructor(private readonly db: DatabaseSync, private readonly authorize: (actor: User, permission: Permission, locationId?: string) => void, private readonly audit: (actor: User, action: string, target: string, outcome: string) => void) { }
    private tx<T>(fn: () => T): T {
        if(this.db.isTransaction)return fn();
        this.db.exec('BEGIN IMMEDIATE');
        try {
            const result = fn();
            this.db.exec('COMMIT');
            return result;
        }
        catch (e) {
            this.db.exec('ROLLBACK');
            throw e;
        }
    }
    private device(ws: string, id: string): Device { return this.db.prepare('SELECT d.*,l.name location_name,(SELECT id FROM device_ownership_history h WHERE h.device_id=d.id AND h.end_at IS NULL) ownership_id FROM devices d JOIN locations l ON l.workspace_id=d.workspace_id AND l.id=d.location_id WHERE d.workspace_id=? AND d.id=? AND d.deleted_at IS NULL').get(ws, id) as unknown as Device ?? fail('Device not found', 404); }
    manualState(actor:User,action:'stock'|'replace'|'inspect',input:Record<string,unknown>):string {
        if(!['stock','replace','inspect'].includes(action))fail('Invalid manual action');
        const src=source(input.source),d=action==='stock'?null:this.device(actor.workspaceId,str(input.deviceId,'device'));
        const locationId=d?.location_id??str(input.locationId,'location'),model=d?.model??str(input.model,'model');
        this.authorize(actor,'supplies.manage',locationId);
        if(!this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=? AND deleted_at IS NULL').get(actor.workspaceId,locationId))fail('Location not found',404);
        const revision=this.db.prepare('SELECT COALESCE(MAX(rowid),0) revision FROM supplies_history WHERE workspace_id=? AND location_id=? AND source=? AND (device_id IS NULL OR device_id=?)').get(actor.workspaceId,locationId,src,d?.id??'')!.revision;
        const state={action,workspaceId:actor.workspaceId,locationId,model,src,revision,profile:this.profile(actor.workspaceId,model,src),stock:this.stock(actor.workspaceId,locationId,model,src),device:d?{id:d.id,ownershipId:d.ownership_id,ownershipStartedAt:d.ownership_started_at}:null,load:d?this.current(d,src):null};
        return createHash('sha256').update(JSON.stringify(state)).digest('hex');
    }
    applyManual(actor:User,action:'stock'|'replace'|'inspect',input:Record<string,unknown>):SupplyInventory|Load {
        return this.tx(()=>{
            const state=this.manualState(actor,action,input); // Reauthorize even an exact retry.
            const key=str(input.requestKey,'operation key',128),expected=str(input.expectedState,'expected state',64);
            if(!/^[a-f0-9]{64}$/.test(expected))fail('Invalid expected state');
            const fingerprint=createHash('sha256').update(JSON.stringify({actorId:actor.id,action,input:Object.keys(input).sort().map(key=>[key,input[key]])})).digest('hex');
            const prior=this.db.prepare('SELECT fingerprint,result FROM supplies_manual_operations WHERE workspace_id=? AND request_key=?').get(actor.workspaceId,key);
            if(prior){if(prior.fingerprint!==fingerprint)fail('Operation key already used for another payload',409);const result=JSON.parse(String(prior.result)) as SupplyInventory|Load;this.authorize(actor,'supplies.manage',result.locationId);return result;}
            if(state!==expected)fail('Supplies changed. Refresh and review before submitting again.',409);
            const result=action==='stock'?this.adjustStock(actor,input):action==='replace'?this.replace(actor,input):this.inspect(actor,input);
            this.db.prepare('INSERT INTO supplies_manual_operations VALUES (?,?,?,?)').run(actor.workspaceId,key,fingerprint,JSON.stringify(result));
            return result;
        });
    }
    private profile(ws: string, model: string, src: SupplySource): SupplyProfile | null { const row = this.db.prepare('SELECT payload FROM supplies_profiles WHERE workspace_id=? AND model=? AND source=?').get(ws, model, src); return row ? parse<SupplyProfile>(row) : null; }
    private current(d: Device, src: SupplySource): Load | null { const rows = this.db.prepare('SELECT payload FROM supplies_loads WHERE workspace_id=? AND location_id=? AND device_id=? AND source=? ORDER BY rowid DESC').all(d.workspace_id, d.location_id, d.id, src); return rows.map(r => parse<Load>(r)).find(l => l.ownershipStartedAt === d.ownership_started_at && l.ownershipId === d.ownership_id) ?? null; }
    private stock(ws: string, loc: string, model: string, src: SupplySource): SupplyInventory { const r = this.db.prepare('SELECT paper,ribbon FROM supplies_inventory WHERE workspace_id=? AND location_id=? AND model=? AND source=?').get(ws, loc, model, src); return { workspaceId: ws, locationId: loc, model, source: src, paper: Number(r?.paper ?? 0), ribbon: Number(r?.ribbon ?? 0) }; }
    private saveStock(s: SupplyInventory) { int(s.paper, 'paper stock'); int(s.ribbon, 'ribbon stock'); this.db.prepare('INSERT INTO supplies_inventory VALUES (?,?,?,?,?,?) ON CONFLICT(workspace_id,location_id,model,source) DO UPDATE SET paper=excluded.paper,ribbon=excluded.ribbon').run(s.workspaceId, s.locationId, s.model, s.source, s.paper, s.ribbon); }
    private history(h: Omit<SupplyHistory, 'id'>) { const snapshot = h.after as {model?:string;profile?:SupplyProfile} | null; const v = { id: randomUUID(), model: snapshot?.model ?? snapshot?.profile?.model, ...h }; this.db.prepare('INSERT INTO supplies_history VALUES (?,?,?,?,?,?)').run(v.id, v.workspaceId, v.locationId, v.deviceId ?? null, v.source, JSON.stringify(v)); }
    private saveLoad(l: Load) { this.db.prepare('INSERT INTO supplies_loads VALUES (?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload').run(l.id, l.workspaceId, l.locationId, l.deviceId, l.source, JSON.stringify(l)); this.alert(l); }
    private copies(l: Load) { return l.confidence === 'uncertain' ? null : Math.min(Math.floor(l.paper / l.profile.paperPerCopy), Math.floor(l.ribbon / l.profile.ribbonPerCopy)); }
    private alert(l: Load) {
        const n = this.copies(l);
        if (n === null)
            return;
        const capacity = Math.min(Math.floor(l.profile.paperCapacity / l.profile.paperPerCopy), Math.floor(l.profile.ribbonCapacity / l.profile.ribbonPerCopy));
        const low = n <= capacity * l.profile.lowThresholdPercent / 100;
        const row = this.db.prepare('SELECT payload FROM supplies_alerts WHERE load_id=?').get(l.id);
        let a = row ? parse<SupplyAlert>(row) : null;
        if (low && !a)
            a = { id: randomUUID(), model:l.profile.model, workspaceId: l.workspaceId, locationId: l.locationId, loadId: l.id, deviceId: l.deviceId, source: l.source, status: 'open', createdAt: l.observedAt };
        else if (low && a && a.status === 'resolved') {
            a.status = 'open';
            delete a.resolvedAt;
        }
        else if (!low && a && a.status === 'open') {
            a.status = 'resolved';
            a.resolvedAt = l.observedAt;
        }
        if (a)
            this.db.prepare('INSERT INTO supplies_alerts VALUES (?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET payload=excluded.payload').run(a.id, a.workspaceId, a.locationId, a.loadId, JSON.stringify(a));
    }
    configure(actor: User, input: Record<string, unknown>) {
        return this.tx(() => {
            this.authorize(actor, 'supplies.manage');
            const p: SupplyProfile = { workspaceId: actor.workspaceId, model: str(input.model, 'model'), source: source(input.source), paperCapacity: int(input.paperCapacity, 'paper capacity', 1, 1000000), ribbonCapacity: int(input.ribbonCapacity, 'ribbon capacity', 1, 1000000), paperPerCopy: int(input.paperPerCopy, 'paper per copy', 1), ribbonPerCopy: int(input.ribbonPerCopy, 'ribbon per copy', 1), lowThresholdPercent: int(input.lowThresholdPercent, 'low threshold', 0, 100) };
            if (p.paperPerCopy > p.paperCapacity || p.ribbonPerCopy > p.ribbonCapacity)
                fail('Consumption exceeds capacity');
            const before = this.profile(actor.workspaceId, p.model, p.source);
            this.db.prepare('INSERT INTO supplies_profiles VALUES (?,?,?,?) ON CONFLICT(workspace_id,model,source) DO UPDATE SET payload=excluded.payload').run(p.workspaceId, p.model, p.source, JSON.stringify(p));
            this.history({ workspaceId: p.workspaceId, locationId: '', source: p.source, action: 'configure', actorId: actor.id, reason: typeof input.reason === 'string' ? str(input.reason, 'reason', 1000) : 'Configure model profile', before, after: p, at: Date.now() });
            this.audit(actor, 'supplies.configure', p.model, 'success');
            return p;
        });
    }
    adjustStock(actor: User, input: Record<string, unknown>) {
        return this.tx(() => {
            const loc = str(input.locationId, 'location'), model = str(input.model, 'model'), src = source(input.source), reason = str(input.reason, 'reason', 1000);
            this.authorize(actor, 'supplies.manage', loc);
            if (!this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=?').get(actor.workspaceId, loc))
                fail('Location not found', 404);
            const before = this.stock(actor.workspaceId, loc, model, src), after = { ...before, paper: before.paper + int(input.paperDelta, 'paper adjustment', Number.MIN_SAFE_INTEGER), ribbon: before.ribbon + int(input.ribbonDelta, 'ribbon adjustment', Number.MIN_SAFE_INTEGER) };
            this.saveStock(after);
            this.history({ workspaceId: actor.workspaceId, locationId: loc, source: src, action: 'stock', actorId: actor.id, reason, before, after, at: Date.now() });
            this.audit(actor, 'supplies.stock', loc, 'success');
            return after;
        });
    }
    /** Receipt participant: caller owns commit/rollback for service status, stock, history and audits. */
    receiveInTransaction(actor: User, input: { locationId: string; model: string; source: SupplySource; paper: number; ribbon: number; requestId: string; reference: string; reason: string }, now = Date.now()): SupplyInventory {
        if (!this.db.isTransaction) fail('Supply receipt requires an active transaction', 409);
        const locationId=str(input.locationId,'location'),model=str(input.model,'model'),src=source(input.source);
        this.authorize(actor,'supplies.manage',locationId);
        if(!this.db.prepare('SELECT 1 FROM locations WHERE workspace_id=? AND id=?').get(actor.workspaceId,locationId))fail('Location not found',404);
        const paper=int(input.paper,'paper quantity',0,1000000),ribbon=int(input.ribbon,'ribbon quantity',0,1000000);
        if(!paper&&!ribbon)fail('Receipt quantities must be positive');
        const reason=str(input.reason,'reason',1000),reference=str(input.reference,'receipt reference',256),requestId=str(input.requestId,'request');
        const before=this.stock(actor.workspaceId,locationId,model,src),after={...before,paper:before.paper+paper,ribbon:before.ribbon+ribbon};
        this.saveStock(after);
        this.history({workspaceId:actor.workspaceId,locationId,source:src,action:'service-receipt',actorId:actor.id,reason,before,after,at:now,observation:{requestId,reference}});
        this.audit(actor,'supplies.service-receipt',requestId,'succeeded');
        return after;
    }
    replace(actor: User, input: Record<string, unknown>, now = Date.now()) { return this.baseline(actor, input, now, true); }
    inspect(actor: User, input: Record<string, unknown>, now = Date.now()) { return this.baseline(actor, input, now, false); }
    private baseline(actor: User, input: Record<string, unknown>, now: number, replacement: boolean) {
        return this.tx(() => {
            const d = this.device(actor.workspaceId, str(input.deviceId, 'device')), src = source(input.source);
            this.authorize(actor, 'supplies.manage', d.location_id);
            const p = this.profile(actor.workspaceId, d.model, src) ?? fail('Configure a model profile first');
            const paper = int(input.paper, 'paper capacity', 0, p.paperCapacity), ribbon = int(input.ribbon, 'ribbon capacity', 0, p.ribbonCapacity), reason = str(input.reason, 'reason', 1000);
            const before = this.current(d, src);
            if (!replacement && before && now < before.observedAt)
                fail('Inspection precedes current observation');
            if (replacement) {
                if (before) {
                    const row = this.db.prepare('SELECT payload FROM supplies_alerts WHERE load_id=?').get(before.id);
                    if (row) {
                        const a = parse<SupplyAlert>(row);
                        a.status = 'resolved';
                        a.resolvedAt = now;
                        this.db.prepare('UPDATE supplies_alerts SET payload=? WHERE id=?').run(JSON.stringify(a), a.id);
                    }
                }
                const stock = this.stock(actor.workspaceId, d.location_id, d.model, src);
                this.saveStock({ ...stock, paper: stock.paper - paper, ribbon: stock.ribbon - ribbon });
            }
            const l: Load = { id: !replacement && before ? before.id : randomUUID(), workspaceId: actor.workspaceId, locationId: d.location_id, deviceId: d.id, source: src, ownershipStartedAt: d.ownership_started_at, ownershipId: d.ownership_id, installedAt: !replacement && before ? before.installedAt : now, paper, ribbon, profile: p, observedAt: now, baselineAt: now, lastPrintAt: 0, sequence: before && !replacement ? before.sequence : -1, counter: null, provenance: 'manual', confidence: 'counted', requiresInspection: false };
            this.saveLoad(l);
            this.history({ workspaceId: actor.workspaceId, locationId: d.location_id, deviceId: d.id, source: src, action: replacement ? 'replace' : 'inspect', actorId: actor.id, reason, before, after: l, at: now });
            this.audit(actor, replacement ? 'supplies.replace' : 'supplies.inspect', d.id, 'success');
            return l;
        });
    }
    private rows<T>(table: string, ws: string, scope: readonly string[] | null) {
        return this.db.prepare(`SELECT payload FROM ${table} WHERE workspace_id=? ORDER BY rowid DESC`).all(ws).map(r => parse<T & {
            locationId: string;
        }>(r)).filter(r => scope === null || scope.includes(r.locationId));
    }
    private snapshot(d: Device, src: SupplySource): DeviceSupply { const l = this.current(d, src), p = l?.profile ?? this.profile(d.workspace_id, d.model, src), copies = l ? this.copies(l) : null; return { deviceId: d.id, deviceName: d.name, model: d.model, locationId: d.location_id, locationName: d.location_name, source: src, profile: p, loadId: l?.id ?? null, paperRemaining: l && l.confidence !== 'uncertain' ? l.paper : null, ribbonRemaining: l && l.confidence !== 'uncertain' ? l.ribbon : null, availableCopies: copies, observedAt: l?.observedAt ?? null, provenance: l?.provenance ?? 'unknown', confidence: l?.confidence ?? 'unknown', low: copies !== null && !!p && copies <= Math.min(Math.floor(p.paperCapacity / p.paperPerCopy), Math.floor(p.ribbonCapacity / p.ribbonPerCopy)) * p.lowThresholdPercent / 100, history: [], alerts: [] }; }
    /** Receipt existence only permits UI context clamping; applyManual still authenticates the full retry. */
    hasManualOperation(workspaceId:string,requestKey:unknown):boolean {
        return typeof requestKey==='string'&&Boolean(this.db.prepare('SELECT 1 FROM supplies_manual_operations WHERE workspace_id=? AND request_key=?').get(workspaceId,requestKey));
    }
    /** Operational readers are separate from report/detail, whose MQTT/domain contracts stay unchanged. */
    workspace(actor:User,query:SupplyWorkspaceQuery,scope:readonly string[]|null,selectedId?:string,clamp=false) {
        source(query.source);
        if(!['devices','stock','history','models'].includes(query.view)||!['all','low','uncertain','unknown','healthy'].includes(query.status)||![10,25,50].includes(query.pageSize)||![query.page,query.detailPage].every(n=>Number.isSafeInteger(n)&&n>=1)||[query.q,query.locationId,query.model].some(value=>typeof value!=='string'||value.length>256||/[\x00-\x1f]/.test(value))||(query.historyAction!==''&&!supplyHistoryActions.includes(query.historyAction as typeof supplyHistoryActions[number])))fail('Invalid supplies query');
        const range=supplyHistoryRange(query.from,query.to);
        const allowed=(locationId?:string)=>{try{this.authorize(actor,'supplies.read',locationId);return true;}catch(error){if(error instanceof RegistryError&&error.status===403)return false;throw error;}};
        const all=scope===null&&allowed();
        const candidates=this.db.prepare('SELECT location_id FROM devices WHERE workspace_id=? UNION SELECT location_id FROM supplies_inventory WHERE workspace_id=? UNION SELECT location_id FROM supplies_history WHERE workspace_id=?').all(actor.workspaceId,actor.workspaceId,actor.workspaceId);
        const locations=candidates.map(row=>String(row.location_id)).filter(locationId=>(scope===null||scope.includes(locationId))&&(locationId?allowed(locationId):all));
        const locationJson=JSON.stringify(locations);
        const selectedDevice=selectedId?this.device(actor.workspaceId,selectedId):null;
        if(selectedDevice&&(!locations.includes(selectedDevice.location_id)||!allowed(selectedDevice.location_id)))fail('Device not found',404);
        const selected=selectedDevice?this.snapshot(selectedDevice,query.source):null;
        const empty=<T>():SupplyPage<T>=>({rows:[],total:0,page:1,pages:1,pageSize:query.pageSize});
        const result={devices:empty<DeviceSupply>(),inventory:empty<SupplyInventory>(),history:empty<SupplyHistory>(),profiles:empty<SupplyProfile>(),summary:{total:0,low:0,uncertain:0,unknown:0},models:[] as string[],configModels:[] as string[],selected};
        const pageFor=(total:number,requested:number)=>{const pages=Math.max(1,Math.ceil(total/query.pageSize));if(requested>pages&&!clamp)fail('Supplies page out of range');return {total,pages,page:Math.min(requested,pages),pageSize:query.pageSize};};
        const modelRows=this.db.prepare(`SELECT model FROM devices WHERE workspace_id=? AND deleted_at IS NULL AND location_id IN (SELECT value FROM json_each(?)) UNION SELECT model FROM supplies_inventory WHERE workspace_id=? AND source=? AND location_id IN (SELECT value FROM json_each(?)) UNION SELECT json_extract(payload,'$.model') model FROM supplies_history WHERE workspace_id=? AND source=? AND location_id IN (SELECT value FROM json_each(?))`).all(actor.workspaceId,locationJson,actor.workspaceId,query.source,locationJson,actor.workspaceId,query.source,locationJson);
        const modelNames=modelRows.map(row=>row.model).filter((model):model is string=>typeof model==='string');
        // Profiles belong to the workspace, not a location. A new stock pair may have no device/history yet.
        const readable=all||locations.length>0||(scope!==null&&scope.some(locationId=>allowed(locationId)));
        result.configModels=readable?this.db.prepare('SELECT model FROM supplies_profiles WHERE workspace_id=? AND source=? ORDER BY model').all(actor.workspaceId,query.source).map(row=>String(row.model)):[];
        result.models=[...new Set([...modelNames,...result.configModels])].sort();
        if(selected&&query.view!=='history')return result;
        if(!selected&&query.view==='devices'){
            // Summary/status uses each current load's own profile and confidence, never lingering alerts.
            // No history is loaded; inactive views never take this device-snapshot path.
            const devices=this.db.prepare(`SELECT id FROM devices WHERE workspace_id=? AND deleted_at IS NULL AND location_id IN (SELECT value FROM json_each(?)) AND (?='' OR location_id=?) AND (?='' OR model=?) AND (?='' OR instr(lower(id||' '||name||' '||serial||' '||model),lower(?))>0) ORDER BY name COLLATE NOCASE,id`).all(actor.workspaceId,locationJson,query.locationId,query.locationId,query.model,query.model,query.q,query.q).map(row=>this.snapshot(this.device(actor.workspaceId,String(row.id)),query.source));
            result.summary={total:devices.length,low:devices.filter(d=>d.low).length,uncertain:devices.filter(d=>d.confidence==='uncertain').length,unknown:devices.filter(d=>d.confidence==='unknown'||(d.availableCopies===null&&d.confidence!=='uncertain')).length};
            const filtered=devices.filter(d=>query.status==='all'||(query.status==='low'?d.low:query.status==='uncertain'?d.confidence==='uncertain':query.status==='unknown'?d.confidence==='unknown'||(d.availableCopies===null&&d.confidence!=='uncertain'):d.availableCopies!==null&&!d.low&&d.confidence!=='uncertain'));
            const page=pageFor(filtered.length,query.page);result.devices={...page,rows:filtered.slice((page.page-1)*query.pageSize,page.page*query.pageSize)};
        }else if(query.view==='stock'){
            const where=`workspace_id=? AND source=? AND location_id IN (SELECT value FROM json_each(?)) AND (?='' OR location_id=?) AND (?='' OR model=?) AND (?='' OR instr(lower(model||' '||location_id||' '||COALESCE((SELECT name FROM locations l WHERE l.workspace_id=supplies_inventory.workspace_id AND l.id=supplies_inventory.location_id),'')),lower(?))>0)`;
            const params=[actor.workspaceId,query.source,locationJson,query.locationId,query.locationId,query.model,query.model,query.q,query.q];
            const page=pageFor(Number(this.db.prepare(`SELECT COUNT(*) n FROM supplies_inventory WHERE ${where}`).get(...params)!.n),query.page);
            result.inventory={...page,rows:this.db.prepare(`SELECT workspace_id workspaceId,location_id locationId,model,source,paper,ribbon FROM supplies_inventory WHERE ${where} ORDER BY location_id,model LIMIT ? OFFSET ?`).all(...params,query.pageSize,(page.page-1)*query.pageSize) as unknown as SupplyInventory[]};
        }else if(query.view==='models'){
            const where=`workspace_id=? AND source=? AND model IN (SELECT value FROM json_each(?)) AND (?='' OR model=?) AND (?='' OR instr(lower(model),lower(?))>0)`;
            const params=[actor.workspaceId,query.source,JSON.stringify(result.configModels),query.model,query.model,query.q,query.q];
            const page=pageFor(Number(this.db.prepare(`SELECT COUNT(*) n FROM supplies_profiles WHERE ${where}`).get(...params)!.n),query.page);
            result.profiles={...page,rows:this.db.prepare(`SELECT payload FROM supplies_profiles WHERE ${where} ORDER BY model LIMIT ? OFFSET ?`).all(...params,query.pageSize,(page.page-1)*query.pageSize).map(row=>parse<SupplyProfile>(row))};
        }else if(query.view==='history'){
            const locationId=selected?.locationId??query.locationId,model=selected?'':query.model,q=selected?'':query.q,deviceId=selected?.deviceId??'';
            const where=`workspace_id=? AND source=? AND location_id IN (SELECT value FROM json_each(?)) AND (?='' OR location_id=?) AND (?='' OR device_id=?) AND (?='' OR json_extract(payload,'$.model')=?) AND (?='' OR json_extract(payload,'$.action')=?) AND (? IS NULL OR json_extract(payload,'$.at')>=?) AND (? IS NULL OR json_extract(payload,'$.at')<?) AND (?='' OR instr(lower(COALESCE(device_id,'')||' '||COALESCE(json_extract(payload,'$.model'),'')||' '||json_extract(payload,'$.reason')||' '||json_extract(payload,'$.action')),lower(?))>0)`;
            const params=[actor.workspaceId,query.source,locationJson,locationId,locationId,deviceId,deviceId,model,model,query.historyAction,query.historyAction,range.start,range.start,range.end,range.end,q,q];
            const page=pageFor(Number(this.db.prepare(`SELECT COUNT(*) n FROM supplies_history WHERE ${where}`).get(...params)!.n),selected?query.detailPage:query.page);
            result.history={...page,rows:this.db.prepare(`SELECT payload FROM supplies_history WHERE ${where} ORDER BY json_extract(payload,'$.at') DESC,rowid DESC LIMIT ? OFFSET ?`).all(...params,query.pageSize,(page.page-1)*query.pageSize).map(row=>parse<SupplyHistory>(row))};
        }
        return result;
    }
    report(ws: string, input: Record<string, unknown> = {}, scope: readonly string[] | null = null, _now = Date.now()) { const src = source(input.source ?? 'device'), loc = typeof input.locationId === 'string' && input.locationId ? input.locationId : null, id = typeof input.deviceId === 'string' && input.deviceId ? input.deviceId : null; const model = typeof input.model === 'string' && input.model ? input.model : null; const allowed = (locationId: string) => (scope === null || scope.includes(locationId)) && (!loc || locationId === loc); const devices = this.db.prepare('SELECT id FROM devices WHERE workspace_id=? AND deleted_at IS NULL').all(ws).map(r => this.device(ws, String(r.id))).filter(d => allowed(d.location_id) && (!id || d.id === id) && (!model || d.model === model)).map(d => this.snapshot(d, src)); const history = this.rows<SupplyHistory>('supplies_history', ws, scope).filter(h => allowed(h.locationId) && h.source === src && (!id || h.deviceId === id) && (!model || h.model === model)).slice(0, 200); const alerts = this.rows<SupplyAlert>('supplies_alerts', ws, scope).filter(a => allowed(a.locationId) && a.source === src && (!id || a.deviceId === id) && (!model || a.model === model)); const inventory = this.db.prepare('SELECT * FROM supplies_inventory WHERE workspace_id=? AND source=?').all(ws, src).filter(r => allowed(String(r.location_id)) && (!model || r.model === model)).map(r => this.stock(ws, String(r.location_id), String(r.model), src)); const profiles = this.db.prepare('SELECT payload FROM supplies_profiles WHERE workspace_id=? AND source=?').all(ws, src).map(r => parse<SupplyProfile>(r)); return { devices, profiles, inventory, history, alerts }; }
    detail(actor: User, deviceId: string, src: SupplySource, now = Date.now()) { return this.tx(() => { const d = this.device(actor.workspaceId, deviceId); this.authorize(actor, 'supplies.read', d.location_id); const s = this.snapshot(d, source(src)); const report = this.report(actor.workspaceId, { deviceId, source: src }, [d.location_id], now); s.history = report.history; s.alerts = report.alerts; return s; }); }
    private seen(d: Device, id: string, src: SupplySource) { return this.db.prepare('INSERT OR IGNORE INTO supplies_evidence VALUES (?,?,?)').run(d.id, src, id).changes === 0; }
    private evidence(d: Device, src: SupplySource, event: Record<string, unknown>, reason: string, before: Load | null, after: Load | null, now: number) { const loadId = event.loadId ?? event.supplyLoadId; const historical = typeof loadId === 'string' ? this.db.prepare('SELECT payload FROM supplies_loads WHERE id=? AND device_id=? AND source=?').get(loadId, d.id, src) : undefined; const owner = historical ? parse<Load>(historical) : before; if (owner && before?.id !== owner.id) {
        before = owner;
        after = null;
    }
        const observation: Record<string,string|number> = {};
        for (const key of ['id','loadId','supplyLoadId','operationId','orderId','status']) {
            if(typeof event[key]==='string') observation[key]=event[key].slice(0,256);
        }
        for (const key of ['sequence','paperRemaining','ribbonRemaining','printCounter','occurredAt','printedCopies','wastedCopies','operationStartedAt']) {
            if(typeof event[key]==='number'&&Number.isSafeInteger(event[key])) observation[key]=event[key];
        }
        this.history({ observation, model:owner?.profile.model??d.model, workspaceId: owner?.workspaceId ?? d.workspace_id, locationId: owner?.locationId ?? d.location_id, deviceId: d.id, source: src, action: reason === 'accepted' ? 'observation' : 'ignored', actorId: 'device', reason, before: before ? { loadId: before.id, paper: before.paper, ribbon: before.ribbon } : null, after: { eventId: observation.id??null, sequence: observation.sequence ?? null, operationId: observation.operationId ?? null, loadId: observation.loadId ?? observation.supplyLoadId ?? null, paper: after?.paper ?? null, ribbon: after?.ribbon ?? null }, at: now }); }
    ingestReport(device: {
        id: string;
        workspaceId: string;
    }, event: {
        id: string;
        loadId: string;
        sequence: number;
        paperRemaining: number;
        ribbonRemaining: number;
        printCounter: number;
        occurredAt: number;
    }, src: SupplySource, now = Date.now()) {
        const d = this.device(device.workspaceId, device.id);
        if (this.seen(d, event.id, src))
            return false;
        const l = this.current(d, src);
        const original = l ? structuredClone(l) : null;
        let reason = 'accepted';
        if (!l || l.id !== event.loadId)
            reason = 'load mismatch';
        else if (event.sequence <= l.sequence || event.occurredAt < l.observedAt || event.occurredAt <= l.lastPrintAt)
            reason = 'late report';
        else if (l.requiresInspection)
            reason = 'inspection required';
        else if (l.counter !== null && event.printCounter < l.counter) {
            reason = 'counter reset';
            l.confidence = 'uncertain';
            l.requiresInspection = true;
            this.saveLoad(l);
        }
        else if (event.paperRemaining > l.profile.paperCapacity || event.ribbonRemaining > l.profile.ribbonCapacity || event.paperRemaining < 0 || event.ribbonRemaining < 0)
            reason = 'invalid quantity';
        else {
            l.paper = event.paperRemaining;
            l.ribbon = event.ribbonRemaining;
            l.sequence = event.sequence;
            l.counter = event.printCounter;
            l.observedAt = event.occurredAt;
            l.baselineAt = event.occurredAt;
            l.provenance = 'device';
            l.confidence = 'counted';
            this.saveLoad(l);
        }
        this.evidence(d, src, event, reason, original, l, now);
        return reason === 'accepted' || reason === 'counter reset';
    }
    ingestPrint(device: {
        id: string;
        workspaceId: string;
    }, event: {
        id: string;
        operationId: string;
        orderId: string;
        status: string;
        occurredAt: number;
        printedCopies?: number;
        wastedCopies?: number;
        supplyLoadId?: string;
    }, src: SupplySource, operationStartedAt: number, now = Date.now()) {
        if (event.status !== 'succeeded' && event.status !== 'failed')
            return;
        const d = this.device(device.workspaceId, device.id);
        const l = this.current(d, src);
        if (this.db.prepare('INSERT OR IGNORE INTO supplies_prints(device_id,source,operation_id,order_id,load_id,occurred_at,explicit_load) VALUES (?,?,?,?,?,?,?)').run(d.id, src, event.operationId,event.orderId,l?.id??null,event.occurredAt,event.supplyLoadId?1:0).changes === 0)
            return;
        const original = l ? structuredClone(l) : null;
        let reason = 'accepted';
        if (!l || (event.supplyLoadId && event.supplyLoadId !== l.id) || (!event.supplyLoadId && operationStartedAt < l.installedAt))
            reason = 'load mismatch';
        else if (event.occurredAt <= l.baselineAt)
            reason = 'before baseline';
        else {
            const explicit = event.printedCopies !== undefined || event.wastedCopies !== undefined;
            const copies = explicit ? int(event.printedCopies ?? (event.status === 'succeeded' ? 1 : 0), 'printed copies') + int(event.wastedCopies ?? 0, 'wasted copies') : event.status === 'succeeded' ? 1 : null;
            if (copies === null) {
                l.confidence = 'uncertain';
                l.requiresInspection = true;
            }
            else {
                const paper = copies * l.profile.paperPerCopy, ribbon = copies * l.profile.ribbonPerCopy;
                if (!Number.isSafeInteger(paper) || !Number.isSafeInteger(ribbon) || paper > l.paper || ribbon > l.ribbon) {
                    l.confidence = 'uncertain';
                    l.requiresInspection = true;
                }
                l.paper = Math.max(0, l.paper - paper);
                l.ribbon = Math.max(0, l.ribbon - ribbon);
                if (event.status === 'succeeded' && event.printedCopies === undefined && l.confidence !== 'uncertain')
                    l.confidence = 'estimated';
                l.provenance = 'estimated';
            }
            l.observedAt = Math.max(l.observedAt, event.occurredAt);
            l.lastPrintAt = Math.max(l.lastPrintAt, event.occurredAt);
            this.saveLoad(l);
            this.db.prepare('UPDATE supplies_prints SET counted=1 WHERE device_id=? AND source=? AND operation_id=?').run(d.id,src,event.operationId);
        }
        this.evidence(d, src, event, reason, original, l, now);
        return reason === 'accepted' || reason === 'counter reset';
    }
    // Called inside the telemetry transaction, including for retained older workflow events.
    reconcileOperationStart(device:{id:string;workspaceId:string},operationId:string,src:SupplySource,earliest:number,now=Date.now()):boolean {
        const d=this.device(device.workspaceId,device.id),l=this.current(d,src);
        if(!l)return false;
        const receipt=this.db.prepare('SELECT * FROM supplies_prints WHERE device_id=? AND source=? AND operation_id=?').get(d.id,src,operationId);
        if(!receipt||receipt.counted!==1||receipt.explicit_load===1||receipt.load_id!==l.id||earliest>=l.installedAt||Number(receipt.occurred_at)<=l.baselineAt)return false;
        const before=structuredClone(l);
        l.confidence='uncertain';l.requiresInspection=true;
        this.saveLoad(l);
        this.db.prepare('UPDATE supplies_prints SET counted=0 WHERE device_id=? AND source=? AND operation_id=?').run(d.id,src,operationId);
        this.evidence(d,src,{operationId,orderId:receipt.order_id,supplyLoadId:l.id,operationStartedAt:earliest,occurredAt:receipt.occurred_at},'late operation start',before,l,now);
        return true;
    }
}
