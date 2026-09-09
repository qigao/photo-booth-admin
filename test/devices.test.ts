import { removeDealerMigrations } from './schema-fixtures.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';
import type { AddressInfo } from 'node:net';
import { DatabaseSync } from 'node:sqlite';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createHash } from 'node:crypto';

test('device registry isolates workspaces and supports credential rotation and revocation', () => {
  const store = new PlatformStore(':memory:');
  try {
    assert.ok(store.devices, 'physical device registry must exist');
    const a = store.createWorkspace('One');
    const b = store.createWorkspace('Two');
    const admin = store.createUser({ email: 'a@example.com', passwordHash: 'test', workspaceId: a.id, role: 'admin' });
    const other = store.createUser({ email: 'b@example.com', passwordHash: 'test', workspaceId: b.id, role: 'admin' });
    const viewer = store.createUser({ email: 'v@example.com', passwordHash: 'test', workspaceId: a.id, role: 'viewer' });
    const location = store.devices.addLocation(admin, { name: 'Downtown', address: '1 Main Street' });
    const otherLocation = store.devices.addLocation(other, { name: 'Private store', address: '' });
    const input = { name: 'Lobby booth', serial: ' pb-001 ', model: 'Classic', locationId: location.id };
    const device = store.devices.register(admin, input);
    assert.equal(device.serial, 'PB-001');
    assert.equal(device.lastSeenAt, null);
    assert.equal(device.credentialStatus, 'not-issued');
    assert.equal(store.devices.get(b.id, device.id), null);
    assert.equal(store.devices.list(b.id).length, 0);
    assert.throws(() => store.devices.register(admin, input), /serial/i);
    assert.throws(() => store.devices.register(other, { ...input, locationId: otherLocation.id }), /serial/i);
    assert.throws(() => store.devices.register(admin, { ...input, serial: 'PB-002', locationId: otherLocation.id }), /Location/);
    assert.throws(() => store.devices.register(viewer, { ...input, serial: 'PB-003' }), /Permission/);
    assert.throws(() => store.devices.update(viewer, device.id, { name: 'Not allowed', locationId: location.id }), /Permission/);
    assert.throws(() => store.devices.revokeCredential(viewer, device.id), /Permission/);
    assert.throws(() => store.devices.update(other, device.id, { name: 'stolen', locationId: otherLocation.id }), /not found/);
    const secret = store.devices.issueCredential(admin, device.id);
    assert.equal(store.devices.authenticate(device.id, secret)?.id, device.id);
    assert.doesNotMatch(JSON.stringify(store.devices.get(a.id, device.id)), new RegExp(secret));
    const rotated = store.devices.issueCredential(admin, device.id);
    assert.equal(store.devices.authenticate(device.id, secret), null);
    assert.equal(store.devices.authenticate(device.id, rotated)?.id, device.id);
    store.devices.revokeCredential(admin, device.id);
    assert.equal(store.devices.authenticate(device.id, rotated), null);
    assert.equal(store.devices.get(a.id, device.id)?.credentialStatus, 'revoked');
    store.devices.update(admin, device.id, { name: 'Entrance booth', locationId: location.id });
    assert.equal(store.devices.list(a.id, { q: 'entrance' }).length, 1);
    assert.equal(store.devices.list(a.id, { q: 'zzzz' }).length, 0);
    assert.ok(store.audit(a.id).some(row => row.action === 'device.credential.revoked' && row.target === device.id));
    assert.equal(store.audit(b.id).some(row => row.target === device.id), false);
  } finally { store.close(); }
});

test('migration preserves existing users and bookings; device credentials persist and audit failures roll back', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'frame-devices-'));
  const file = join(dir, 'admin.sqlite');
  let store = new PlatformStore(file);
  try {
    const workspace = store.createWorkspace('Existing studio');
    const actor = store.createUser({ email: 'existing@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
    store.addBooking(actor, { name: 'Existing event', email: 'client@example.com', date: '2026-10-12', booth: 'Mini', amount: 123.45 });
    const session = store.createSession(actor.id);
    store.close();
    // Reconstruct the previous version's database by removing only the new empty tables.
    const previous = new DatabaseSync(file);
    try { removeDealerMigrations(previous); previous.exec('DROP TABLE device_events; DROP TABLE device_commands; DROP TABLE devices; DROP TABLE locations; DELETE FROM schema_migrations WHERE version>=2;'); }
    finally { previous.close(); }
    store = new PlatformStore(file);
    assert.equal(store.session(session.token)?.user?.id, actor.id);
    assert.equal(store.bookings(workspace.id)[0].amount, 123.45);
    const location = store.devices.addLocation(actor, { name: 'Existing venue' });
    const device = store.devices.register(actor, { name: 'Camera one', serial: 'PERSIST-1', model: 'Mini', locationId: location.id });
    const token = store.devices.issueCredential(actor, device.id);
    store.close();
    store = new PlatformStore(file);
    assert.equal(store.devices.get(workspace.id, device.id)?.serial, 'PERSIST-1');
    assert.equal(store.devices.authenticate(device.id, token)?.id, device.id);
    const inspector = new DatabaseSync(file);
    try {
      assert.equal(inspector.prepare('SELECT credential_hash FROM devices WHERE id=?').get(device.id)?.credential_hash, createHash('sha256').update(token).digest('hex'));
      assert.doesNotMatch(JSON.stringify(store.audit(workspace.id)), new RegExp(token));
      inspector.exec("CREATE TRIGGER reject_device_audit BEFORE INSERT ON audit WHEN NEW.action LIKE 'device.%' BEGIN SELECT RAISE(ABORT,'audit failure'); END;");
      assert.throws(() => store.devices.issueCredential(actor, device.id), /audit failure/);
      assert.equal(store.devices.authenticate(device.id, token)?.id, device.id);
      assert.throws(() => store.devices.revokeCredential(actor, device.id), /audit failure/);
      assert.equal(store.devices.authenticate(device.id, token)?.id, device.id);
      assert.throws(() => store.devices.register(actor, { name: 'Rollback', serial: 'ROLLBACK-1', model: 'Classic', locationId: location.id }), /audit failure/);
      assert.equal(store.devices.list(workspace.id).length, 1);
    } finally { inspector.close(); }
  } finally { store.close(); await rm(dir, { recursive: true, force: true }); }
});

test('device HTTP routes enforce role, CSRF, validation and workspace boundaries', async () => {
  const store = new PlatformStore(':memory:');
  const server = createApp({ store }).listen(0, '127.0.0.1');
  await new Promise<void>(resolve => server.once('listening', resolve));
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const a = store.createWorkspace('A');
  const b = store.createWorkspace('B');
  const admin = store.createUser({ email: 'a@example.com', passwordHash: 'test', workspaceId: a.id, role: 'admin' });
  const viewer = store.createUser({ email: 'v@example.com', passwordHash: 'test', workspaceId: a.id, role: 'viewer' });
  const other = store.createUser({ email: 'b@example.com', passwordHash: 'test', workspaceId: b.id, role: 'admin' });
  const session = store.createSession(admin.id);
  const viewerSession = store.createSession(viewer.id);
  const otherSession = store.createSession(other.id);
  const req = (path: string, s = session, body?: Record<string, string>, headers: Record<string, string> = {}) => fetch(base + path, { redirect: 'manual', method: body ? 'POST' : 'GET', headers: { Cookie: `frame_session=${s.token}`, ...(body ? { 'Content-Type': 'application/x-www-form-urlencoded' } : {}), ...headers }, body: body ? new URLSearchParams(body) : undefined });
  try {
    assert.equal((await req('/devices')).status, 200);
    assert.equal((await req('/locations', session, { name: 'Missing CSRF' })).status, 403);
    assert.equal((await req('/locations', viewerSession, { name: 'Forbidden', _csrf: viewerSession.csrf })).status, 403);
    assert.equal((await req('/locations', session, { name: 'Downtown', address: '', _csrf: session.csrf })).status, 303);
    const registrationHtml = await (await req('/devices')).text();
    const serialPattern = registrationHtml.match(/name="serial"[^>]*pattern="([^"]+)"/)![1];
    const browserPattern = new RegExp(`^(?:${serialPattern})$`, 'v');
    assert.equal(browserPattern.test('PB-HTTP'), true);
    assert.equal(browserPattern.test('PB INVALID'), false);
    const location = store.devices.locations(a.id)[0];
    const body = { name: '<script>Lobby</script>', serial: 'PB-HTTP', model: 'Mirror', locationId: location.id, _csrf: session.csrf };
    assert.equal((await req('/devices', session, { ...body, model: 'bad' })).status, 422);
    assert.equal((await req('/devices', viewerSession, { ...body, _csrf: viewerSession.csrf })).status, 403);
    const created = await req('/devices', session, body);
    assert.equal(created.status, 303);
    const url = created.headers.get('location')!;
    assert.match(await (await req(url)).text(), /&lt;script&gt;Lobby/);
    assert.equal((await req(url, otherSession)).status, 404);
    const directHtml = await (await req(url)).text();
    assert.match(directHtml, /data-device-page/);
    assert.match(directHtml, /data-live-device/);
    const modalHtml = directHtml.match(/<dialog[^>]*data-device-modal[\s\S]*?<\/dialog>/)![0];
    assert.doesNotMatch(modalHtml, /data-device-content/);
    const background = directHtml.replace(/<dialog[\s\S]*?<\/dialog>/g, '');
    assert.doesNotMatch(background, /data-device-action/);
    for (const page of ['/', '/devices', '/locations', '/bookings', '/booths', url]) {
      const html = await (await req(page)).text();
      const visiblePage = html.replace(/<dialog[\s\S]*?<\/dialog>/g, '');
      for (const form of visiblePage.matchAll(/<form\b[^>]*>/g)) {
        if (/method="post"/.test(form[0])) assert.match(form[0], /action="\/logout"/, `${page}: management form outside modal`);
      }
    }
    for (const operation of ['edit', 'diagnostic', 'connection', 'simulation', 'delete']) {
      const path = url + '/actions/' + operation;
      const actionHtml = await (await req(path)).text();
      assert.match(actionHtml.match(/<dialog[^>]*data-device-modal[\s\S]*?<\/dialog>/)![0], /data-device-content/);
      const detailFragment = await (await req(path + '?fragment=1')).text();
      assert.match(detailFragment, /data-device-content/);
      assert.doesNotMatch(detailFragment, /DOCTYPE|data-device-modal/);
      assert.equal((await req(path + '?fragment=1', otherSession)).status, 404);
      assert.equal((await req(path + '?fragment=1', viewerSession)).status, 403);
    }
    const viewerDetail = await (await req(url, viewerSession)).text();
    assert.match(viewerDetail, /data-live-device/);
    assert.doesNotMatch(viewerDetail, /data-device-action|Edit device|Delete device/);
    const modalHeaders = { Accept: 'application/json', 'X-Device-Modal': '1' };
    assert.equal((await req(url + '/credential', session, { _csrf: '' }, modalHeaders)).status, 403);
    assert.equal((await req(url + '/credential', viewerSession, { _csrf: viewerSession.csrf }, modalHeaders)).status, 403);
    assert.equal((await req(url + '/credential', otherSession, { _csrf: otherSession.csrf }, modalHeaders)).status, 404);
    const modalIssued = await req(url + '/credential', session, { _csrf: session.csrf }, modalHeaders);
    assert.equal(modalIssued.status, 200);
    assert.equal(modalIssued.headers.get('cache-control'), 'no-store');
    const issuedHtml = await modalIssued.text();
    assert.match(issuedHtml, /data-device-secret/);
    assert.match(issuedHtml, /data-device-content/);
    assert.doesNotMatch(issuedHtml, /DOCTYPE/);
    const modalSecret = issuedHtml.match(/data-device-secret>([a-f0-9]+)</)![1];
    assert.doesNotMatch(await (await req(url + '?fragment=1')).text(), new RegExp(modalSecret));
    const updated = await req(url, session, { name: 'Updated', locationId: location.id, _csrf: session.csrf }, modalHeaders);
    assert.equal(updated.status, 200);
    assert.equal((await updated.json() as { ok: boolean }).ok, true);

    assert.equal((await req(url + '/credential', viewerSession, { _csrf: viewerSession.csrf })).status, 403);
    assert.equal((await req(url, viewerSession, { name: 'Denied', locationId: location.id, _csrf: viewerSession.csrf })).status, 403);
    assert.equal((await req(url + '/credential/revoke', viewerSession, { _csrf: viewerSession.csrf })).status, 403);
    assert.equal((await req(url + '/credential', otherSession, { _csrf: otherSession.csrf })).status, 404);
    const issuance = await req(url + '/credential', session, { _csrf: session.csrf });
    assert.equal(issuance.status, 200);
    assert.equal(issuance.headers.get('cache-control'), 'no-store');
    const secret = (await issuance.text()).match(/data-device-secret>([a-f0-9]+)</)![1];
    assert.doesNotMatch(await (await req(url)).text(), new RegExp(secret));
    assert.equal((await req(url + '/credential/revoke', session, { _csrf: session.csrf })).status, 303);
    const fragment = await (await req('/devices?fragment=1&q=PB-HTTP')).text();
    assert.match(fragment, /PB-HTTP/);
    assert.doesNotMatch(fragment, /DOCTYPE/);
    assert.match(await (await req('/devices?fragment=1&q=nothing')).text(), /No devices found/);
    assert.doesNotMatch(await (await req('/devices', otherSession)).text(), /PB-HTTP/);
    assert.doesNotMatch(await (await req('/devices', viewerSession)).text(), /Register device/);
  } finally { await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});
