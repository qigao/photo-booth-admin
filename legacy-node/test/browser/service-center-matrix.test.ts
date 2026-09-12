import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { chromium } from 'playwright-core';
import { createApp } from '../../src/app.js';
import { PlatformStore } from '../../src/store.js';
import type { AddressInfo } from 'node:net';

const roles = ['owner', 'manager', 'operations', 'finance', 'clerk', 'viewer', 'refund_approver'] as const;
type Role = typeof roles[number];

test('service center isolates two dealers and its role-specific browser resources', { timeout: 60000 }, async () => {
  const store = new PlatformStore(':memory:');
  const owners = [
    store.createUser({ email: 'service-matrix-a@test.com', passwordHash: 'unused', workspaceId: store.createWorkspace('Service matrix A').id, role: 'admin' }),
    store.createUser({ email: 'service-matrix-b@test.com', passwordHash: 'unused', workspaceId: store.createWorkspace('Service matrix B').id, role: 'admin' }),
  ];
  const locations = owners.map((owner, index) => store.devices.addLocation(owner, { name: `Service dealer ${index ? 'B' : 'A'}` }));
  const devices = owners.map((owner, index) => store.devices.register(owner, { name: `Service booth ${index ? 'B' : 'A'}`, serial: `SERVICE-MATRIX-${index}`, model: 'Mini', locationId: locations[index]!.id }));
  for (const [index, device] of devices.entries()) {
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: 'service-test', config: '1' }, Date.now(), 'device');
  }
  const tickets = owners.map((owner, index) => store.operations.createTicket(owner, {
    deviceId: devices[index]!.id,
    source: 'device',
    title: `Repair ticket ${index ? 'B' : 'A'}`,
    description: 'Service matrix repair',
  }));
  for (const [index, owner] of owners.entries()) {
    const snapshot = store.serviceCenter.device(owner, devices[index]!.id, { source: 'device', page: 1 }).device;
    store.serviceCenter.saveWarranty(owner, {
      deviceId: devices[index]!.id,
      expectedCustodyId: snapshot.custodyId,
      source: 'device',
      startDate: '2026-01-01',
      endDate: '2027-01-01',
      contactName: `Repair desk ${index ? 'B' : 'A'}`,
      contactEmail: `repair-${index}@example.test`,
      contactPhone: '',
      notes: 'Matrix warranty',
      reason: 'Matrix fixture',
      expectedRevision: 0,
      requestKey: `warranty-${index}`,
    });
    store.serviceCenter.createRequest(owner, {
      locationId: locations[index]!.id,
      source: 'device',
      model: 'Mini',
      paper: 100,
      ribbon: 30,
      reason: 'Matrix stock request',
      deviceId: devices[index]!.id,
      expectedCustodyId: snapshot.custodyId,
      requestKey: `request-${index}`,
    });
  }
  const members = owners.map((owner, dealer) => {
    const roster = {} as Record<Role, ReturnType<PlatformStore['user']>>;
    roster.owner = owner;
    for (const role of roles.slice(1)) {
      const member = store.createUser({ email: `service-${role}-${dealer}@test.com`, passwordHash: 'unused', workspaceId: owner.workspaceId, role: 'viewer' });
      store.memberships.setMember(owner, member.id, role, [locations[dealer]!.id]);
      roster[role] = member;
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
    const readPaths = ['/service?source=device', '/service/help?source=device'];
    const ticketPaths = (dealer: number) => [`/devices/${devices[dealer]!.id}/service?source=device`, `/operations/tickets/${tickets[dealer]!.id}`];
    for (let dealer = 0; dealer < owners.length; dealer++) {
      for (const role of roles) {
        const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
        try {
          await context.addCookies([{ name: 'frame_session', value: store.createSession(members[dealer]![role]!.id).token, url: base, httpOnly: true, sameSite: 'Lax' }]);
          const page = await context.newPage();
          page.setDefaultTimeout(6000);
          const canRead = ['owner', 'manager', 'operations'].includes(role);
          for (const path of readPaths) {
            const response = await page.goto(base + path, { waitUntil: 'domcontentloaded' });
            assert.equal(response?.status(), canRead ? 200 : 403, `${dealer}/${role} ${path}`);
          }
          for (const path of ticketPaths(dealer)) {
            const response = await page.goto(base + path, { waitUntil: 'domcontentloaded' });
            assert.equal(response?.status(), canRead ? 200 : 403, `${dealer}/${role} ${path}`);
          }
          if (canRead) {
            assert.match(await page.locator('main').innerText(), new RegExp(`Service dealer ${dealer ? 'B' : 'A'}`));
            assert.match(await page.locator('main').innerText(), new RegExp(`Repair ticket ${dealer ? 'B' : 'A'}`));
            assert.doesNotMatch(await page.locator('main').innerText(), new RegExp(`Service dealer ${dealer ? 'A' : 'B'}`));
          }
        } finally {
          await context.close();
        }
      }
    }

    const foreignContext = await browser.newContext({ viewport: { width: 1440, height: 900 } });
    try {
      await foreignContext.addCookies([{ name: 'frame_session', value: store.createSession(owners[1]!.id).token, url: base, httpOnly: true, sameSite: 'Lax' }]);
      const page = await foreignContext.newPage();
      assert.equal((await page.goto(base + `/devices/${devices[0]!.id}/service?source=device`, { waitUntil: 'domcontentloaded' }))?.status(), 404);
      assert.equal((await page.goto(base + `/operations/tickets/${tickets[0]!.id}`, { waitUntil: 'domcontentloaded' }))?.status(), 404);
      assert.equal((await page.goto(base + `/service?source=device&locationId=${locations[0]!.id}`, { waitUntil: 'domcontentloaded' }))?.status(), 404);
    } finally {
      await foreignContext.close();
    }
  } finally {
    await browser?.close();
    await new Promise<void>(resolve => server.close(() => resolve()));
    store.close();
  }
});
