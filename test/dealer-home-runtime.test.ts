import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { randomUUID } from 'node:crypto';
import { setTimeout as delay } from 'node:timers/promises';
import { connectAsync } from 'mqtt';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';

test('runtime startup starts a new readiness epoch even when the previous process remained healthy', async () => {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Crash recovery');
  const actor = store.createUser({ email: 'crash@example.test', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Shop' });
  const device = store.devices.register(actor, { name: 'Disabled booth', serial: 'CRASH-BOOTH', model: 'Mini', locationId: location.id });
  store.lifecycle.disable(actor, device.id, 'Disabled for test');
  const before = Date.now();
  store.operations.observeRuntime(true, before);
  store.dealerHome.observe(before);
  await delay(20);
  const server = createServer(createApp({ store }));
  const runtime = await attachRuntime(server, store, { tickMs: 20 });
  try {
    store.dealerHome.observe();
    await delay(5);
    const rows = store.dealerHome.details(actor, { source: 'channel', timezone: 'UTC' }, 'readiness').rows;
    assert.equal(rows.length, 2, 'startup must not extend the previous process interval across a quick crash');
    assert.equal(rows[0].durationMs, 0);
    assert.ok(Number(rows[1].at) > before);
  } finally {
    await runtime.close();
    store.close();
  }
});

test('dealer home records actual MQTT readiness transitions, retries observation failure, and leaves shutdown time unknown', { timeout: 15000 }, async () => {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Dealer runtime test');
  const actor = store.createUser({ email: 'dealer-runtime@example.test', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Test location' });
  const device = store.devices.register(actor, { name: 'Test booth', serial: 'DEALER-RUNTIME', model: 'Mini', locationId: location.id });
  const password = store.devices.issueCredential(actor, device.id);
  const server = createServer(createApp({ store }));
  const runtime = await attachRuntime(server, store, { tickMs: 20 });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  const client = await connectAsync(`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`, { username: device.id, clientId: device.id, password, protocolVersion: 4, clean: true, keepalive: 10, connectTimeout: 3000, reconnectPeriod: 0 });
  let closed = false;
  const filters = { source: 'channel', timezone: 'UTC' };
  const publish = (availability: 'available' | 'busy', printer: 'healthy' | 'fault' = 'healthy') => client.publishAsync(`v1/${workspace.id}/devices/${device.id}/events`, JSON.stringify({ v: 1, id: randomUUID(), type: 'heartbeat', availability, health: 'healthy', firmware: '1', config: '1', components: { printer, camera: 'healthy', paper: 'ready', upload: 'healthy' } }), { qos: 1 });
  const until = async (predicate: () => boolean) => {
    for (let attempt = 0; attempt < 150; attempt++) {
      if (predicate()) return;
      await delay(10);
    }
    assert.fail('Timed out waiting for recorded readiness evidence');
  };
  try {
    const observe = store.dealerHome.observe.bind(store.dealerHome);
    let failures = 0;
    store.dealerHome.observe = now => { if (failures++ < 2) throw new Error('Injected observation failure'); observe(now); };
    await publish('available');
    store.lifecycle.activate(actor, device.id, 'Test heartbeat accepted');
    await until(() => (store.dealerHome.report(actor, filters).devices?.availableMs ?? 0) > 0);
    assert.ok(failures > 2, 'runtime retries readiness persistence after a failure');
    assert.equal(store.dealerHome.report(actor, filters).devices?.serviceable, 1);
    await publish('busy');
    await until(() => (store.dealerHome.report(actor, filters).devices?.busyMs ?? 0) > 0);
    assert.equal(store.dealerHome.report(actor, filters).devices?.serviceable, 1, 'busy devices remain serviceable');
    await publish('available', 'fault');
    await until(() => (store.dealerHome.report(actor, filters).devices?.blockedMs ?? 0) > 0);
    assert.equal(store.dealerHome.report(actor, filters).devices?.serviceable, 0);
    await client.endAsync(true);
    await runtime.close();
    closed = true;
    const at = Date.now();
    const stopped = store.dealerHome.report(actor, filters, at).devices!;
    const later = store.dealerHome.report(actor, filters, at + 1000).devices!;
    assert.equal(later.unknown, 1);
    assert.equal(later.availableMs + later.busyMs + later.blockedMs, stopped.availableMs + stopped.busyMs + stopped.blockedMs);
    assert.equal(later.unknownMs - stopped.unknownMs, 1000);
    const detail = store.dealerHome.details(actor, filters, 'readiness', 1, at);
    assert.equal(detail.rows.filter(row => row.status !== 'unknown').reduce((n, row) => n + Number(row.durationMs), 0), stopped.availableMs + stopped.busyMs + stopped.blockedMs);
  } finally {
    await client.endAsync(true);
    if (!closed) await runtime.close();
    await new Promise<void>(resolve => server.close(() => resolve()));
    store.close();
  }
});
