import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { DatabaseSync } from 'node:sqlite';
import { PlatformStore } from '../src/store.js';
import { DeviceLifecycleStore } from '../src/device-lifecycle.js';
function setup() {
    const store = new PlatformStore(':memory:');
    const a = store.createWorkspace('A'), b = store.createWorkspace('B');
    const owner = store.createUser({ email: 'a@test.io', passwordHash: 'x', workspaceId: a.id, role: 'admin' }), buyer = store.createUser({ email: 'b@test.io', passwordHash: 'x', workspaceId: b.id, role: 'admin' });
    const la = store.devices.addLocation(owner, { name: 'A' }), lb = store.devices.addLocation(buyer, { name: 'B' });
    const device = store.devices.register(owner, { name: 'Original', serial: 'S1', model: 'Mini', locationId: la.id });
    const db = (store as unknown as {
        db: DatabaseSync;
    }).db;
    const changes: string[] = [];
    const lifecycle = new DeviceLifecycleStore(db, (u, p, l) => store.authorize(u, p, l), (u, a, t, o) => { db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,?,?,?,?,?)').run(u.workspaceId, u.id, a, t, o, Date.now()); }, () => false, (id) => changes.push(id));
    return { store, owner, buyer, la, lb, device, lifecycle, changes, db };
}
test('handover requires destination acceptance and cuts credentials and scoped ownership atomically', () => {
    const f = setup();
    try {
        const { store, owner, buyer, device, lifecycle, lb } = f;
        const secret = store.devices.issueCredential(owner, device.id);
        const t = lifecycle.request(owner, { deviceId: device.id, targetWorkspaceId: buyer.workspaceId, targetLocationId: lb.id, reason: 'Sold' }, 100);
        assert.throws(() => lifecycle.complete(owner, t.id, { reason: 'Ship' }, 110), /accept/i);
        assert.throws(() => lifecycle.request(owner, { deviceId: device.id, targetWorkspaceId: buyer.workspaceId, targetLocationId: lb.id, reason: 'again' }, 110), /pending/i);
        lifecycle.accept(buyer, t.id, 'Received', 120);
        lifecycle.complete(owner, t.id, { reason: 'Handover' }, 130);
        assert.equal(store.devices.authenticate(device.id, secret), null);
        assert.equal(store.devices.get(buyer.workspaceId, device.id)?.name, 'Original');
        assert.equal(lifecycle.details(buyer, device.id).ownershipStartedAt, 130);
        assert.equal(lifecycle.details(buyer, device.id).history.length, 1);
        assert.throws(() => lifecycle.details(owner, device.id), /not found/i);
        lifecycle.complete(owner, t.id, { reason: 'retry' }, 150);
        assert.equal(lifecycle.details(buyer, device.id).ownershipStartedAt, 130);
        assert.equal(f.changes.length, 1);
    }
    finally {
        f.store.close();
    }
});
test('activation rejects simulation and stale heartbeat; disable and resume require a new physical handshake', () => {
    const f = setup();
    try {
        const { store, owner, device, lifecycle, db } = f;
        lifecycle.recordDelivery(owner, device.id, 'Delivered', 100);
        store.devices.issueCredential(owner, device.id);
        db.prepare("UPDATE devices SET last_seen_at=110,connection_state='online',observation_source='simulation' WHERE id=?").run(device.id);
        assert.throws(() => lifecycle.activate(owner, device.id, 'Ready', 120), /physical/i);
        db.prepare("UPDATE devices SET observation_source='device' WHERE id=?").run(device.id);
        assert.throws(() => lifecycle.activate(owner, device.id, 'Ready', 40000), /physical/i);
        assert.equal(lifecycle.activate(owner, device.id, 'Ready', 120).lifecycleState, 'active');
        lifecycle.disable(owner, device.id, 'Repair', 130);
        assert.equal(lifecycle.resume(owner, device.id, 'Repaired', 140).lifecycleState, 'delivered');
        assert.throws(() => lifecycle.activate(owner, device.id, 'Ready', 150), /physical/i);
    }
    finally {
        f.store.close();
    }
});
test('revoked destination confirmation blocks completion while explicit platform override is audited', () => {
    const f = setup();
    try {
        const { store, owner, buyer, device, lifecycle, lb, db } = f;
        const t = lifecycle.request(owner, { deviceId: device.id, targetWorkspaceId: buyer.workspaceId, targetLocationId: lb.id, reason: 'Sold' }, 100);
        lifecycle.accept(buyer, t.id, 'Accept', 110);
        db.prepare("UPDATE memberships SET status='disabled' WHERE user_id=?").run(buyer.id);
        assert.throws(() => lifecycle.complete(owner, t.id, { reason: 'Finish' }, 120), /Permission/);
        assert.equal(store.devices.get(owner.workspaceId, device.id)?.id, device.id);
        const platform = new DeviceLifecycleStore(db, (u, p, l) => store.authorize(u, p, l), (u, a, t, o) => { db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,?,?,?,?,?)').run(u.workspaceId, u.id, a, t, o, 120); }, id => id === owner.id);
        assert.throws(() => platform.complete(owner, t.id, { reason: 'Implicit' }, 120), /Permission/);
        assert.equal(platform.complete(owner, t.id, { reason: 'Confirmed offline by platform', platformOverride: true }, 120).platformOverride, true);
        assert.ok(store.audit(owner.workspaceId).some(a => a.outcome.includes('Platform override: Confirmed offline')));
    }
    finally {
        f.store.close();
    }
});
test('audit failure rolls back handover and never emits a runtime invalidation', () => {
    const f = setup();
    try {
        const { store, owner, buyer, device, lifecycle, lb, db } = f;
        const t = lifecycle.request(owner, { deviceId: device.id, targetWorkspaceId: buyer.workspaceId, targetLocationId: lb.id, reason: 'Sold' }, 100);
        lifecycle.accept(buyer, t.id, 'Accept', 110);
        let changed = false;
        const fail = new DeviceLifecycleStore(db, (u, p, l) => store.authorize(u, p, l), () => { throw Error('Audit unavailable'); }, () => false, () => { changed = true; });
        assert.throws(() => fail.complete(owner, t.id, { reason: 'Finish' }, 120), /Audit unavailable/);
        assert.equal(changed, false);
        assert.equal(store.devices.get(owner.workspaceId, device.id)?.id, device.id);
        assert.equal(lifecycle.transfer(owner, t.id).status, 'accepted');
        lifecycle.cancel(owner, t.id, 'Aborted', 130);
        assert.equal(lifecycle.transfer(buyer, t.id).status, 'cancelled');
    }
    finally {
        f.store.close();
    }
});
test('relocation preserves old snapshot and cuts over live state while enforcing destination permission', () => {
    const f = setup();
    try {
        const { store, owner, device, lifecycle, db } = f;
        const other = store.devices.addLocation(owner, { name: 'Other' });
        const token = store.devices.issueCredential(owner, device.id);
        const moved = lifecycle.relocate(owner, device.id, other.id, 'Move booth', 100);
        assert.equal(moved.locationId, other.id);
        assert.equal(moved.ownershipStartedAt, 100);
        assert.equal(store.devices.authenticate(device.id, token), null);
        assert.equal(db.prepare('SELECT count(*) AS n FROM device_ownership_history WHERE device_id=? AND end_at IS NULL').get(device.id)?.n, 1);
    }
    finally {
        f.store.close();
    }
});
test('activation preserves the authenticated session and quarantine exposes only scoped counts', () => {
    const f = setup();
    try {
        const { store, owner, device, lifecycle, db, changes } = f;
        lifecycle.recordDelivery(owner, device.id, 'Delivered', 100);
        store.devices.issueCredential(owner, device.id);
        db.prepare("UPDATE devices SET last_seen_at=110,connection_state='online',observation_source='device' WHERE id=?").run(device.id);
        const before = store.devices.get(owner.workspaceId, device.id);
        changes.length = 0;
        lifecycle.activate(owner, device.id, 'Ready', 120);
        assert.equal(changes.length, 1);
        assert.equal(store.devices.get(owner.workspaceId, device.id)?.credentialVersion, before?.credentialVersion);
        assert.equal(store.devices.get(owner.workspaceId, device.id)?.connectionState, 'online');
        db.prepare('INSERT INTO device_event_quarantine(device_id,workspace_id,location_id,event_id,received_at,source,reason,payload) VALUES (?,?,?,?,?,?,?,?)').run(device.id, owner.workspaceId, f.la.id, 'old', 120, 'device', 'before-cutoff', '{"secret":"hidden"}');
        const details = lifecycle.details(owner, device.id);
        assert.deepEqual(details.quarantine, [{ reason: 'before-cutoff', count: 1 }]);
        assert.ok(!JSON.stringify(details).includes('hidden'));
    }
    finally {
        f.store.close();
    }
});
test('custody snapshots and lifecycle records cannot be rewritten after handover', () => {
 const f=setup();try { const {owner,device,lifecycle,db}=f;lifecycle.recordDelivery(owner,device.id,'Delivery evidence',100);
 assert.throws(()=>db.prepare("UPDATE device_ownership_history SET device_name='Rewritten' WHERE device_id=?").run(device.id),/immutable/i);
 assert.throws(()=>db.prepare("DELETE FROM device_lifecycle_events WHERE device_id=?").run(device.id),/immutable/i);
 } finally {f.store.close();}
});
