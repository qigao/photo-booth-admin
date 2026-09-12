import test from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import type { AddressInfo } from 'node:net';
import { chromium } from 'playwright-core';
import { PlatformStore } from '../../src/store.js';
import { openDatabase } from '../../src/database.js';
import { createApp } from '../../src/app.js';

test('business analytics keeps two dealers, roles, sources, currencies and empty detail states separate', { timeout: 60000 }, async () => {
  const directory = await mkdtemp(join(tmpdir(), 'frame-business-matrix-'));
  const database = join(directory, 'database.sqlite');
  const store = new PlatformStore(database);
  const db = openDatabase(database);
  const now = Date.now() - 60_000;
  const day = new Date(now).toISOString().slice(0, 10);
  const at = Date.parse(`${day}T12:00:00.000Z`);
  const dealers = [
    store.createUser({ email: 'business-matrix-a@test.com', passwordHash: 'unused', workspaceId: store.createWorkspace('Business matrix A').id, role: 'admin' }),
    store.createUser({ email: 'business-matrix-b@test.com', passwordHash: 'unused', workspaceId: store.createWorkspace('Business matrix B').id, role: 'admin' }),
  ];
  const locations = dealers.map((owner, index) => store.devices.addLocation(owner, { name: `Dealer ${index ? 'B' : 'A'} shop` }));
  const finance = store.createUser({ email: 'business-matrix-finance@test.com', passwordHash: 'unused', workspaceId: dealers[0]!.workspaceId, role: 'viewer' });
  const operations = store.createUser({ email: 'business-matrix-operations@test.com', passwordHash: 'unused', workspaceId: dealers[0]!.workspaceId, role: 'viewer' });
  store.memberships.setMember(dealers[0]!, finance.id, 'finance', [locations[0]!.id]);
  store.memberships.setMember(dealers[0]!, operations.id, 'operations', [locations[0]!.id]);

  const insert = (dealer: number, key: string, amountMinor: number, currency: string, source: 'device' | 'simulation', paymentSource: 'channel' | 'simulation') => {
    const owner = dealers[dealer]!;
    const device = store.devices.register(owner, { name: `${key} booth`, serial: `BUSINESS-${dealer}-${key}`, model: 'Mini', locationId: locations[dealer]!.id });
    const orderId = `business-${dealer}-${key}`;
    store.orders.ingest(device, {
      orderId,
      transactionId: `transaction-${dealer}-${key}`,
      amountMinor,
      currency,
      paidAt: at,
      photoCount: 1,
      photos: [],
    }, source, at);
    db.prepare(`INSERT INTO channel_payments
      (id,workspace_id,order_id,request_key,amount_minor,currency,status,source,created_at,updated_at)
      VALUES (?,?,?,?,?,?,'confirmed',?,?,?)`)
      .run(`payment-${dealer}-${key}`, owner.workspaceId, orderId, `request-${dealer}-${key}`, amountMinor, currency, paymentSource, at, at);
    return orderId;
  };

  const aCny = insert(0, 'cny', 1200, 'CNY', 'device', 'channel');
  const aUsd = insert(0, 'usd', 777, 'USD', 'device', 'channel');
  const aSimulation = insert(0, 'simulation', 888, 'CNY', 'simulation', 'simulation');
  const bCny = insert(1, 'cny', 3300, 'CNY', 'device', 'channel');

  const server = createApp({ store }).listen(0, '127.0.0.1');
  await once(server, 'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const query = (extra: Record<string, string> = {}) => new URLSearchParams({ from: day, to: day, timezone: 'UTC', period: 'day', source: 'channel', currency: 'CNY', ...extra }).toString();
  let browser: Awaited<ReturnType<typeof chromium.launch>> | undefined;
  try {
    browser = await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE
      ? { executablePath: process.env.FRAME_BROWSER_EXECUTABLE, headless: true }
      : process.env.FRAME_BROWSER_CHANNEL === 'chrome'
        ? { channel: 'chrome', headless: true }
        : { headless: true });
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, reducedMotion: 'reduce' });
    try {
      const page = await context.newPage();
      page.setDefaultTimeout(6000);
      const session = store.createSession(dealers[0]!.id);
      await context.addCookies([{ name: 'frame_session', value: session.token, url: base, httpOnly: true, sameSite: 'Lax' }]);

      await page.goto(`${base}/analytics/business?${query()}`);
      const summary = page.getByRole('region', { name: 'Business financial summary' });
      assert.match(await summary.innerText(), /12\.00/);
      assert.doesNotMatch(await summary.innerText(), /33\.00/);
      await page.getByText('Location comparison data', { exact: true }).click();
      const comparison = page.getByRole('table', { name: 'Location business comparison' });
      assert.match(await comparison.innerText(), /Dealer A shop/);
      assert.doesNotMatch(await comparison.innerText(), /Dealer B shop/);
      await Promise.all([page.waitForNavigation(), comparison.getByRole('link', { name: 'Dealer A shop', exact: true }).click()]);
      assert.match(await page.getByRole('region', { name: 'Supporting records' }).innerText(), new RegExp(aCny));
      assert.doesNotMatch(await page.getByRole('region', { name: 'Supporting records' }).innerText(), new RegExp(bCny));

      await page.goto(`${base}/analytics/business?${query({ currency: 'USD' })}`);
      assert.match(await summary.innerText(), /7\.77/);
      assert.doesNotMatch(await summary.innerText(), /12\.00/);
      await page.goto(`${base}/analytics/business?${query({ source: 'simulation' })}`);
      assert.match(await summary.innerText(), /8\.88/);
      assert.doesNotMatch(await summary.innerText(), /12\.00/);

      await page.goto(`${base}/analytics/business?${query({ from: '2020-01-01', to: '2020-01-01' })}`);
      assert.match(await page.locator('main').innerText(), /No confirmed flows in this selection/);
      await page.getByText('Location comparison data', { exact: true }).click();
      assert.match(await page.locator('main').innerText(), /Dealer A shop[\s\S]*CN¥0\.00/);
      const emptyDetail = await page.getByRole('link', { name: /^Supporting records for/ }).first().getAttribute('href');
      assert.ok(emptyDetail);
      await page.goto(base + emptyDetail);
      assert.match(await page.getByRole('region', { name: 'Supporting records' }).innerText(), /No records in this permitted scope and time range/);

      const financeContext = await browser!.newContext({ viewport: { width: 1440, height: 900 } });
      try {
        const financePage = await financeContext.newPage();
        await financeContext.addCookies([{ name: 'frame_session', value: store.createSession(finance.id).token, url: base, httpOnly: true, sameSite: 'Lax' }]);
        assert.equal((await financePage.goto(`${base}/analytics/business?${query()}`))?.status(), 200);
        assert.match(await financePage.getByRole('region', { name: 'Business financial summary' }).innerText(), /12\.00/);
      } finally {
        await financeContext.close();
      }

      const operationsContext = await browser!.newContext({ viewport: { width: 1440, height: 900 } });
      try {
        const operationsPage = await operationsContext.newPage();
        await operationsContext.addCookies([{ name: 'frame_session', value: store.createSession(operations.id).token, url: base, httpOnly: true, sameSite: 'Lax' }]);
        assert.equal((await operationsPage.goto(`${base}/analytics/business?${query()}`))?.status(), 403);
      } finally {
        await operationsContext.close();
      }
    } finally {
      await context.close();
    }

    const dealerBContext = await browser.newContext({ viewport: { width: 1440, height: 900 } });
    try {
      const page = await dealerBContext.newPage();
      await dealerBContext.addCookies([{ name: 'frame_session', value: store.createSession(dealers[1]!.id).token, url: base, httpOnly: true, sameSite: 'Lax' }]);
      await page.goto(`${base}/analytics/business?${query()}`);
      const summary = page.getByRole('region', { name: 'Business financial summary' });
      assert.match(await summary.innerText(), /33\.00/);
      assert.doesNotMatch(await summary.innerText(), /12\.00/);
      assert.equal((await page.request.get(`${base}/analytics/business?${query({ locationId: locations[0]!.id })}`)).status(), 404);
    } finally {
      await dealerBContext.close();
    }
  } finally {
    await browser?.close();
    await new Promise<void>(resolve => server.close(() => resolve()));
    db.close();
    store.close();
    await rm(directory, { recursive: true, force: true });
  }
});
