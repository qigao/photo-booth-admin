import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID, createHash } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { PlatformStore } from '../src/store.js';
import { OrderStore } from '../src/orders.js';
import { PhotoDeliveryStore } from '../src/photo-delivery.js';
function fixture() {
    const dir = mkdtempSync(join(tmpdir(), 'delivery-')), file = join(dir, 'test.db'), store = new PlatformStore(file), db = new DatabaseSync(file);
    db.exec('PRAGMA foreign_keys=ON');
    const workspace = store.createWorkspace('Delivery'), actor = store.createUser({ email: 'delivery@test.com', passwordHash: 'secret', workspaceId: workspace.id, role: 'admin' });
    const location = store.devices.addLocation(actor, { name: 'Original' }), device = store.devices.register(actor, { name: 'Camera', serial: 'DELIVERY', model: 'Mini', locationId: location.id });
    const orderId = randomUUID(), now = Date.now();
    store.orders.ingest(device, { orderId, transactionId: randomUUID(), amountMinor: 100, currency: 'CNY', paidAt: now, photoCount: 1, photos: [`${workspace.id}/${device.id}/${orderId}/a.jpg`] }, 'device', now);
    let fail = false;
    const audit = (a: typeof actor, p: string, t: string, o: string) => { if (fail)
        throw Error('audit unavailable'); db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,?,?,?,?,?)').run(a.workspaceId, a.id, p, t, o, Date.now()); };
    const orders = new OrderStore(db, store.analytics, audit, (a, p, l) => store.authorize(a, p, l));
    const delivery = new PhotoDeliveryStore(db, orders, (a, p, l) => store.authorize(a, p, l), audit);
    return { store, db, actor, device, orderId, now, delivery, fail: () => { fail = true; }, close: () => { db.close(); store.close(); rmSync(dir, { recursive: true, force: true }); } };
}
test('claims expose secret once, store digest only, and enforce expiry/revocation/download', () => {
    const f = fixture();
    try {
        const issued = f.delivery.issue(f.actor, f.orderId, { download: false }, f.now);
        assert.match(issued.token, /^[A-Za-z0-9_-]{43}$/);
        const row = f.db.prepare('SELECT * FROM photo_claims').get()!;
        assert.equal(row.token_hash, createHash('sha256').update(issued.token).digest('hex'));
        assert.ok(!JSON.stringify(row).includes(issued.token));
        assert.ok(!JSON.stringify(f.delivery.list(f.actor, f.orderId)).includes(issued.token));
        assert.equal(f.delivery.resolve(issued.token, 'view', f.now).order.orderId, f.orderId);
        assert.throws(() => f.delivery.resolve(issued.token, 'download', f.now));
        assert.throws(() => f.delivery.resolve(issued.token, 'view', issued.claim.expiresAt));
        f.delivery.revoke(f.actor, issued.claim.id);
        assert.throws(() => f.delivery.resolve(issued.token, 'view', f.now));
    }
    finally {
        f.close();
    }
});
test('retention deadlines, holds, revision checks and disabled-policy pending retry', () => {
    const f = fixture();
    try {
        const p = f.delivery.setPolicy(f.actor, { revision: 0, claimTTLSeconds: 120, signedTTLSeconds: 30, retentionDays: 1 });
        assert.equal(p.revision, 1);
        assert.throws(() => f.delivery.setPolicy(f.actor, { ...p, revision: 0 }));
        assert.throws(() => f.delivery.setPolicy(f.actor, { ...p, signedTTLSeconds: 901 }));
        assert.throws(() => f.delivery.beginCleanup(f.actor, f.orderId, 1, f.now));
        const due = f.now + 86400000;
        assert.equal(f.delivery.preview(f.actor, null, 'device', due).rows[0].eligible, true);
        assert.equal(f.delivery.preview(f.actor, null, 'simulation', due).rows.length, 0);
        f.delivery.hold(f.actor, f.orderId, true, 'Keep requested');
        assert.equal(f.delivery.preview(f.actor, null, 'device', due).rows[0].held, true);
        assert.throws(() => f.delivery.beginCleanup(f.actor, f.orderId, 1, due));
        f.delivery.hold(f.actor, f.orderId, false, 'Released');
        assert.equal(f.delivery.beginCleanup(f.actor, f.orderId, 1, due).collectionState, 'pending');
        assert.throws(() => f.delivery.hold(f.actor, f.orderId, true, 'Too late'));
        const disabled = f.delivery.setPolicy(f.actor, { ...p, retentionDays: null });
        assert.equal(f.delivery.beginCleanup(f.actor, f.orderId, disabled.revision, due).collectionState, 'pending');
    }
    finally {
        f.close();
    }
});
test('audit failure rolls back claim, policy and hold mutations', () => {
    const f = fixture();
    try {
        f.fail();
        assert.throws(() => f.delivery.issue(f.actor, f.orderId, { download: true }), /audit/);
        assert.equal(f.delivery.list(f.actor, f.orderId).length, 0);
        assert.throws(() => f.delivery.setPolicy(f.actor, { revision: 0, claimTTLSeconds: 60, signedTTLSeconds: 15, retentionDays: 1 }), /audit/);
        assert.equal(f.delivery.policy(f.actor.workspaceId).revision, 0);
        assert.throws(() => f.delivery.hold(f.actor, f.orderId, true, 'Keep'), /audit/);
        assert.equal(f.delivery.preview(f.actor, null, 'device').rows[0].held, false);
    }
    finally {
        f.close();
    }
});
test('claims retain original scope after device removal and reject current disabled issuer', () => {
    const f = fixture();
    try {
        const issued = f.delivery.issue(f.actor, f.orderId, { download: true }, f.now);
        const original = f.delivery.resolve(issued.token, 'view', f.now).order;
        f.store.devices.deleteDevice(f.actor, f.device.id);
        assert.equal(f.delivery.resolve(issued.token, 'view', f.now).order.locationId, original.locationId);
        f.db.prepare("UPDATE memberships SET status='disabled' WHERE user_id=? AND workspace_id=?").run(f.actor.id, f.actor.workspaceId);
        assert.throws(() => f.delivery.resolve(issued.token, 'view', f.now), /not found/);
        assert.throws(() => f.delivery.issue(f.actor, f.orderId, { download: false }), /Permission/);
    }
    finally {
        f.close();
    }
});
test('single-order immutable claims and source/location-filtered preview', () => {
    const f = fixture();
    try {
        const first = f.delivery.issue(f.actor, f.orderId, { download: true });
        const other = randomUUID();
        f.store.orders.ingest(f.device, { orderId: other, transactionId: randomUUID(), amountMinor: 200, currency: 'CNY', paidAt: f.now, photoCount: 1, photos: [`${f.actor.workspaceId}/${f.device.id}/${other}/b.jpg`] }, 'simulation', f.now);
        assert.equal(f.delivery.resolve(first.token, 'view').order.orderId, f.orderId);
        assert.throws(() => f.db.prepare('UPDATE photo_claims SET order_id=? WHERE id=?').run(other, first.claim.id), /immutable/);
        assert.equal(f.delivery.preview(f.actor, [], 'device').rows.length, 0);
        assert.equal(f.delivery.preview(f.actor, null, 'simulation').rows[0].order.orderId, other);
    }
    finally {
        f.close();
    }
});
test('cleanup audit failure rolls back all collection and photo tombstones', () => {
    const f = fixture();
    try {
        f.delivery.setPolicy(f.actor, { revision: 0, claimTTLSeconds: 60, signedTTLSeconds: 15, retentionDays: 1 });
        f.fail();
        assert.throws(() => f.delivery.beginCleanup(f.actor, f.orderId, 1, f.now + 86400000), /audit/);
        assert.equal(f.store.orders.get(f.actor.workspaceId, f.orderId).collectionState, undefined);
        assert.deepEqual(f.store.orders.get(f.actor.workspaceId, f.orderId).photoStates, {});
    }
    finally {
        f.close();
    }
});
test('preview is bounded to 50 rows and deadlines use receipt time', () => {
    const f = fixture();
    try {
        for (let index = 0; index < 55; index++) {
            const id = randomUUID();
            f.store.orders.ingest(f.device, { orderId: id, transactionId: randomUUID(), amountMinor: 100, currency: 'CNY', paidAt: f.now - 86400000 * 5, photoCount: 0, photos: [] }, 'device', f.now);
        }
        const p = f.delivery.setPolicy(f.actor, { revision: 0, claimTTLSeconds: 60, signedTTLSeconds: 15, retentionDays: 1 }), preview = f.delivery.preview(f.actor, null, 'device', f.now);
        assert.equal(preview.rows.length, 50);
        assert.ok(preview.rows.every(row => row.dueAt === f.now + 86400000 && !row.eligible));
        assert.equal(p.claimTTLSeconds, 60);
        assert.equal(preview.total, 56);
        assert.equal(preview.pages, 2);
        assert.equal(preview.page, 1);
        const second = f.delivery.preview(f.actor, null, 'device', f.now, 2);
        assert.equal(second.rows.length, 6);
        assert.equal(new Set([...preview.rows, ...second.rows].map(row => row.order.orderId)).size, 56);
        for (const page of [0, -1, 1.5, 3, NaN]) assert.throws(() => f.delivery.preview(f.actor, null, 'device', f.now, page), /page/);
        f.db.prepare("UPDATE memberships SET status='disabled' WHERE user_id=? AND workspace_id=?").run(f.actor.id, f.actor.workspaceId);
        const revoked = f.delivery.preview(f.actor, null, 'device', f.now);
        assert.equal(revoked.total, 0);
        assert.equal(revoked.rows.length, 0);
        assert.equal(revoked.pages, 1);
        assert.throws(() => f.delivery.preview(f.actor, null, 'device', f.now, 2), /page/);
    }
    finally {
        f.close();
    }
});
test('active claims remain listed ahead of more than 50 expired historical links', () => {
    const f = fixture();
    try {
        const active = f.delivery.issue(f.actor, f.orderId, { download: false, ttlSeconds: 2592000 }, f.now);
        for (let index = 1; index <= 55; index++) f.delivery.issue(f.actor, f.orderId, { download: false, ttlSeconds: 60 }, f.now + index * 61000);
        const now = f.now + 56 * 61000, claims = f.delivery.list(f.actor, f.orderId, now);
        assert.equal(claims.length, 50);
        assert.equal(claims[0].id, active.claim.id);
        f.delivery.revoke(f.actor, active.claim.id);
        assert.throws(() => f.delivery.resolve(active.token, 'view', now));
    } finally { f.close(); }
});
test('issuance limits each order to 20 currently active links and frees revoked or expired slots', () => {
    const f = fixture();
    try {
        const claims = Array.from({ length: 20 }, () => f.delivery.issue(f.actor, f.orderId, { download: false, ttlSeconds: 60 }, f.now));
        assert.throws(() => f.delivery.issue(f.actor, f.orderId, { download: false }, f.now), (error: unknown) => error instanceof Error && error.message.includes('20 active links') && 'status' in error && error.status === 409);
        assert.equal(f.delivery.list(f.actor, f.orderId, f.now).length, 20);
        f.delivery.revoke(f.actor, claims[0].claim.id);
        f.delivery.issue(f.actor, f.orderId, { download: false, ttlSeconds: 60 }, f.now);
        f.delivery.issue(f.actor, f.orderId, { download: false, ttlSeconds: 60 }, f.now + 60000);
    } finally { f.close(); }
});
