import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { parseEvent } from '../src/devices/telemetry.js';
import { PlatformStore } from '../src/store.js';

test('telemetry deduplicates events and diagnostic commands enforce scope, audit and expiry', () => {
  const store = new PlatformStore(':memory:');
  try {
    assert.ok(store.telemetry, 'persisted telemetry and commands must exist');
    const ws = store.createWorkspace('Studio');
    const actor = store.createUser({ email: 'a@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
    const viewer = store.createUser({email:'denied@test.com',passwordHash:'test',workspaceId:ws.id,role:'viewer'});
    const location = store.devices.addLocation(actor, { name: 'Lobby' });
    const device = store.devices.register(actor, { name: 'Booth', serial: 'MQ-1', model: 'Mini', locationId: location.id });
    store.devices.issueCredential(actor, device.id);
    const event = { v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: 'sim-1', config: '1' };
    assert.equal(store.telemetry.ingest(device, event, 1000), true);
    assert.equal(store.telemetry.ingest(device, event, 2000), false);
    assert.equal(store.devices.get(ws.id, device.id)?.lastSeenAt, 1000);
    assert.throws(() => store.telemetry.ingest(device, { ...event, id: randomUUID(), health: 'invented' }), /Invalid/);
    assert.throws(() => store.telemetry.command(viewer, device.id, randomUUID(), 1000), /Permission/);
    assert.throws(() => store.telemetry.command({ ...actor, workspaceId: 'other' }, device.id, randomUUID(), 1000), /Permission/);
    const key = randomUUID();
    const command = store.telemetry.command(actor, device.id, key, 1000);
    assert.equal(store.telemetry.command(actor, device.id, key, 1100).id, command.id);
    assert.equal(command.status, 'pending');
    assert.equal(store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'ack', commandId: command.id }, 1200), true);
    assert.equal(store.telemetry.commands(ws.id, device.id)[0].status, 'acknowledged');
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'result', commandId: command.id, outcome: 'succeeded', message: 'Camera responds' }, 1300);
    assert.equal(store.telemetry.commands(ws.id, device.id)[0].status, 'succeeded');
    const pending = store.telemetry.command(actor, device.id, randomUUID(), 1400);
    store.telemetry.sweep(32000);
    assert.equal(store.telemetry.commands(ws.id, device.id).find(c => c.id === pending.id)?.status, 'timed-out');
    assert.equal(store.devices.get(ws.id, device.id)?.connectionState, 'stale');
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'result', commandId: pending.id, outcome: 'succeeded', message: 'Late' }, 33000);
    assert.equal(store.telemetry.commands(ws.id, device.id).find(c => c.id === pending.id)?.status, 'timed-out');
    assert.ok(store.audit(ws.id).some(a => a.action === 'device.command.created' && a.target === command.id));
    assert.equal(store.telemetry.commands('other', device.id).length, 0);
  } finally { store.close(); }
});


test('restarts preserve command identity and event dedupe; audit failure rolls back receipts and creation', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'frame-telemetry-')); const file = join(dir, 'admin.sqlite');
  let store = new PlatformStore(file);
  try {
    const ws = store.createWorkspace('Persist');
    const actor = store.createUser({ email: 'persist@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
    const location = store.devices.addLocation(actor, { name: 'Lab' });
    const device = store.devices.register(actor, { name: 'Persist', serial: 'P-1', model: 'Mini', locationId: location.id });
    store.devices.issueCredential(actor, device.id);
    const now = Date.now();
    const heartbeat = { v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: 'sim', config: '1' };
    store.telemetry.ingest(device, heartbeat, now);
    const key = randomUUID(); const command = store.telemetry.command(actor, device.id, key, now);
    store.close(); store = new PlatformStore(file); store.telemetry.recover();
    assert.equal(store.devices.get(ws.id, device.id)?.connectionState, 'stale');
    assert.equal(store.telemetry.ingest(device, heartbeat), false);
    assert.equal(store.devices.get(ws.id, device.id)?.connectionState, 'stale');
    assert.equal(store.telemetry.command(actor, device.id, key).id, command.id);
    const receipt = { v: 1, id: randomUUID(), type: 'result', commandId: command.id, outcome: 'failed', message: 'Camera missing' };
    const inspector = new DatabaseSync(file);
    try {
      inspector.exec("CREATE TRIGGER reject_command_audit BEFORE INSERT ON audit WHEN NEW.action LIKE 'device.command.%' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
      assert.throws(() => store.telemetry.ingest(device, receipt), /audit failure/);
      assert.equal(store.telemetry.commands(ws.id, device.id)[0].status, 'pending');
      inspector.exec('DROP TRIGGER reject_command_audit;');
      assert.equal(store.telemetry.ingest(device, receipt), true);
      assert.equal(store.telemetry.commands(ws.id, device.id)[0].status, 'failed');
      inspector.exec("CREATE TRIGGER reject_command_audit BEFORE INSERT ON audit WHEN NEW.action LIKE 'device.command.%' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
      assert.throws(() => store.telemetry.command(actor, device.id, randomUUID()), /audit failure/);
      assert.equal(store.telemetry.commands(ws.id, device.id).length, 1);
    } finally { inspector.close(); }
  } finally { store.close(); await rm(dir, { recursive: true, force: true }); }
});


test('protocol enum validation rejects arrays rather than coercing them to strings', () => {
  assert.throws(() => parseEvent({ v: 1, id: randomUUID(), type: 'heartbeat', availability: ['available'], health: 'healthy', firmware: 'sim', config: '1' }), /Invalid/);
});
