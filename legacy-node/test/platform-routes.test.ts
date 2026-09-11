import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { AddressInfo } from 'node:net';
import { createApp } from '../src/app.js';
import { PlatformStore } from '../src/store.js';
import { verifyPassword } from '../src/auth.js';

test('platform dealer creation requires CSRF, fresh platform role, confirmed password and a new owner identity', async () => {
  const store = new PlatformStore(':memory:');
  const home = store.createWorkspace('Platform');
  const actor = store.createUser({ email: 'platform@example.com', passwordHash: 'hash', workspaceId: home.id, role: 'admin' });
  store.platform.provision(actor.id, 'platform_admin');
  const session = store.createSession(actor.id);
  const server = createApp({ store }).listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const password = 'Initial-owner-password-123';
  const form = { _csrf: session.csrf, name: 'New Dealer', ownerEmail: 'OWNER@example.com', password, confirmation: password };
  const post = (body: Record<string, string>) => fetch(base + '/platform/workspaces', {
    method: 'POST', redirect: 'manual', headers: { Cookie: `frame_session=${session.token}`, 'Content-Type': 'application/x-www-form-urlencoded' }, body: new URLSearchParams(body),
  });
  try {
    assert.equal((await post({ ...form, _csrf: '' })).status, 403);
    const mismatch = await post({ ...form, confirmation: 'different' });
    assert.equal(mismatch.status, 422);
    assert.doesNotMatch(await mismatch.text(), new RegExp(password));
    assert.equal(store.credential('owner@example.com'), null);
    assert.equal((await post({ ...form, password: 'short', confirmation: 'short' })).status, 422);
    assert.equal((await post(form)).status, 303);
    const owner = store.credential('owner@example.com')!;
    assert.ok(owner);
    assert.equal(await verifyPassword(password, owner.passwordHash), true);
    assert.notEqual(owner.workspaceId, actor.workspaceId);
    assert.equal(owner.mustChangePassword, 1);
    assert.deepEqual(store.memberships.grants(actor.id, owner.workspaceId), []);
    assert.equal((await post({ ...form, name: 'Duplicate Dealer' })).status, 422);
    assert.equal(store.platform.workspaces(actor).some(row => row.name === 'Duplicate Dealer'), false);
    for (let i = 0; i < 6; i++) await post({ ...form, confirmation: 'different' });
    assert.equal((await post(form)).status, 429);
    const viewer = store.createUser({ email: 'viewer@example.com', passwordHash: 'hash', workspaceId: home.id, role: 'viewer' });
    store.platform.setRole(actor, viewer.id, true);
    store.platform.setRole(viewer, actor.id, false);
    assert.equal((await post(form)).status, 403);
  } finally {
    await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()));
    store.close();
  }
});
