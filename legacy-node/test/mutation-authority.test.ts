import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { openDatabase } from '../src/database.js';
import { DeviceRegistry } from '../src/devices/store.js';
import { TelemetryStore } from '../src/devices/telemetry.js';
import { AnalyticsStore } from '../src/devices/analytics.js';
import { OrderStore } from '../src/orders.js';
import { RegistryError } from '../src/devices/types.js';
import type { Permission } from '../src/permissions.js';
import type { User } from '../src/types.js';

test('device and diagnostic mutations authorize while holding the write transaction', () => {
  const db = openDatabase(':memory:');
  try {
    db.prepare('INSERT INTO workspaces(id,name) VALUES (?,?)').run('workspace', 'Workspace');
    const actor = { id: 'actor', email: 'actor@example.com', workspaceId: 'workspace', workspaceName: 'Workspace', role: 'admin' } satisfies User;
    const permissions: Permission[] = [];
    const authorize = (_actor: User, permission: Permission) => {
      assert.equal(db.isTransaction, true, `${permission} authorization must share the mutation transaction`);
      permissions.push(permission);
    };
    const audit = (subject: User, action: string, target: string, outcome: string) => db.prepare('INSERT INTO audit(workspace_id,actor_id,action,target,outcome,created_at) VALUES (?,?,?,?,?,?)').run(subject.workspaceId, subject.id, action, target, outcome, Date.now());
    const registry = new DeviceRegistry(db, audit, authorize);
    const first = registry.addLocation(actor, { name: 'First' });
    registry.updateLocation(actor, first.id, { name: 'First updated' });
    const empty = registry.addLocation(actor, { name: 'Empty' });
    registry.deleteLocation(actor, empty.id);
    const second = registry.addLocation(actor, { name: 'Second' });
    const device = registry.register(actor, { name: 'Booth', serial: 'AUTH-1', model: 'Mini', locationId: first.id });
    registry.update(actor, device.id, { name: 'Moved booth', locationId: second.id });
    registry.issueCredential(actor, device.id);
    registry.revokeCredential(actor, device.id);
    registry.issueCredential(actor, device.id);

    const analytics = new AnalyticsStore(db);
    const orders = new OrderStore(db, analytics, audit, authorize);
    const telemetry = new TelemetryStore(db, audit, analytics, orders, authorize);
    telemetry.command(actor, device.id, randomUUID());
    registry.deleteDevice(actor, device.id);

    for (const permission of ['location.create', 'location.update', 'location.delete', 'device.create', 'device.update', 'device.transfer', 'device.credentials', 'device.diagnose', 'device.delete'] satisfies Permission[]) {
      assert.ok(permissions.includes(permission), `${permission} mutation was exercised`);
    }
  } finally { db.close(); }
});

test('direct store mutations preserve denied authorization as 403 without writing', () => {
  const db = openDatabase(':memory:');
  try {
    db.prepare('INSERT INTO workspaces(id,name) VALUES (?,?)').run('workspace', 'Workspace');
    const actor = { id: 'denied', email: 'denied@example.com', workspaceId: 'workspace', workspaceName: 'Workspace', role: 'viewer' } satisfies User;
    const denied = () => { throw new RegistryError(403, 'Permission required'); };
    const audit = () => { throw new Error('audit must not run'); };
    const registry = new DeviceRegistry(db, audit, denied);
    assert.throws(() => registry.addLocation(actor, { name: 'Forbidden' }), error => error instanceof RegistryError && error.status === 403);
    assert.equal(registry.locations(actor.workspaceId).length, 0);

    const analytics = new AnalyticsStore(db);
    const orders = new OrderStore(db, analytics, audit, denied);
    const telemetry = new TelemetryStore(db, audit, analytics, orders, denied);
    assert.throws(() => telemetry.command(actor, randomUUID(), randomUUID()), error => error instanceof RegistryError && error.status === 403);
    assert.equal(db.prepare('SELECT COUNT(*) AS count FROM device_commands').get()?.count, 0);
  } finally { db.close(); }
});
