import { test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

test('authenticated operators cannot start simulators and physical device actions remain available', async () => {
  const store = new PlatformStore(':memory:');
  const actor = store.createUser({ email: 'removed-simulator@test.com', passwordHash: 'unused',
    workspaceId: store.createWorkspace('Physical devices').id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Shop' });
  const device = store.devices.register(actor, { name: 'Booth', serial: 'PHYSICAL-ONLY', model: 'Mini', locationId: location.id });
  const before = store.devices.get(actor.workspaceId, device.id);
  const session = store.createSession(actor.id);
  const server = createApp({ store }).listen(0, '127.0.0.1');
  await once(server, 'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const headers = { Cookie: `frame_session=${session.token}` };
  try {
    assert.equal((await fetch(`${base}/devices/${device.id}/actions/simulation`, { headers })).status, 404);
    for (const operation of ['start', 'stop']) {
      const response = await fetch(`${base}/devices/${device.id}/simulation`, {
        method: 'POST', headers, redirect: 'manual',
        body: new URLSearchParams({ _csrf: session.csrf, operation, mode: 'success' }),
      });
      assert.equal(response.status, 404);
    }
    assert.deepEqual(store.devices.get(actor.workspaceId, device.id), before);
    for (const action of ['connection', 'diagnostic']) {
      const response = await fetch(`${base}/devices/${device.id}/actions/${action}`, { headers });
      assert.equal(response.status, 200);
      assert.doesNotMatch(await response.text(), /Start simulation|Test with simulator/);
    }
  } finally {
    await new Promise<void>(resolve => server.close(() => resolve()));
    store.close();
  }
});
