import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';
import { CustomerIdentityStore } from '../src/customer-identity.js';

function fixture() {
  const store = new PlatformStore(':memory:'), db = store['db'], identities = new CustomerIdentityStore(db);
  const workspace = store.createWorkspace('Identity albums');
  const actor = store.createUser({ email: 'identity@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Shop' });
  const device = store.devices.register(actor, { name: 'Booth', serial: randomUUID(), model: 'Mini', locationId: location.id });
  const album = (customerId: string, key?: string) => {
    const orderId = randomUUID();
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'order', orderId, transactionId: randomUUID(), amountMinor: 1, currency: 'CNY', paidAt: Date.now(), photoCount: 1, photos: [`${workspace.id}/${device.id}/${orderId}/photo.jpg`] }, Date.now(), 'simulation');
    const claim = store.customerPrint.issueAlbumClaim(actor, orderId);
    store.customerPrint.claimAlbum(customerId, claim.token);
    const payment = key ? store.customerPrint.requestPayment(customerId, orderId, 'wechat', key) : null;
    return { orderId, claim, payment };
  };
  return { store, db, identities, album };
}
const wx = { provider: 'wechat' as const, appId: 'wx-app', subject: 'user-one' };
const ali = { provider: 'alipay' as const, appId: 'ali-app', subject: 'user-one' };

test('verified identity persists after expiration and revocation, separated by provider and app', () => {
  const { store, db, identities, album } = fixture();
  try {
    const first = identities.login(wx), owned = album(first.id);
    db.prepare('UPDATE customer_sessions SET expires_at=1 WHERE customer_id=?').run(first.id);
    assert.equal(identities.session(first.token), null);
    const next = identities.login(wx);
    assert.equal(next.id, first.id);
    assert.equal(store.customerPrint.album(next.id, owned.orderId).orderId, owned.orderId);
    assert.notEqual(identities.login(ali).id, first.id);
    assert.notEqual(identities.login({ ...wx, appId: 'another-app' }).id, first.id);
    assert.equal(identities.session(next.token)?.provider, 'wechat');
    assert.equal(db.prepare('SELECT 1 FROM customer_sessions WHERE token_hash=?').get(next.token), undefined);
    identities.revoke(next.token);
    assert.equal(identities.session(next.token), null);
    assert.equal(identities.login(wx).id, first.id);
  } finally { store.close(); }
});

test('link requires dual proof and initiator confirmation, preserves ownership and revokes source sessions', () => {
  const { store, db, identities, album } = fixture();
  try {
    const target = identities.login(wx), source = identities.login(ali), owned = album(source.id, 'pay-one');
    const before = db.prepare('SELECT * FROM device_orders WHERE order_id=?').get(owned.orderId);
    const ticket = identities.createLink(target.id);
    assert.throws(() => identities.confirmLink(target.id, ticket.id));
    assert.throws(() => identities.joinLink(target.id, ticket.token));
    assert.equal(identities.joinLink(source.id, ticket.token).status, 'joined');
    assert.throws(() => identities.confirmLink(source.id, ticket.id));
    assert.throws(() => store.customerPrint.album(target.id, owned.orderId));
    assert.deepEqual(identities.link(target.id, ticket.id).otherProviders, ['alipay']);
    assert.equal(identities.confirmLink(target.id, ticket.id).status, 'confirmed');
    assert.equal(identities.confirmLink(target.id, ticket.id).status, 'confirmed');
    assert.equal(identities.session(source.token), null);
    assert.throws(() => identities.assertCustomer(source.id));
    assert.equal(identities.login(ali).id, target.id);
    assert.equal(store.customerPrint.album(target.id, owned.orderId).orderId, owned.orderId);
    assert.equal(store.customerPrint.claimAlbum(target.id, owned.claim.token).orderId, owned.orderId);
    assert.equal(db.prepare('SELECT requester_id FROM customer_payment_requests WHERE id=?').get(owned.payment!.id)!.requester_id, target.id);
    assert.deepEqual(db.prepare('SELECT * FROM device_orders WHERE order_id=?').get(owned.orderId), before);
    store.customerPrint.processPayment(owned.payment!.id);
    assert.equal(db.prepare('SELECT status FROM customer_payment_requests WHERE id=?').get(owned.payment!.id)!.status, 'confirmed');
    assert.deepEqual(db.prepare('PRAGMA foreign_key_check').all(), []);
    assert.throws(() => identities.joinLink(identities.login({ ...ali, subject: 'third' }).id, ticket.token));
  } finally { store.close(); }
});

test('browser sessions keep their contract and can explicitly link permanent album ownership', () => {
  const { store, identities, album } = fixture();
  try {
    const browser = store.customerPrint.createCustomer(), target = identities.login(wx), owned = album(browser.id);
    assert.equal(identities.session(browser.token)?.provider, null);
    assert.equal(store.customerPrint.customer(browser.token)?.csrf, browser.csrf);
    const ticket = identities.createLink(target.id);
    identities.joinLink(browser.id, ticket.token);
    identities.confirmLink(target.id, ticket.id);
    assert.equal(store.customerPrint.customer(browser.token), null);
    assert.equal(store.customerPrint.album(target.id, owned.orderId).orderId, owned.orderId);
  } finally { store.close(); }
});

test('link expiry, inactive accounts, identity and payment key conflicts fail atomically', () => {
  const { store, db, identities, album } = fixture();
  try {
    const target = identities.login(wx), sameProvider = identities.login({ ...wx, subject: 'second' });
    const conflicting = identities.createLink(target.id);
    identities.joinLink(sameProvider.id, conflicting.token);
    assert.throws(() => identities.confirmLink(target.id, conflicting.id));
    assert.equal(identities.login({ ...wx, subject: 'second' }).id, sameProvider.id);
    const source = identities.login(ali), owned = album(source.id, 'collision');
    album(target.id, 'collision');
    const ticket = identities.createLink(target.id);
    identities.joinLink(source.id, ticket.token);
    assert.throws(() => identities.confirmLink(target.id, ticket.id));
    assert.equal(store.customerPrint.album(source.id, owned.orderId).orderId, owned.orderId);
    assert.ok(identities.session(source.token));
    db.prepare('UPDATE customer_account_links SET expires_at=1 WHERE id=?').run(ticket.id);
    assert.throws(() => identities.confirmLink(target.id, ticket.id));
    assert.throws(() => identities.joinLink(source.id, ticket.token));
    identities.revoke(source.token);
    assert.throws(() => identities.createLink(source.id));
    assert.throws(() => identities.createLink('unknown'));
  } finally { store.close(); }
});

test('link rejects duplicate album order IDs across workspaces without changing either account', () => {
  const { store, db, identities, album } = fixture();
  try {
    const target = identities.login(wx), source = identities.login(ali), first = album(target.id, 'first-payment');
    const workspace = store.createWorkspace('Second dealer');
    const actor = store.createUser({ email: 'second-dealer@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
    const location = store.devices.addLocation(actor, { name: 'Second shop' });
    const device = store.devices.register(actor, { name: 'Second booth', serial: randomUUID(), model: 'Mini', locationId: location.id });
    const orderId = first.orderId;
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'order', orderId, transactionId: randomUUID(), amountMinor: 1, currency: 'CNY', paidAt: Date.now(), photoCount: 1, photos: [`${workspace.id}/${device.id}/${orderId}/photo.jpg`] }, Date.now(), 'simulation');
    store.customerPrint.claimAlbum(source.id, store.customerPrint.issueAlbumClaim(actor, orderId).token);
    store.customerPrint.requestPayment(source.id, orderId, 'alipay', 'second-payment');
    const targetAlbums = store.customerPrint.albums(target.id), sourceAlbums = store.customerPrint.albums(source.id);
    assert.equal(targetAlbums.length, 1);
    assert.equal(sourceAlbums.length, 1);
    assert.notEqual(targetAlbums[0]!.workspaceId, sourceAlbums[0]!.workspaceId);
    const ticket = identities.createLink(target.id);
    identities.joinLink(source.id, ticket.token);
    const snapshot = () => ['customer_accounts', 'customer_sessions', 'customer_platform_identities', 'customer_albums', 'customer_album_claims', 'customer_payment_requests', 'customer_account_links', 'device_orders'].map(table => db.prepare(`SELECT * FROM ${table} ORDER BY rowid`).all());
    const before = snapshot();
    assert.throws(() => identities.confirmLink(target.id, ticket.id), { status: 409 });
    assert.deepEqual(snapshot(), before);
    assert.deepEqual(store.customerPrint.albums(target.id), targetAlbums);
    assert.deepEqual(store.customerPrint.albums(source.id), sourceAlbums);
    assert.equal(identities.session(target.token)?.id, target.id);
    assert.equal(identities.session(source.token)?.id, source.id);
  } finally { store.close(); }
});
