import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';
import { SimulationService } from '../src/devices/simulation.js';

async function until(check: () => boolean) {
  const deadline = Date.now() + 4000;
  while (!check()) { if (Date.now() > deadline) throw new Error('Telemetry did not converge'); await new Promise(r => setTimeout(r, 15)); }
}

test('backend simulation reaches device and map through MQTT without exposing or replacing credentials', { timeout: 15000 }, async () => {
  const store = new PlatformStore(':memory:');
  const ws = store.createWorkspace('Simulation');
  const actor = store.createUser({ email: 'a@example.com', passwordHash: 'test', role: 'admin', workspaceId: ws.id });
  const viewer = store.createUser({ email: 'v@example.com', passwordHash: 'test', role: 'viewer', workspaceId: ws.id });
  const other = store.createUser({ email: 'o@example.com', passwordHash: 'test', role: 'admin', workspaceId: store.createWorkspace('Other').id });
  const site = store.devices.addLocation(actor, { name: 'Map site', latitude: '40', longitude: '116' });
  const device = store.devices.register(actor, { name: 'Test device', serial: 'SIM-UI', model: 'Mini', locationId: site.id });
  const simulation: SimulationService = new SimulationService(store, (): string => `ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`);
  const server = createServer(createApp({ store, simulation }));
  const runtime = await attachRuntime(server, store, { simulation, tickMs: 20 });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const session = store.createSession(actor.id), v = store.createSession(viewer.id), o = store.createSession(other.id);
  const post = (path: string, data: Record<string, string>, s = session) => fetch(base + path, { method: 'POST', headers: { Cookie: `frame_session=${s.token}`, Accept: 'application/json' }, body: new URLSearchParams({ _csrf: s.csrf, ...data }) });
  const get = (path: string) => fetch(base + path, { headers: { Cookie: `frame_session=${session.token}` } });
  const url = `/devices/${device.id}`;
  try {
    assert.equal((await post(url + '/simulation', { operation: 'start', mode: 'success' }, v)).status, 403);
    assert.equal((await post(url + '/simulation', { operation: 'start', mode: 'success' }, o)).status, 404);
    assert.equal((await post(url + '/simulation', { operation: 'start', mode: 'success', _csrf: '' })).status, 403);
    assert.equal((await post(url + '/simulation', { operation: 'start', mode: 'invalid' })).status, 422);
    const start = await post(url + '/simulation', { operation: 'start', mode: 'success' });
    assert.equal(start.status, 200);
    assert.doesNotMatch(await start.text(), /[a-f0-9]{64}|password|secret/);
    await until(() => store.devices.get(ws.id, device.id)?.connectionState === 'online');
    assert.equal(store.devices.get(ws.id, device.id)?.credentialStatus, 'not-issued');
    assert.equal(simulation.authenticate(device.id, '0'.repeat(64)), null);
    assert.equal((await post(url + '/simulation', { operation: 'start', mode: 'success' })).status, 409);
    const map = await (await get('/locations/map')).json() as { locations: { online: number; attention: number }[]; devices: { connectionState: string }[] };
    assert.equal(map.locations[0].online, 1); assert.equal(map.devices[0].connectionState, 'online');
    assert.match(await (await get('/devices?fragment=1')).text(), /Device telemetry/);
    assert.match(await (await get(url + '/status')).text(), /This device is reporting normally/);
    assert.equal((await post(url + '/commands', { requestKey: randomUUID() })).status, 200);
    await until(() => store.telemetry.commands(ws.id, device.id)[0]?.status === 'succeeded');
    const activity = await (await get('/mqtt/activity')).json() as { entries: { direction: string; type: string; workspaceId: string }[] };
    assert.ok(activity.entries.some(entry => entry.direction === 'TX' && entry.type === 'diagnostic'));
    assert.ok(activity.entries.some(entry => entry.direction === 'RX' && entry.type === 'heartbeat'));
    assert.ok(activity.entries.some(entry => entry.direction === 'RX' && entry.type === 'result'));
    assert.ok(activity.entries.every(entry => entry.workspaceId === ws.id));
    const foreignActivity = await (await fetch(base + '/mqtt/activity?workspaceId=' + ws.id, { headers: { Cookie: `frame_session=${o.token}` } })).json();
    assert.deepEqual(foreignActivity, { entries: [] });
    const viewerActivity = await fetch(base + '/mqtt/activity', { headers: { Cookie: `frame_session=${v.token}` } });
    assert.equal(viewerActivity.status, 200);
    assert.equal(viewerActivity.headers.get('cache-control'), 'no-store');
    assert.equal((await fetch(base + '/mqtt/activity', { redirect: 'manual' })).status, 303);

    assert.equal((await post(url + '/simulation', { operation: 'stop' })).status, 200);
    await until(() => store.devices.get(ws.id, device.id)?.connectionState === 'offline');
    assert.equal(simulation.status(device.id).running, false);
    assert.equal((await post(url + '/simulation', { operation: 'start', mode: 'failure' })).status, 200);
    await until(() => store.devices.get(ws.id, device.id)?.health === 'fault');
    const fault = await (await get('/locations/map')).json() as { locations: { attention: number }[] };
    assert.equal(fault.locations[0].attention, 1);
    // Provisioning a real credential immediately invalidates the temporary lease.
    const physical = store.devices.issueCredential(actor, device.id);
    await until(() => !simulation.status(device.id).running);
    assert.ok(store.devices.authenticate(device.id, physical));
    assert.equal((await post(url + '/simulation', { operation: 'start', mode: 'success' })).status, 409);
    for (const path of [url, url + '/status', '/locations/map', '/devices?fragment=1', '/mqtt/activity']) {
      const response = await get(path); assert.equal(response.headers.get('cache-control'), 'no-store');
      assert.doesNotMatch(await response.text(), new RegExp(physical));
    }
    assert.ok(store.audit(ws.id).some(e => e.action === 'device.simulation.start'));
  } finally { await runtime.close(); await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});

test('simulation leases expire and disconnect without leaving an active device credential', { timeout: 8000 }, async () => {
  const store = new PlatformStore(':memory:');
  const ws = store.createWorkspace('Expiry');
  const actor = store.createUser({ email: 'a@example.com', passwordHash: 'test', role: 'admin', workspaceId: ws.id });
  const site = store.devices.addLocation(actor, { name: 'Site' });
  const device = store.devices.register(actor, { name: 'Test', serial: 'EXPIRY', model: 'Mini', locationId: site.id });
  const simulation: SimulationService = new SimulationService(store, (): string => `ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`, 500);
  const server = createServer(createApp({ store, simulation }));
  const runtime = await attachRuntime(server, store, { simulation, tickMs: 20 });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    await simulation.start(actor, device.id, 'success');
    await until(() => store.devices.get(ws.id, device.id)?.connectionState === 'online');
    await until(() => !simulation.status(device.id).running && store.devices.get(ws.id, device.id)?.connectionState === 'offline');
    assert.equal(store.devices.get(ws.id, device.id)?.credentialStatus, 'not-issued');
    // A credential change before MQTT CONNECT completes cancels its pending lease too.
    const pending = assert.rejects(simulation.start(actor, device.id, 'success'), /could not connect/);
    store.devices.issueCredential(actor, device.id);
    await pending;
    assert.equal(simulation.status(device.id).running, false);
  } finally { await runtime.close(); await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});
