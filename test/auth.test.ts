import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { AddressInfo } from 'node:net';
import { createApp } from '../src/app.js';
import { PlatformStore } from '../src/store.js';

test('HTTP authentication enforces sessions, CSRF, roles and workspace isolation', async () => {
  const store = new PlatformStore(':memory:');
  const app = createApp({ store });
  const server = app.listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const request = (path: string, cookie = '', body?: Record<string, string>, headers: Record<string, string> = {}) => fetch(base + path, {
    redirect: 'manual', method: body ? 'POST' : 'GET',
    headers: { Cookie: cookie, ...(body ? { 'Content-Type': 'application/x-www-form-urlencoded' } : {}), ...headers },
    body: body ? new URLSearchParams(body) : undefined,
  });
  const csrfFrom = (html: string) => { const match = html.match(/name="_csrf" value="([a-f0-9]+)"/); assert.ok(match, 'form includes CSRF token'); return match[1]; };
  const cookieFrom = (response: Response) => response.headers.get('set-cookie')!.split(';')[0];
  try {
    assert.equal((await request('/')).status, 303);
    assert.equal((await request('/export.csv')).status, 303);
    const expiredFragment = await request('/bookings?fragment=1', '', undefined, { 'HX-Request': 'true' });
    assert.equal(expiredFragment.headers.get('hx-redirect'), '/login');

    const { hashPassword } = await import('../src/auth.js');
    const passwordHash = await hashPassword('Testing-only-password-123');
    const workspace = store.createWorkspace('One');
    const other = store.createWorkspace('Two');
    const admin = store.createUser({ email: 'admin@example.com', passwordHash, workspaceId: workspace.id, role: 'admin' });
    const viewer = store.createUser({ email: 'viewer@example.com', passwordHash, workspaceId: workspace.id, role: 'viewer' });
    const otherAdmin = store.createUser({ email: 'other@example.com', passwordHash, workspaceId: other.id, role: 'admin' });
    store.addBooking(otherAdmin, { name: 'Other workspace secret', email: 'secret@example.com', date: '2026-10-12', booth: 'Mini', amount: 120 });
    const loginPage = await request('/login');
    const guest = cookieFrom(loginPage);
    const guestCsrf = csrfFrom(await loginPage.text());
    assert.match(loginPage.headers.get('set-cookie')!, /HttpOnly/);
    assert.match(loginPage.headers.get('set-cookie')!, /SameSite=Strict/);
    assert.equal((await request('/login', guest, { email: admin.email, password: 'Testing-only-password-123' })).status, 403);
    assert.equal((await request('/login', guest, { _csrf: guestCsrf, email: admin.email, password: 'wrong' })).status, 401);
    const login = await request('/login', guest, { _csrf: guestCsrf, email: admin.email, password: 'Testing-only-password-123' });
    assert.equal(login.status, 303);
    const cookie = cookieFrom(login);
    assert.notEqual(cookie, guest, 'successful login rotates session');
    assert.equal(store.session(guest.split('=')[1]), null);
    const page = await request('/', cookie);
    assert.equal(page.headers.get('cache-control'), 'no-store');
    const html = await page.text();
    const csrf = csrfFrom(html);
    assert.doesNotMatch(html, /Other workspace secret/);
    const booking = { name: '=Olivia <script>alert(1)</script>', email: 'client@example.com', date: '2026-10-12', booth: 'Classic', amount: '250.50', workspaceId: other.id };
    assert.equal((await request('/bookings', cookie, booking)).status, 403);
    assert.equal((await request('/bookings', cookie, { ...booking, _csrf: guestCsrf })).status, 403);
    assert.equal((await request('/bookings', cookie, { ...booking, _csrf: 'é'.repeat(64) })).status, 403);
    assert.equal((await request('/bookings', cookie, { ...booking, _csrf: csrf }, { Origin: 'https://evil.example' })).status, 403);
    assert.equal((await request('/bookings', cookie, { ...booking, _csrf: csrf, date: '2026-02-31' })).status, 422);
    assert.equal((await request('/bookings', cookie, { ...booking, _csrf: csrf, amount: '-1' })).status, 422);
    assert.equal((await request('/bookings', cookie, { ...booking, _csrf: csrf, name: '' })).status, 422);
    assert.equal((await request('/bookings', cookie, { ...booking, _csrf: csrf }, { 'HX-Request': 'true' })).headers.get('hx-redirect'), '/bookings');
    assert.equal(store.bookings(workspace.id).length, 1);
    assert.equal(store.bookings(other.id).length, 1);
    assert.equal(store.bookings(workspace.id)[0].amount, 250.5);
    const filtered = await (await request('/bookings?fragment=1&q=Olivia', cookie)).text();
    assert.match(filtered, /&lt;script&gt;/);
    assert.doesNotMatch(filtered, /DOCTYPE|Other workspace/);
    assert.match(await (await request('/bookings?fragment=1&status=Completed', cookie)).text(), /No bookings found/);
    const csv = await (await request('/export.csv?workspaceId=' + other.id, cookie)).text();
    assert.match(csv, /"'=Olivia/);
    assert.doesNotMatch(csv, /secret@example/);
    const audit = await (await request('/audit', cookie)).text();
    assert.match(audit, /booking.created/);
    assert.doesNotMatch(audit, new RegExp(otherAdmin.id));

    const readSession = store.createSession(viewer.id);
    const readCookie = `frame_session=${readSession.token}`;
    assert.equal((await request('/bookings', readCookie)).status, 200);
    assert.equal((await request('/audit', readCookie)).status, 403);
    assert.equal((await request('/bookings', readCookie, { ...booking, _csrf: readSession.csrf })).status, 403);
    assert.doesNotMatch(await (await request('/', readCookie)).text(), /New booking|Create a booking/);
    const expired = store.createSession(admin.id, Date.now() - 9 * 60 * 60 * 1000);
    assert.equal((await request('/', `frame_session=${expired.token}`)).status, 303);
    const expiredGuest = store.createSession(null, Date.now() - 21 * 60 * 1000);
    assert.equal((await request('/login', `frame_session=${expiredGuest.token}`, { _csrf: expiredGuest.csrf, email: admin.email, password: 'Testing-only-password-123' })).status, 403);
    assert.equal((await request('/logout', cookie, { _csrf: csrf })).status, 303);
    assert.equal((await request('/', cookie)).status, 303);
    assert.equal(store.audit(workspace.id).some(row => row.action === 'auth.logout' && row.actorId === admin.id), true);
    assert.equal((await request('/missing', readCookie)).status, 404);
    const retryPage = await request('/login');
    const retryCookie = cookieFrom(retryPage);
    const retryCsrf = csrfFrom(await retryPage.text());
    let response: Response = retryPage;
    for (let i = 0; i < 11; i++) response = await request('/login', retryCookie, { _csrf: retryCsrf, email: 'missing@example.com', password: 'wrong' });
    assert.equal(response.status, 429);
    assert.equal(response.headers.get('retry-after'), '900');
  } finally { await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});

test('HTTPS deployment issues Secure cookies and accepts the configured origin behind a proxy', async () => {
  const store = new PlatformStore(':memory:');
  const server = createApp({ store, secureCookies: true, publicOrigin: 'https://admin.example.com' }).listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  try {
    const response = await fetch(`http://127.0.0.1:${(server.address() as AddressInfo).port}/login`);
    assert.match(response.headers.get('set-cookie')!, /; Secure/);
    assert.match(response.headers.get('set-cookie')!, /; HttpOnly/);
    const { hashPassword } = await import('../src/auth.js');
    const workspace = store.createWorkspace('HTTPS Studio');
    store.createUser({ email: 'secure@example.com', passwordHash: await hashPassword('Secure-test-password-123'), workspaceId: workspace.id, role: 'admin' });
    const csrf = (await response.text()).match(/name="_csrf" value="([a-f0-9]+)"/)![1];
    const login = await fetch(`http://127.0.0.1:${(server.address() as AddressInfo).port}/login`, {
      method: 'POST', redirect: 'manual', headers: { Cookie: response.headers.get('set-cookie')!.split(';')[0], Origin: 'https://admin.example.com', 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams({ _csrf: csrf, email: 'secure@example.com', password: 'Secure-test-password-123' }),
    });
    assert.equal(login.status, 303);
    assert.match(login.headers.get('set-cookie')!, /; Secure/);
  } finally { await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});
