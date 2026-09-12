import test from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import type { AddressInfo } from 'node:net';
import { chromium } from 'playwright-core';
import { PlatformStore } from '../../src/store.js';
import { createApp } from '../../src/app.js';

const roles = ['owner', 'manager', 'operations', 'finance', 'clerk', 'viewer', 'refund_approver'] as const;
type Role = typeof roles[number];

const access: Record<Role, readonly [number, number, number, number]> = {
  owner: [200, 200, 200, 200],
  manager: [200, 200, 200, 403],
  operations: [200, 403, 403, 403],
  finance: [403, 200, 200, 403],
  clerk: [403, 200, 403, 403],
  viewer: [200, 403, 403, 403],
  refund_approver: [403, 403, 403, 403],
};

test('Chrome role/resource matrix isolates two dealers and revokes an existing browser session', { timeout: 120000 }, async () => {
  const directory = await mkdtemp(join(tmpdir(), 'frame-role-browser-'));
  const store = new PlatformStore(join(directory, 'database.sqlite'));
  const workspaces = [store.createWorkspace('Browser dealer one'), store.createWorkspace('Browser dealer two')];
  const owners = workspaces.map((workspace, index) => store.createUser({
    email: `matrix-owner-${index}@example.test`, passwordHash: 'unused', workspaceId: workspace.id, role: 'admin',
  }));
  const locations = owners.map(owner => [
    store.devices.addLocation(owner, { name: `${owner.email} visible` }),
    store.devices.addLocation(owner, { name: `${owner.email} hidden` }),
  ]);
  const records = owners.map((owner, index) => {
    const visible = store.devices.register(owner, { name: `Matrix visible ${index}`, serial: `MATRIX-V-${index}`, model: 'Mini', locationId: locations[index]![0]!.id });
    const hidden = store.devices.register(owner, { name: `Matrix hidden ${index}`, serial: `MATRIX-H-${index}`, model: 'Mini', locationId: locations[index]![1]!.id });
    const now = Date.now();
    const ingest = (device: typeof visible, suffix: string) => store.orders.ingest(device, {
      orderId: `matrix-order-${index}-${suffix}`,
      transactionId: `matrix-transaction-${index}-${suffix}`,
      amountMinor: 2500,
      currency: 'CNY',
      paidAt: now,
      photoCount: 2,
      photos: [],
    }, 'simulation', now);
    ingest(visible, 'visible');
    ingest(hidden, 'hidden');
    return { visibleOrderId: `matrix-order-${index}-visible`, hiddenOrderId: `matrix-order-${index}-hidden` };
  });
  const members = owners.map((owner, dealer) => {
    const roster = {} as Record<Role, ReturnType<PlatformStore['user']>>;
    roster.owner = owners[dealer]!;
    for (const role of roles.slice(1)) {
      const user = store.createUser({
        email: `matrix-${role}-${dealer}@example.test`, passwordHash: 'unused', workspaceId: owner.workspaceId, role: 'viewer',
      });
      store.memberships.setMember(owner, user.id, role, [locations[dealer]![0]!.id]);
      roster[role] = user;
    }
    return roster;
  });

  const server = createApp({ store }).listen(0, '127.0.0.1');
  await once(server, 'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  let browser: Awaited<ReturnType<typeof chromium.launch>> | undefined;
  try {
    browser = await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE
      ? { executablePath: process.env.FRAME_BROWSER_EXECUTABLE, headless: true }
      : process.env.FRAME_BROWSER_CHANNEL === 'chrome'
        ? { channel: 'chrome', headless: true }
        : { headless: true });

    const paths = ['/devices', '/orders/operations', '/settlements', '/members'] as const;
    for (let dealer = 0; dealer < owners.length; dealer++) {
      for (const role of roles) {
        const actor = members[dealer]![role]!;
        const session = store.createSession(actor.id);
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        try {
          await context.addCookies([{ name: 'frame_session', value: session.token, url: base, httpOnly: true, sameSite: 'Lax' }]);
          const page = await context.newPage();
          page.setDefaultTimeout(6000);
          for (const [index, path] of paths.entries()) {
            const response = await page.goto(base + path, { waitUntil: 'domcontentloaded' });
            assert.equal(response?.status(), access[role]![index], `${dealer}/${role} ${path}`);
          }
          const foreign = await page.goto(base + `/orders/operations/${records[1 - dealer]!.visibleOrderId}`, { waitUntil: 'domcontentloaded' });
          assert.equal(foreign?.status(), access[role]![1] === 200 ? 404 : 403, `${dealer}/${role} foreign dealer order`);
          const hidden = await page.goto(base + `/orders/operations/${records[dealer]!.hiddenOrderId}`, { waitUntil: 'domcontentloaded' });
          assert.equal(hidden?.status(), role === 'owner' ? 200 : access[role]![1] === 200 ? 404 : 403, `${dealer}/${role} hidden location order`);
        } finally {
          await context.close();
        }
      }
    }

    const revoked = members[0]!.manager!;
    const revokedSession = store.createSession(revoked.id);
    const revokedContext = await browser.newContext({ viewport: { width: 1440, height: 900 } });
    try {
      await revokedContext.addCookies([{ name: 'frame_session', value: revokedSession.token, url: base, httpOnly: true, sameSite: 'Lax' }]);
      const page = await revokedContext.newPage();
      assert.equal((await page.goto(base + '/devices', { waitUntil: 'domcontentloaded' }))?.status(), 200);
      store.memberships.disable(owners[0]!, revoked.id);
      const response = await page.goto(base + '/devices', { waitUntil: 'domcontentloaded' });
      assert.ok(response?.status() === 403 || new URL(page.url()).pathname === '/login', 'disabled browser session must lose access');
    } finally {
      await revokedContext.close();
    }
  } finally {
    await browser?.close();
    await new Promise<void>(resolve => server.close(() => resolve()));
    store.close();
    await rm(directory, { recursive: true, force: true });
  }
});
