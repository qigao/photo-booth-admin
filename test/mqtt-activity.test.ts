import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';

test('MQTT monitor is bounded, workspace-scoped and omits arbitrary payload strings', () => {
  const store = new PlatformStore(':memory:');
  try {
    const ws = store.createWorkspace('Monitor');
    const actor = store.createUser({ email: 'm@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
    const site = store.devices.addLocation(actor, { name: 'Site' });
    const device = store.devices.register(actor, { name: 'Device', serial: 'MON-1', model: 'Mini', locationId: site.id });
    const password = store.devices.issueCredential(actor, device.id);
    store.telemetry.received(device, { v: 1, id: randomUUID(), type: 'result', commandId: randomUUID(), outcome: 'succeeded', message: password }, true);
    store.telemetry.received(device, { v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: password, config: password }, false);
    const entries = store.telemetry.traffic(ws.id);
    assert.equal(entries.length, 2);
    assert.match(entries[0].summary, /Event ignored: duplicate or unavailable/);
    assert.doesNotMatch(JSON.stringify(entries), new RegExp(password));
    assert.deepEqual(store.telemetry.traffic('foreign'), []);
    assert.throws(() => store.telemetry.received(device, { type: 'CONNECT', password }, true));
    for (let i = 0; i < 1100; i++) store.telemetry.forwarded(device, randomUUID());
    assert.equal(store.telemetry.traffic(ws.id).length, 100);
    assert.equal(store.telemetry.traffic(ws.id)[0].sequence, 1102);
    for (let i = 0; i < 1000; i++) store.telemetry.forwarded({ ...device, workspaceId: 'another' }, randomUUID());
    assert.equal(store.telemetry.traffic(ws.id).length, 0);
  } finally { store.close(); }
});
