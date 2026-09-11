import { removeDealerMigrations } from './schema-fixtures.js';
import { DatabaseSync } from 'node:sqlite';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from 'node:http';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import type { AddressInfo } from 'node:net';

test('locations validate coordinates and operational state; fleet summaries stay scoped and do not fabricate health', () => {
  const store = new PlatformStore(':memory:');
  try {
    const ws = store.createWorkspace('Maps');
    const admin = store.createUser({ email: 'maps@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
    const site = store.devices.addLocation(admin, { name: 'Lobby', address: 'Main street' });
    assert.equal(site.latitude, null, 'old and new locations start without invented coordinates');
    assert.equal(site.operatingStatus, 'active');
    assert.throws(() => store.devices.updateLocation(admin, site.id, { name: 'Lobby', latitude: '91', longitude: '0', operatingStatus: 'active' }), /coordinates/i);
    assert.throws(() => store.devices.updateLocation(admin, site.id, { name: 'Lobby', latitude: '', longitude: '2', operatingStatus: 'active' }), /coordinates/i);
    assert.throws(() => store.devices.updateLocation(admin, site.id, { name: 'Lobby', latitude: '1', longitude: '2', operatingStatus: 'broken' }), /status/i);
    assert.throws(() => store.devices.updateLocation(store.createUser({email:'denied@test.com',passwordHash:'test',workspaceId:admin.workspaceId,role:'viewer'}), site.id, {}), /Permission/);
    assert.throws(() => store.devices.updateLocation({ ...admin, workspaceId: 'other' }, site.id, {}), /Permission/);
    store.devices.updateLocation(admin, site.id, { name: 'Entrance', address: 'Updated', latitude: '0', longitude: '0', operatingStatus: 'maintenance' });
    assert.equal(store.devices.locations(ws.id)[0].latitude, 0);
    assert.equal(store.devices.locations(ws.id)[0].operatingStatus, 'maintenance');
    const device = store.devices.register(admin, { name: 'Camera', serial: 'MAP-1', model: 'Mini', locationId: site.id });
    let summary = store.devices.locationSummaries(ws.id)[0];
    assert.equal(summary.total, 1); assert.equal(summary.online, 0); assert.equal(summary.unknown, 1);
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'fault', firmware: '1', config: '1' });
    summary = store.devices.locationSummaries(ws.id)[0];
    assert.equal(summary.online, 1); assert.equal(summary.attention, 1);
    assert.equal(store.devices.locationSummaries(ws.id, Date.now() + 31000)[0].offline, 1);
    assert.equal(store.devices.locationSummaries('other').length, 0);
    assert.ok(store.audit(ws.id).some(entry => entry.action === 'location.updated'));
  } finally { store.close(); }
});

test('map endpoints and location edits enforce authentication, workspace, role and CSRF', async () => {
  const store = new PlatformStore(':memory:');
  const ws = store.createWorkspace('Maps');
  const admin = store.createUser({ email: 'admin@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
  const viewer = store.createUser({ email: 'viewer@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'viewer' });
  const other = store.createUser({ email: 'other@example.com', passwordHash: 'test', workspaceId: store.createWorkspace('Other').id, role: 'admin' });
  const site = store.devices.addLocation(admin, { name: 'Private venue' });
  const sessions = [admin, viewer, other].map(user => store.createSession(user.id));
  const server = createApp({ store }).listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  try {
    assert.equal((await fetch(base + '/locations/map', { redirect: 'manual' })).status, 303);
    for (const [index, status] of [[0,303],[1,403],[2,404]] as const) {
      const session = sessions[index];
      const response = await fetch(base + '/locations/' + site.id, { method: 'POST', redirect: 'manual', headers: { Cookie: `frame_session=${session.token}` }, body: new URLSearchParams({ _csrf: session.csrf, name: 'Updated', address: 'Main', latitude: '31.2', longitude: '121.5', operatingStatus: 'active' }) });
      assert.equal(response.status, status);
    }
    const headers = { Cookie: `frame_session=${sessions[0].token}` };
    for (const [index, csrf, status] of [[0,'',403], [1,sessions[1].csrf,403], [0,sessions[0].csrf,422]] as const) {
      const search = await fetch(base + '/locations/search', { method: 'POST', headers: { Cookie: `frame_session=${sessions[index].token}` }, body: new URLSearchParams({ _csrf: csrf, q: '' }) });
      assert.equal(search.status, status);
    }
    assert.equal((await fetch(base + '/locations/' + site.id, { method: 'POST', headers, body: new URLSearchParams({ name: 'Invalid' }) })).status, 403);
    const map = await fetch(base + '/locations/map', { headers });
    assert.equal(map.status, 200); assert.equal(map.headers.get('cache-control'), 'no-store');
    assert.equal((await map.json() as { locations: { latitude: number }[] }).locations[0].latitude, 31.2);
    const foreign = await fetch(base + '/locations/map', { headers: { Cookie: `frame_session=${sessions[2].token}` } });
    assert.deepEqual((await foreign.json() as { locations: unknown[] }).locations, []);
    for (const path of ['/', '/locations', '/locations/' + site.id]) {
      const response = await fetch(base + path, { headers }); assert.equal(response.status, 200);
      const html = await response.text(); assert.match(html, /data-location-map/); assert.match(html, /leaflet.js/);
    }
  } finally { await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});


test('address adapter validates Photon results, caches queries and limits all users together', async () => {
  const module = await import('../src/devices/geocoder.js').catch(() => null);
  assert.ok(module?.Geocoder, 'address search adapter must exist');
  let requests = 0;
  const upstream = createServer((req, res) => {
    requests++;
    assert.match(req.url!, /q=Main/);
    assert.match(req.headers['user-agent']!, /FrameAdmin/);
    res.setHeader('Content-Type', 'application/json');
    res.end(JSON.stringify({ features: [
      { geometry: { type: 'Point', coordinates: [121.5,31.2] }, properties: { name: 'Lobby', street: 'Main', city: 'Shanghai', country: 'China' } },
      { geometry: { type: 'Point', coordinates: [999,31] }, properties: { name: 'Invalid' } },
    ] }));
  }).listen(0, '127.0.0.1');
  await new Promise<void>(resolve => upstream.once('listening', resolve));
  const store = new PlatformStore(':memory:');
  try {
    const search = new module.Geocoder(store, `http://127.0.0.1:${(upstream.address() as AddressInfo).port}/api/`);
    const results = await search.search('Main');
    assert.equal(results.length, 1); assert.equal(results[0].latitude, 31.2); assert.match(results[0].label, /Shanghai/);
    assert.deepEqual(await search.search('Main'), results); assert.equal(requests, 1);
    await assert.rejects(search.search('Other'), /second/);
    await assert.rejects(search.search(''), /address/i);
  } finally { store.close(); await new Promise<void>(resolve => upstream.close(() => resolve())); }
});


test('map migration preserves existing locations, devices and credentials; audit failure rolls back edits', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'frame-map-migration-')); const file = join(dir, 'admin.sqlite');
  let store = new PlatformStore(file);
  try {
    const ws = store.createWorkspace('Existing');
    const actor = store.createUser({ email: 'existing@example.com', passwordHash: 'test', workspaceId: ws.id, role: 'admin' });
    const location = store.devices.addLocation(actor, { name: 'Existing venue', address: 'Main street' });
    const device = store.devices.register(actor, { name: 'Camera', serial: 'MIGRATE-MAP', model: 'Mini', locationId: location.id });
    const token = store.devices.issueCredential(actor, device.id);
    store.close();
    const old = new DatabaseSync(file);
    removeDealerMigrations(old); old.exec('ALTER TABLE locations DROP COLUMN deleted_at; ALTER TABLE devices DROP COLUMN deleted_at; ALTER TABLE locations DROP COLUMN longitude; ALTER TABLE locations DROP COLUMN latitude; ALTER TABLE locations DROP COLUMN operating_status; DELETE FROM schema_migrations WHERE version>=4;'); old.close();
    store = new PlatformStore(file);
    assert.equal(store.devices.locations(ws.id)[0].address, 'Main street');
    assert.equal(store.devices.locations(ws.id)[0].latitude, null);
    assert.equal(store.devices.locations(ws.id)[0].operatingStatus, 'active');
    assert.equal(store.devices.authenticate(device.id, token)?.locationId, location.id);
    store.devices.updateLocation(actor, location.id, { name: 'Existing venue', latitude: 90, longitude: -180, operatingStatus: 'inactive' });
    store.close(); store = new PlatformStore(file);
    assert.equal(store.devices.locations(ws.id)[0].latitude, 90);
    const inspector = new DatabaseSync(file);
    try {
      assert.throws(() => inspector.prepare('UPDATE locations SET longitude=NULL WHERE id=?').run(location.id), /CHECK/);
      inspector.exec("CREATE TRIGGER reject_location_audit BEFORE INSERT ON audit WHEN NEW.action='location.updated' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
      assert.throws(() => store.devices.updateLocation(actor, location.id, { name: 'Changed', latitude: 1, longitude: 1, operatingStatus: 'active' }), /audit failure/);
      assert.equal(store.devices.locations(ws.id)[0].operatingStatus, 'inactive');
      assert.equal(store.devices.locations(ws.id)[0].name, 'Existing venue');
    } finally { inspector.close(); }
  } finally { store.close(); await rm(dir, { recursive: true, force: true }); }
});
