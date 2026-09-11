import { removeDealerMigrations } from './schema-fixtures.js';
import { DatabaseSync } from 'node:sqlite';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { once } from 'node:events';
import { connectAsync } from 'mqtt';
import WebSocket from 'ws';
import { attachRuntime } from '../src/devices/runtime.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import type { AddressInfo } from 'node:net';

test('deleting map locations/devices retains history, revokes credentials and enforces membership', () => {
  const store = new PlatformStore(':memory:');
  try {
    assert.equal(typeof store.devices.deleteLocation, 'function');
    const ws = store.createWorkspace('Map actions');
    const actor = store.createUser({ email: 'a@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
    const site = store.devices.addLocation(actor, { name: 'Venue' });
    const device = store.devices.register(actor, { name: 'Camera', serial: 'MAP-ACTIONS', model: 'Mini', locationId: site.id });
    const token = store.devices.issueCredential(actor, device.id);
    const command = store.telemetry.command(actor, device.id, randomUUID());
    assert.throws(() => store.devices.deleteLocation(actor, site.id), /devices/i);
    const restricted=store.createUser({email:'denied@test.com',passwordHash:'test',workspaceId:actor.workspaceId,role:'viewer'});
    assert.throws(() => store.devices.deleteLocation(restricted, site.id), /Permission/);
    assert.throws(() => store.devices.deleteLocation({ ...actor, workspaceId: 'foreign' }, site.id), /Permission/);
    assert.throws(() => store.devices.deleteDevice(restricted, device.id), /Permission/);
    assert.throws(() => store.devices.deleteDevice({ ...actor, workspaceId: 'foreign' }, device.id), /Permission/);
    store.devices.deleteDevice(actor, device.id);
    assert.equal(store.devices.get(ws.id, device.id), null);
    assert.equal(store.devices.authenticate(device.id, token), null);
    assert.equal(store.devices.list(ws.id).length, 0);
    assert.equal(store.devices.locationSummaries(ws.id)[0].total, 0);
    assert.equal(store.telemetry.commands(ws.id, device.id)[0].id, command.id);
    assert.equal(store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'offline' }), false);
    assert.throws(() => store.telemetry.command(actor, device.id, randomUUID()), /not found/);
    store.devices.deleteLocation(actor, site.id);
    assert.equal(store.devices.locations(ws.id).length, 0);
    assert.throws(() => store.devices.register(actor, { name: 'New', serial: 'NEW', model: 'Mini', locationId: site.id }), /Location/);
    assert.throws(() => store.devices.updateLocation(actor, site.id, { name: 'Back' }), /not found/);
    assert.ok(store.audit(ws.id).some(entry => entry.action === 'device.deleted'));
    assert.ok(store.audit(ws.id).some(entry => entry.action === 'location.deleted'));
  } finally { store.close(); }
});

test('map CRUD JSON actions enforce CSRF and roles; Overview is read-only', async () => {
  const store = new PlatformStore(':memory:');
  const ws = store.createWorkspace('UI');
  const admin = store.createUser({ email: 'a@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
  const viewer = store.createUser({ email: 'v@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'viewer' });
  const a = store.createSession(admin.id), v = store.createSession(viewer.id);
  const server = createApp({ store }).listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const post = (path: string, values: Record<string,string>, session = a) => fetch(base + path, { method: 'POST', redirect: 'manual', headers: { Accept: 'application/json', Cookie: `frame_session=${session.token}` }, body: new URLSearchParams({ _csrf: session.csrf, ...values }) });
  try {
    assert.equal((await post('/locations', { name: 'Map venue', latitude: '1', longitude: '2' })).status, 200);
    const site = store.devices.locations(ws.id)[0];
    const devicePage = await fetch(base + '/devices', { headers: { Cookie: `frame_session=${a.token}` } });
    const deviceHtml = await devicePage.text();
    assert.match(deviceHtml, /<dialog[^>]+id="register-device"/);
    assert.match(deviceHtml, /registerDeviceDialog\.showModal\(\)/);
    assert.equal((await post('/devices', { name: 'Map camera', serial: 'MAP-HTTP', model: 'Mini', locationId: site.id })).status, 200);
    const device = store.devices.list(ws.id)[0];
    assert.equal((await post(`/devices/${device.id}`, { name: 'Edited', locationId: site.id })).status, 200);
    assert.equal((await post(`/locations/${site.id}/delete`, {})).status, 409);
    assert.equal((await post(`/devices/${device.id}/delete`, {}, v)).status, 403);
    assert.equal((await post(`/devices/${device.id}/delete`, { _csrf: '' })).status, 403);
    assert.equal((await post(`/devices/${device.id}/delete`, {})).status, 200);
    assert.equal((await post(`/locations/${site.id}/delete`, {})).status, 200);
    const snapshot = await fetch(base + '/locations/map', { headers: { Cookie: `frame_session=${a.token}` } });
    assert.deepEqual(await snapshot.json(), { locations: [], devices: [] });
    for (const path of ['/', '/locations']) {
      const response = await fetch(base + path, { headers: { Cookie: `frame_session=${a.token}` } });
      const html = await response.text();
      if (path === '/') {
        assert.match(html, /data-editable="false"/);
        assert.doesNotMatch(html, /data-map-manager|data-device-editor|data-map-add/);
        assert.match(html, /data-event-kind="mqtt"/); assert.doesNotMatch(html, /data-mqtt-panel/);
      } else {
        assert.match(html, /data-map-manager/); assert.match(html, /data-device-editor/); assert.match(html, /data-map-add/);
      }
      const readOnly = await fetch(base + path, { headers: { Cookie: `frame_session=${v.token}` } });
      assert.doesNotMatch(await readOnly.text(), /data-map-manager/);
    }
  } finally { await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});


test('deleting a connected device disconnects MQTT and invalidates its live snapshot', { timeout: 10000 }, async () => {
  const store = new PlatformStore(':memory:');
  const ws = store.createWorkspace('Deletion');
  const admin = store.createUser({ email: 'delete@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
  const location = store.devices.addLocation(admin, { name: 'Venue' });
  const device = store.devices.register(admin, { name: 'Camera', serial: 'DELETE-LIVE', model: 'Mini', locationId: location.id });
  const secret = store.devices.issueCredential(admin, device.id);
  const session = store.createSession(admin.id);
  const server = createApp({ store }).listen(0, '127.0.0.1'); await once(server, 'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const runtime = await attachRuntime(server, store, { tickMs: 20 });
  const client = await connectAsync(base.replace('http:', 'ws:') + '/mqtt', { clientId: device.id, username: device.id, password: secret, keepalive: 10, reconnectPeriod: 0 });
  const live = new WebSocket(base.replace('http:', 'ws:') + '/live?device=' + device.id, { origin: base, headers: { Cookie: `frame_session=${session.token}` } });
  live.on('error', () => {});
  try {
    await once(live, 'open');
    const mqttClosed = new Promise<void>(resolve => client.once('close', resolve));
    store.devices.deleteDevice(admin, device.id);
    await mqttClosed;
    const deadline = Date.now() + 2000;
    while (live.readyState !== WebSocket.CLOSED && Date.now() < deadline) await new Promise(resolve => setTimeout(resolve, 10));
    assert.equal(live.readyState, WebSocket.CLOSED, 'deleted device must not leave a live stale detail connection');
    assert.equal(store.devices.authenticate(device.id, secret), null);
  } finally { live.terminate(); await client.endAsync(true); await runtime.close(); await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});


test('archive migration preserves existing registrations and deletion rolls back with audit failure', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'frame-map-delete-')); const file = join(dir, 'db.sqlite');
  let store = new PlatformStore(file);
  try {
    const ws = store.createWorkspace('Archive');
    const actor = store.createUser({ email: 'archive@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
    const site = store.devices.addLocation(actor, { name: 'Venue', latitude: 31, longitude: 121 });
    const device = store.devices.register(actor, { name: 'Camera', serial: 'ARCHIVE-1', model: 'Mini', locationId: site.id });
    const credential = store.devices.issueCredential(actor, device.id);
    store.close();
    const previous = new DatabaseSync(file);
    removeDealerMigrations(previous); previous.exec('ALTER TABLE locations DROP COLUMN deleted_at; ALTER TABLE devices DROP COLUMN deleted_at; DELETE FROM schema_migrations WHERE version>=5;'); previous.close();
    store = new PlatformStore(file);
    assert.equal(store.devices.locations(ws.id)[0].latitude, 31);
    assert.equal(store.devices.authenticate(device.id, credential)?.id, device.id);
    const inspector = new DatabaseSync(file);
    try {
      inspector.exec("CREATE TRIGGER fail_delete_audit BEFORE INSERT ON audit WHEN NEW.action LIKE '%.deleted' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
      assert.throws(() => store.devices.deleteDevice(actor, device.id), /audit failure/);
      assert.equal(store.devices.authenticate(device.id, credential)?.id, device.id);
      inspector.exec('DROP TRIGGER fail_delete_audit;');
      store.devices.deleteDevice(actor, device.id);
      inspector.exec("CREATE TRIGGER fail_delete_audit BEFORE INSERT ON audit WHEN NEW.action LIKE '%.deleted' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
      assert.throws(() => store.devices.deleteLocation(actor, site.id), /audit failure/);
      assert.equal(store.devices.locations(ws.id).length, 1);
      inspector.exec('DROP TRIGGER fail_delete_audit;');
      store.devices.deleteLocation(actor, site.id);
    } finally { inspector.close(); }
    store.close(); store = new PlatformStore(file);
    assert.equal(store.devices.locations(ws.id).length, 0); assert.equal(store.devices.list(ws.id).length, 0);
    assert.equal(store.devices.authenticate(device.id, credential), null);
    const history = new DatabaseSync(file);
    try { assert.ok(history.prepare('SELECT deleted_at FROM devices WHERE id=?').get(device.id)?.deleted_at); }
    finally { history.close(); }
  } finally { store.close(); await rm(dir, { recursive: true, force: true }); }
});
