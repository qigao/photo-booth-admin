import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';

function fixture() {
  const store = new PlatformStore(':memory:'), workspace = store.createWorkspace('Customer albums');
  const actor = store.createUser({ email: 'albums@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Shop' });
  const device = store.devices.register(actor, { name: 'Booth', serial: randomUUID(), model: 'Mini', locationId: location.id });
  const createOrder = (photos = true) => {
    const orderId = randomUUID(), key = `${workspace.id}/${device.id}/${orderId}/photo.jpg`;
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'order', orderId, transactionId: randomUUID(), amountMinor: 1, currency: 'CNY', paidAt: Date.now(), photoCount: 1, photos: photos ? [key] : [] }, Date.now(), 'simulation');
    return orderId;
  };
  return { store, actor, device, createOrder };
}

test('expired retained customer identities do not exhaust the active session limit', () => {
  const store = new PlatformStore(':memory:');
  try {
    store['db'].exec("WITH RECURSIVE counter(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM counter WHERE n<10000) INSERT INTO customer_accounts(id,created_at) SELECT 'expired-'||n,0 FROM counter; INSERT INTO customer_sessions(id,customer_id,token_hash,csrf,expires_at) SELECT id,id,'expired-hash-'||id,'expired-csrf',1 FROM customer_accounts");
    const customer = store.customerPrint.createCustomer();
    assert.equal(store.customerPrint.customer(customer.token)?.id, customer.id);
    assert.equal(store['db'].prepare('SELECT COUNT(*) AS n FROM customer_sessions').get()!.n, 10001);
  } finally { store.close(); }
});

test('single-use album claims isolate customers and freeze paid-order print settings', () => {
  const { store, actor, device, createOrder } = fixture();
  try {
    assert.ok(store.customerPrint, 'Customer print domain must be installed');
    store.customerPrint.saveSettings(actor, device.id, { mode: 'deferred', copies: 2, enabledPrinter: true, expectedRevision: 0 });
    const orderId = createOrder(), first = store.customerPrint.createCustomer(), other = store.customerPrint.createCustomer();
    const claim = store.customerPrint.issueAlbumClaim(actor, orderId);
    assert.throws(() => store.customerPrint.album(first.id, orderId));
    store.customerPrint.claimAlbum(first.id, claim.token);
    assert.equal(store.customerPrint.claimAlbum(first.id, claim.token).orderId, orderId, 'Same customer can retry a completed claim');
    assert.throws(() => store.customerPrint.claimAlbum(other.id, claim.token));
    assert.throws(() => store.customerPrint.album(other.id, orderId));
    assert.equal(store.customerPrint.album(first.id, orderId).mode, 'deferred');
    store.customerPrint.saveSettings(actor, device.id, { mode: 'immediate', copies: 1, enabledPrinter: true, expectedRevision: 1 });
    assert.equal(store.customerPrint.album(first.id, orderId).mode, 'deferred');
    const request = store.customerPrint.requestPayment(first.id, orderId, 'paypal', randomUUID());
    assert.equal(store.workflows.summary(actor.workspaceId, orderId).channelPayments.length, 0);
    store.customerPrint.processPayment(request.id);
    store.customerPrint.processPayment(request.id);
    const payments = store.workflows.summary(actor.workspaceId, orderId).channelPayments;
    assert.equal(payments.length, 1);
    assert.equal(payments[0]!.amountMinor, 1, 'Payment uses the frozen order price');
    assert.equal(payments[0]!.provider, 'paypal');
    assert.equal(store.printJobs.summary(actor.workspaceId, orderId)?.state, 'awaiting_scan');
    assert.equal(store.printJobs.summary(actor.workspaceId, orderId)?.attempts.length, 0);
    const firstCode = store.customerPrint.issuePrinterCode(actor, device.id);
    const secondCode = store.customerPrint.issuePrinterCode(actor, device.id);
    assert.throws(() => store.customerPrint.printer(firstCode.token));
    assert.equal(store.customerPrint.printer(secondCode.token).deviceId, device.id);
    store.customerPrint.revokeCustomer(first.token);
    assert.equal(store.customerPrint.customer(first.token), null);
    assert.throws(() => store.customerPrint.album(first.id, orderId));
  } finally { store.close(); }
});

test('queued payment is reauthorized and deletion prevents payment and private photo reads', () => {
  const { store, actor, device, createOrder } = fixture();
  try {
    store.customerPrint.saveSettings(actor, device.id, { mode: 'deferred', copies: 1, enabledPrinter: true, expectedRevision: 0 });
    const orderId = createOrder(), customer = store.customerPrint.createCustomer();
    store.customerPrint.claimAlbum(customer.id, store.customerPrint.issueAlbumClaim(actor, orderId).token);
    const key = randomUUID(), queued = store.customerPrint.requestPayment(customer.id, orderId, 'alipay', key);
    assert.equal(store.customerPrint.requestPayment(customer.id, orderId, 'alipay', key).id, queued.id);
    assert.throws(() => store.customerPrint.requestPayment(customer.id, orderId, 'wechat', key));
    store.orders.beginCollectionDelete(actor, orderId);
    store.customerPrint.processPayment(queued.id);
    assert.ok(!store.customerPrint.pendingPayments().some(row => row.id === queued.id));
    assert.equal(store.workflows.summary(actor.workspaceId, orderId).channelPayments.length, 0);
    assert.throws(() => store.customerPrint.photo(customer.id, orderId, 0));
  } finally { store.close(); }
});
