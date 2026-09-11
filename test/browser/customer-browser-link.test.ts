import test from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import type { AddressInfo } from 'node:net';
import { chromium } from 'playwright-core';
import { PlatformStore } from '../../src/store.js';
import { createApp } from '../../src/app.js';

test('browser account connection dialogs support keyboard cancellation and explicit confirmation', { timeout: 30000 }, async () => {
  const store = new PlatformStore(':memory:'), owner = store.customerPrint.createCustomer();
  const server = createApp({ store }).listen(0, '127.0.0.1'); await once(server, 'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  let browser: Awaited<ReturnType<typeof chromium.launch>> | undefined;
  try {
    browser = await chromium.launch(process.env.FRAME_BROWSER_EXECUTABLE ? { executablePath: process.env.FRAME_BROWSER_EXECUTABLE, headless: true } : process.env.FRAME_BROWSER_CHANNEL === 'chrome' ? { channel: 'chrome', headless: true } : { headless: true });
    const context = await browser.newContext({ viewport: { width: 320, height: 740 } });
    await context.addCookies([{ name: 'customer_session', value: owner.token, url: base, httpOnly: true, sameSite: 'Lax' }]);
    const page = await context.newPage(); page.setDefaultTimeout(5000);
    const errors: string[] = []; page.on('pageerror', error => errors.push(error.message));
    await page.goto(base + '/customer/albums');
    await page.getByRole('link', { name: 'Connect a WeChat or Alipay account to keep access to your albums' }).click();
    const trigger = page.getByRole('button', { name: 'Create connection code', exact: true });
    await trigger.focus(); await page.keyboard.press('Enter');
    const create = page.getByRole('dialog', { name: 'Create an account connection?' }); await create.waitFor({ state: 'visible' });
    await page.keyboard.press('Escape'); await create.waitFor({ state: 'hidden' });
    await trigger.locator(':scope:focus').waitFor({ state: 'visible' });
    await page.keyboard.press('Enter'); await create.getByRole('button', { name: 'Create code', exact: true }).click();
    const token = await page.getByLabel('Connection token', { exact: true }).inputValue();
    assert.ok(/^[A-Za-z0-9_-]{43}$/.test(token));
    assert.equal(await page.getByRole('img', { name: 'Scan this connection code using the Frame mini-program' }).count(), 1);
    const joining = store.customerIdentity.login({ provider: 'alipay', appId: 'app', subject: 'person' });
    store.customerIdentity.joinLink(joining.id, token);
    await page.getByRole('link', { name: 'Refresh connection status' }).click();
    assert.equal(await page.getByLabel('Connection token', { exact: true }).count(), 0);
    await page.getByRole('button', { name: 'Review and connect' }).click();
    const confirm = page.getByRole('dialog', { name: 'Connect these accounts permanently?' }); await confirm.waitFor({ state: 'visible' });
    await page.keyboard.press('Escape'); await confirm.waitFor({ state: 'hidden' });
    assert.notEqual(store.customerIdentity.session(joining.token), null);
    await page.getByRole('button', { name: 'Review and connect' }).click();
    await confirm.getByRole('button', { name: 'Confirm account connection' }).click();
    await page.getByRole('heading', { name: 'Account connected', exact: true }).waitFor();
    assert.equal(store.customerIdentity.session(joining.token), null);
    assert.ok(await page.evaluate<boolean>('document.documentElement.scrollWidth <= innerWidth'));
    assert.deepEqual(errors, []);
  } finally { await browser?.close(); await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});
