import { createHash, randomBytes, randomUUID } from 'node:crypto';
import type { DatabaseSync } from 'node:sqlite';
import type { Order, OrderStore } from './orders.js';
import type { DataSource } from './devices/analytics.js';
import { RegistryError } from './devices/types.js';
import type { Permission } from './permissions.js';
import type { User } from './types.js';
export interface PhotoDeliveryPolicy {
    workspaceId: string;
    revision: number;
    /** Default for newly issued claims; explicit TTLs may be 60 to 2592000 seconds. */
    claimTTLSeconds: number;
    signedTTLSeconds: number;
    retentionDays: number | null;
}
export interface PhotoClaim {
    id: string;
    workspaceId: string;
    orderId: string;
    locationId: string;
    source: DataSource;
    issuerId: string;
    download: boolean;
    createdAt: number;
    expiresAt: number;
    revokedAt: number | null;
}
export interface PhotoRetentionRow {
    order: Order;
    dueAt: number | null;
    held: boolean;
    holdReason: string | null;
    eligible: boolean;
    exclusionReason: string | null;
}
export type PhotoRetentionStatus = 'all' | 'eligible' | 'held' | 'pending' | 'retained' | 'deleted';
export interface PhotoCollectionQuery { source: DataSource; q: string; status: PhotoRetentionStatus; page: number; pageSize: number; }
function pagination(page: number, pageSize: number) {
    if (!Number.isSafeInteger(page) || page < 1 || ![10,25,50].includes(pageSize)) throw new RegistryError(422,'Invalid delivery page');
}
const claimColumns = 'id,workspace_id AS workspaceId,order_id AS orderId,location_id AS locationId,source,issuer_id AS issuerId,download,created_at AS createdAt,expires_at AS expiresAt,revoked_at AS revokedAt';
const decodeClaim = (row: unknown): PhotoClaim => { const c = row as PhotoClaim; return { ...c, download: Boolean(c.download) }; };
const digest = (token: string) => createHash('sha256').update(token).digest('hex');
const invalid = () => new RegistryError(404, 'Collection not found');
function bounded(value: number, min: number, max: number) { if (!Number.isInteger(value) || value < min || value > max)
    throw new RegistryError(422, 'Invalid photo policy'); }
export class PhotoDeliveryStore {
    constructor(private readonly db: DatabaseSync, private readonly orders: OrderStore, private readonly authorize: (actor: User, permission: Permission, locationId?: string) => void, private readonly audit: (actor: User, action: string, target: string, outcome: string) => void) { }
    private transaction<T>(fn: () => T): T { this.db.exec('BEGIN IMMEDIATE'); try {
        const result = fn();
        this.db.exec('COMMIT');
        return result;
    }
    catch (error) {
        this.db.exec('ROLLBACK');
        throw error;
    } }
    policy(workspaceId: string): PhotoDeliveryPolicy { return this.db.prepare('SELECT workspace_id AS workspaceId,revision,claim_ttl_seconds AS claimTTLSeconds,signed_ttl_seconds AS signedTTLSeconds,retention_days AS retentionDays FROM photo_delivery_policies WHERE workspace_id=?').get(workspaceId) as unknown as PhotoDeliveryPolicy ?? { workspaceId, revision: 0, claimTTLSeconds: 86400, signedTTLSeconds: 60, retentionDays: null }; }
    setPolicy(actor: User, input: Omit<PhotoDeliveryPolicy, 'workspaceId'>): PhotoDeliveryPolicy { return this.transaction(() => { this.authorize(actor, 'photo.delete'); bounded(input.claimTTLSeconds, 60, 2592000); bounded(input.signedTTLSeconds, 15, 900); if (input.retentionDays !== null)
        bounded(input.retentionDays, 1, 3650); const old = this.policy(actor.workspaceId); if (input.revision !== old.revision)
        throw new RegistryError(409, 'Photo policy changed; refresh before confirming'); this.db.prepare('INSERT INTO photo_delivery_policies(workspace_id,revision,claim_ttl_seconds,signed_ttl_seconds,retention_days) VALUES (?,?,?,?,?) ON CONFLICT(workspace_id) DO UPDATE SET revision=excluded.revision,claim_ttl_seconds=excluded.claim_ttl_seconds,signed_ttl_seconds=excluded.signed_ttl_seconds,retention_days=excluded.retention_days').run(actor.workspaceId, old.revision + 1, input.claimTTLSeconds, input.signedTTLSeconds, input.retentionDays); this.audit(actor, 'photo.policy.updated', actor.workspaceId, 'succeeded'); return this.policy(actor.workspaceId); }); }
    issue(actor: User, orderId: string, input: {
        download: boolean;
        ttlSeconds?: number;
    }, now = Date.now()): {
        token: string;
        claim: PhotoClaim;
    } { return this.transaction(() => { const order = this.orders.get(actor.workspaceId, orderId); this.authorize(actor, 'photo.share', order.locationId); this.authorize(actor, 'photo.view', order.locationId); if (typeof input.download !== 'boolean')
        throw new RegistryError(422, 'Invalid download permission'); if (input.download)
        this.authorize(actor, 'photo.download', order.locationId); if (order.collectionState || !order.photos.some((_, index) => !order.photoStates[index]))
        throw new RegistryError(409, 'Collection unavailable'); const active = this.db.prepare('SELECT COUNT(*) AS count FROM photo_claims WHERE workspace_id=? AND order_id=? AND revoked_at IS NULL AND expires_at>?').get(actor.workspaceId, orderId, now); if (Number(active?.count) >= 20) throw new RegistryError(409, 'This order already has 20 active links; revoke a link before creating another'); const ttl = input.ttlSeconds ?? this.policy(actor.workspaceId).claimTTLSeconds; bounded(ttl, 60, 2592000); const token = randomBytes(32).toString('base64url'), claim: PhotoClaim = { id: randomUUID(), workspaceId: actor.workspaceId, orderId, locationId: order.locationId, source: order.source, issuerId: actor.id, download: input.download, createdAt: now, expiresAt: now + ttl * 1000, revokedAt: null }; this.db.prepare('INSERT INTO photo_claims(id,token_hash,workspace_id,order_id,location_id,source,issuer_id,download,created_at,expires_at) VALUES (?,?,?,?,?,?,?,?,?,?)').run(claim.id, digest(token), claim.workspaceId, orderId, claim.locationId, claim.source, actor.id, Number(claim.download), now, claim.expiresAt); this.audit(actor, 'photo.claim.issued', claim.id, 'succeeded'); return { token, claim }; }); }
    list(actor: User, orderId: string, now = Date.now()): PhotoClaim[] { this.authorize(actor, 'photo.share', this.orders.get(actor.workspaceId, orderId).locationId); return this.db.prepare(`SELECT ${claimColumns} FROM photo_claims WHERE workspace_id=? AND order_id=? ORDER BY CASE WHEN revoked_at IS NULL AND expires_at>? THEN 0 ELSE 1 END,created_at DESC,id LIMIT 50`).all(actor.workspaceId, orderId, now).map(decodeClaim); }
    claimsPage(actor: User, orderId: string, page = 1, pageSize = 25, now = Date.now()) {
        pagination(page,pageSize);
        this.authorize(actor,'photo.share',this.orders.get(actor.workspaceId,orderId).locationId);
        const total=Number(this.db.prepare('SELECT COUNT(*) AS n FROM photo_claims WHERE workspace_id=? AND order_id=?').get(actor.workspaceId,orderId)!.n),pages=Math.max(1,Math.ceil(total/pageSize));
        if(page>pages)throw new RegistryError(422,'Claim page out of range');
        const rows=this.db.prepare(`SELECT ${claimColumns} FROM photo_claims WHERE workspace_id=? AND order_id=? ORDER BY CASE WHEN revoked_at IS NULL AND expires_at>? THEN 0 ELSE 1 END,created_at DESC,id LIMIT ? OFFSET ?`).all(actor.workspaceId,orderId,now,pageSize,(page-1)*pageSize).map(decodeClaim);
        return {rows,total,page,pages,pageSize};
    }
    revoke(actor: User, id: string, expectedOrderId?: string): void { this.transaction(() => { const row = this.db.prepare(`SELECT ${claimColumns} FROM photo_claims WHERE workspace_id=? AND id=?`).get(actor.workspaceId, id); if (!row || (expectedOrderId !== undefined && row.orderId !== expectedOrderId))
        throw invalid(); const claim = decodeClaim(row); this.authorize(actor, 'photo.share', claim.locationId); if (claim.revokedAt !== null)
        return; this.db.prepare('UPDATE photo_claims SET revoked_at=? WHERE id=?').run(Date.now(), id); this.audit(actor, 'photo.claim.revoked', id, 'succeeded'); }); }
    private issuer(claim: PhotoClaim): User { const row = this.db.prepare("SELECT u.id,u.email,u.role,w.id AS workspaceId,w.name AS workspaceName FROM users u JOIN memberships m ON m.user_id=u.id AND m.workspace_id=? AND m.status='active' JOIN workspaces w ON w.id=m.workspace_id WHERE u.id=?").get(claim.workspaceId, claim.issuerId); if (!row)
        throw invalid(); return row as unknown as User; }
    resolve(token: string, operation: 'view' | 'download', now = Date.now()): {
        claim: PhotoClaim;
        order: Order;
        policy: PhotoDeliveryPolicy;
    } { if (typeof token !== 'string' || !/^[A-Za-z0-9_-]{43}$/.test(token))
        throw invalid(); const row = this.db.prepare(`SELECT ${claimColumns} FROM photo_claims WHERE token_hash=?`).get(digest(token)); if (!row)
        throw invalid(); const claim = decodeClaim(row); if (claim.revokedAt !== null || claim.expiresAt <= now || (operation === 'download' && !claim.download))
        throw invalid(); try {
        const actor = this.issuer(claim);
        this.authorize(actor, 'photo.share', claim.locationId);
        this.authorize(actor, 'photo.view', claim.locationId);
        if (operation === 'download')
            this.authorize(actor, 'photo.download', claim.locationId);
        const order = this.orders.get(claim.workspaceId, claim.orderId);
        if (order.locationId !== claim.locationId || order.source !== claim.source || order.collectionState || !order.photos.some((_, index) => !order.photoStates[index]))
            throw invalid();
        return { claim, order, policy: this.policy(claim.workspaceId) };
    }
    catch (error) {
        if (error instanceof RegistryError)
            throw invalid();
        throw error;
    } }
    hold(actor: User, orderId: string, held: boolean, reason: string): void { this.transaction(() => { const order = this.orders.get(actor.workspaceId, orderId); this.authorize(actor, 'photo.delete', order.locationId); if (typeof held !== 'boolean' || typeof reason !== 'string' || !reason.trim() || reason.length > 500)
        throw new RegistryError(422, 'A hold reason of 1–500 characters is required'); if (order.collectionState)
        throw new RegistryError(409, 'Collection deletion has already begun'); this.db.prepare('INSERT INTO photo_retention_holds(workspace_id,order_id,held,reason,actor_id,updated_at) VALUES (?,?,?,?,?,?) ON CONFLICT(workspace_id,order_id) DO UPDATE SET held=excluded.held,reason=excluded.reason,actor_id=excluded.actor_id,updated_at=excluded.updated_at').run(actor.workspaceId, orderId, Number(held), reason.trim(), actor.id, Date.now()); this.audit(actor, held ? 'photo.retention.held' : 'photo.retention.released', orderId, 'succeeded'); }); }
    private retention(workspaceId: string, order: Order, policy: PhotoDeliveryPolicy, now: number): PhotoRetentionRow { const hold = this.db.prepare('SELECT held,reason FROM photo_retention_holds WHERE workspace_id=? AND order_id=?').get(workspaceId, order.orderId), held = hold?.held === 1, dueAt = policy.retentionDays === null ? null : order.receivedAt + policy.retentionDays * 86400000; const exclusionReason = order.collectionState === 'deleted' ? 'Collection deleted' : order.collectionState === 'pending' ? null : held ? 'Retention hold' : dueAt === null ? 'Retention disabled' : dueAt > now ? 'Retention deadline not reached' : null; return { order, dueAt, held, holdReason: hold ? String(hold.reason) : null, eligible: exclusionReason === null, exclusionReason }; }
    retentionDetail(actor: User, orderId: string, now = Date.now()): PhotoRetentionRow {
        const order = this.orders.get(actor.workspaceId, orderId);
        this.authorize(actor, 'photo.delete', order.locationId);
        return this.retention(actor.workspaceId, order, this.policy(actor.workspaceId), now);
    }
    /** Read-only operational projection; it never grants cleanup authority. */
    collections(actor: User, scope: readonly string[] | null, query: PhotoCollectionQuery, now = Date.now()) {
        pagination(query.page,query.pageSize);
        if(!['device','simulation'].includes(query.source)||typeof query.q!=='string'||query.q.length>200||/[\x00-\x1f]/.test(query.q)||!['all','eligible','held','pending','retained','deleted'].includes(query.status))throw new RegistryError(422,'Invalid collection filters');
        const locations=scope===null?null:JSON.stringify(scope),policy=this.policy(actor.workspaceId);
        const allowed=(permission:Permission,locationId:string)=>{try{this.authorize(actor,permission,locationId);return true;}catch(error){if(error instanceof RegistryError&&error.status===403)return false;throw error;}};
        const authorized=this.db.prepare('SELECT DISTINCT location_id FROM device_orders WHERE workspace_id=? AND (? IS NULL OR location_id IN (SELECT value FROM json_each(?)))').all(actor.workspaceId,locations,locations).map(row=>String(row.location_id)).filter(locationId=>allowed('photo.delete',locationId)||(allowed('photo.share',locationId)&&allowed('photo.view',locationId)));
        // State filtering is a read projection only. beginCleanup rechecks the authoritative retention rules.
        const from=`FROM device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id LEFT JOIN order_collection_deletions c ON c.workspace_id=o.workspace_id AND c.order_id=o.order_id LEFT JOIN photo_retention_holds h ON h.workspace_id=o.workspace_id AND h.order_id=o.order_id`;
        const where=`o.workspace_id=? AND p.source=? AND o.location_id IN (SELECT value FROM json_each(?)) AND (?='' OR instr(lower(o.order_id || ' ' || o.device_id || ' ' || o.device_name || ' ' || o.device_serial),lower(?))>0) AND (?='all' OR CASE WHEN c.status='deleted' THEN 'deleted' WHEN c.status='pending' THEN 'pending' WHEN h.held=1 THEN 'held' WHEN ? IS NOT NULL AND o.received_at+?*86400000<=? THEN 'eligible' ELSE 'retained' END=?)`;
        const params=[actor.workspaceId,query.source,JSON.stringify(authorized),query.q,query.q,query.status,policy.retentionDays,policy.retentionDays,now,query.status];
        const total=Number(this.db.prepare(`SELECT COUNT(*) AS n ${from} WHERE ${where}`).get(...params)!.n);
        const pages=Math.max(1,Math.ceil(total/query.pageSize));
        if(query.page>pages)throw new RegistryError(422,'Collection page out of range');
        // Normal browsing is newest first; cleanup eligibility is an oldest-due-first work queue.
        const direction=query.status==='eligible'?'ASC':'DESC';
        const rows=this.db.prepare(`SELECT o.order_id ${from} WHERE ${where} ORDER BY o.received_at ${direction},o.order_id ${direction} LIMIT ? OFFSET ?`).all(...params,query.pageSize,(query.page-1)*query.pageSize).map(row=>this.retention(actor.workspaceId,this.orders.get(actor.workspaceId,String(row.order_id)),policy,now));
        return {rows,total,pages,page:query.page,pageSize:query.pageSize,policy};
    }
    preview(actor: User, scope: readonly string[] | null, source: DataSource, now = Date.now(), page = 1): {
        policy: PhotoDeliveryPolicy;
        rows: PhotoRetentionRow[];
        page: number;
        pages: number;
        total: number;
    } {
        if (source !== 'device' && source !== 'simulation') throw new RegistryError(422, 'Invalid photo source');
        if (!Number.isSafeInteger(page) || page < 1) throw new RegistryError(422, 'Invalid retention page');
        const policy = this.policy(actor.workspaceId), locations = scope === null ? null : JSON.stringify(scope);
        const candidates = this.db.prepare('SELECT o.order_id,o.location_id FROM device_orders o JOIN reported_payments p ON p.workspace_id=o.workspace_id AND p.transaction_id=o.transaction_id WHERE o.workspace_id=? AND p.source=? AND (? IS NULL OR o.location_id IN (SELECT value FROM json_each(?))) ORDER BY o.received_at,o.order_id').iterate(actor.workspaceId, source, locations, locations);
        const rows: PhotoRetentionRow[] = [];
        const offset = (page - 1) * 50;
        let total = 0;
        for (const row of candidates) {
            try {
                this.authorize(actor, 'photo.delete', String(row.location_id));
            } catch (error) {
                if (error instanceof RegistryError && error.status === 403) continue;
                throw error;
            }
            if (total >= offset && rows.length < 50) rows.push(this.retention(actor.workspaceId, this.orders.get(actor.workspaceId, String(row.order_id)), policy, now));
            total++;
        }
        const pages = Math.max(1, Math.ceil(total / 50));
        if (page > pages) throw new RegistryError(422, 'Retention page out of range');
        return { policy, rows, page, pages, total };
    }
    beginCleanup(actor: User, orderId: string, revision: number, now = Date.now()): Order { return this.transaction(() => { const order = this.orders.get(actor.workspaceId, orderId); this.authorize(actor, 'photo.delete', order.locationId); const policy = this.policy(actor.workspaceId); if (policy.revision !== revision)
        throw new RegistryError(409, 'Photo policy changed; refresh before confirming'); const row = this.retention(actor.workspaceId, order, policy, now); if (!row.eligible)
        throw new RegistryError(409, row.exclusionReason!); return this.orders.beginCollectionDeleteInTransaction(actor, orderId); }); }
    recordAccess(claim: PhotoClaim, index: number, operation: 'view' | 'download'): void { this.audit(this.issuer(claim), `photo.claim.${operation}`, `${claim.id}:${claim.orderId}:${index}`, 'succeeded'); }
}
