import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';

function fixture() {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Scoped data');
  const actor = store.createUser({ email: 'scope@example.com', passwordHash: 'test', role: 'admin', workspaceId: workspace.id });
  const visibleLocation = store.devices.addLocation(actor, { name: 'Visible' });
  const hiddenLocation = store.devices.addLocation(actor, { name: 'Hidden' });
  const visible = store.devices.register(actor, { name: 'Visible booth', serial: 'VISIBLE', model: 'Mini', locationId: visibleLocation.id });
  const hidden = store.devices.register(actor, { name: 'Hidden booth', serial: 'HIDDEN', model: 'Mini', locationId: hiddenLocation.id });
  return { store, actor, visibleLocation, hiddenLocation, visible, hidden };
}

function order(store: PlatformStore, device: { id: string; workspaceId: string }, amountMinor: number, occurredAt: number) {
  const orderId = randomUUID();
  store.telemetry.ingest(device, {
    v: 1, id: randomUUID(), type: 'order', orderId, transactionId: randomUUID(), amountMinor,
    currency: 'CNY', paidAt: occurredAt, photoCount: 1, photos: [`${device.workspaceId}/${device.id}/${orderId}/1.jpg`]
  }, occurredAt + 1000);
  return orderId;
}

test('order reads scope before totals and pagination, and empty scope exposes nothing', () => {
  const { store, actor, visibleLocation, hiddenLocation, visible, hidden } = fixture();
  const now = Date.now() + 10_000;
  try {
    const visibleIds = [order(store, visible, 700, now - 10_000), order(store, visible, 800, now - 11_000)];
    const hiddenIds = Array.from({ length: 51 }, (_, index) => order(store, hidden, 900 + index, now - 1000 - index));
    const scoped = store.orders.list(actor.workspaceId, {}, now, [visibleLocation.id]);
    assert.equal(scoped.total, 2); assert.deepEqual(scoped.rows.map(row => row.orderId), visibleIds);
    assert.ok(scoped.rows.every(row => row.locationId === visibleLocation.id));
    assert.equal(store.orders.list(actor.workspaceId, {}, now, []).total, 0);
    assert.equal(store.orders.list(actor.workspaceId, {}, now, null).total, 53);
    assert.throws(() => store.orders.list(actor.workspaceId, { page: '2' }, now, [visibleLocation.id]), /out of range/i);
    assert.equal(store.orders.get(actor.workspaceId, visibleIds[0], [visibleLocation.id]).orderId, visibleIds[0]);
    assert.throws(() => store.orders.get(actor.workspaceId, hiddenIds[0], [visibleLocation.id]), /not found/i);
    assert.throws(() => store.orders.photo(actor.workspaceId, hiddenIds[0], 0, false, [visibleLocation.id]), /not found/i);
    assert.equal(store.orders.get(actor.workspaceId, hiddenIds[0], [hiddenLocation.id]).orderId, hiddenIds[0]);
  } finally { store.close(); }
});

test('analytics reads scope selectors, direct history, aggregates and export source rows', () => {
  const { store, actor, visibleLocation, hiddenLocation, visible, hidden } = fixture();
  const now = Date.parse('2026-09-09T12:00:00+08:00');
  try {
    const visibleOrder = order(store, visible, 1200, now - 1000);
    order(store, hidden, 9800, now - 2000);
    const scopedDevices = store.analytics.devices(actor.workspaceId, [visibleLocation.id]) as { id: string; locationId: string }[];
    assert.deepEqual(scopedDevices.map(device => device.id), [visible.id]);
    assert.equal(scopedDevices[0].locationId, visibleLocation.id);
    assert.deepEqual(store.analytics.devices(actor.workspaceId, []), []);
    assert.equal(store.analytics.devices(actor.workspaceId, null).length, 2);
    assert.equal(store.analytics.history(actor.workspaceId, visible.id, {}, now, [visibleLocation.id]).total, 1);
    assert.throws(() => store.analytics.history(actor.workspaceId, hidden.id, {}, now, [visibleLocation.id]), /not found/i);
    const report = store.analytics.report(actor.workspaceId, { source: 'device' }, now, [visibleLocation.id]);
    assert.equal(report.revenueMinor, 1200); assert.equal(report.payments, 1);
    assert.deepEqual(report.rows.map(row => row.id), [visible.id]);
    assert.equal(store.analytics.report(actor.workspaceId, { source: 'device' }, now, []).revenueMinor, 0);
    assert.equal(store.analytics.report(actor.workspaceId, { source: 'device' }, now, null).revenueMinor, 11000);
    assert.throws(() => store.analytics.report(actor.workspaceId, { source: 'device', deviceId: hidden.id }, now, [visibleLocation.id]), /not found/i);
    const csvSource = store.orders.list(actor.workspaceId, {}, now, [visibleLocation.id]).rows;
    assert.deepEqual(csvSource.map(row => row.orderId), [visibleOrder]);
    assert.ok(csvSource.every(row => row.deviceId !== hidden.id));
    assert.equal(store.analytics.report(actor.workspaceId, { source: 'device', deviceId: hidden.id }, now, [hiddenLocation.id]).revenueMinor, 9800);
  } finally { store.close(); }
});

test('moving a device preserves historical order, refund and availability ownership', () => {
  const { store, actor, visibleLocation: a, hiddenLocation: b, visible: device } = fixture();
  const now = Date.now() + 10_000;
  try {
    const oldOrder = order(store, device, 1000, now - 20_000);
    store.analytics.beginObservation(now - 5000);
    store.analytics.heartbeat(device, 'healthy', 'device', now - 4000);
    const oldPayment = store.orders.get(actor.workspaceId, oldOrder).transactionId;
    store.lifecycle.relocate(actor,device.id,b.id,'Test relocation',now-2000);
    store.devices.update(actor, device.id, { name: 'Moved booth', locationId: b.id });
    const moved = store.devices.get(actor.workspaceId, device.id)!;
    const newOrder = order(store, moved, 2000, now - 1000);
    store.analytics.heartbeat(moved, 'healthy', 'device', now - 2000);
    store.analytics.observe(now);
    store.telemetry.ingest(moved, { v: 1, id: randomUUID(), type: 'refund', transactionId: randomUUID(), paymentTransactionId: oldPayment, amountMinor: 250, currency: 'CNY', occurredAt: now - 5000 }, now);

    assert.deepEqual(store.orders.list(actor.workspaceId, {}, now, [a.id]).rows.map(row => row.orderId), [oldOrder]);
    assert.deepEqual(store.orders.list(actor.workspaceId, {}, now, [b.id]).rows.map(row => row.orderId), [newOrder]);
    assert.equal(store.orders.photo(actor.workspaceId, oldOrder, 0, false, [a.id]).key.includes(oldOrder), true);
    assert.throws(() => store.orders.photo(actor.workspaceId, oldOrder, 0, false, [b.id]), /not found/i);

    const oldHistory = store.analytics.history(actor.workspaceId, device.id, {}, now, [a.id]);
    assert.equal(oldHistory.device.locationId, a.id);
    assert.equal(oldHistory.total, 2);
    assert.deepEqual(new Set(oldHistory.entries.map(entry => entry.kind)), new Set(['payment', 'refund']));
    assert.equal(store.analytics.history(actor.workspaceId, device.id, {}, now, [b.id]).total, 1);

    const oldReport = store.analytics.report(actor.workspaceId, { source: 'device' }, now, [a.id]);
    assert.equal(oldReport.revenueMinor, 1000); assert.equal(oldReport.refundMinor, 250); assert.equal(oldReport.rows[0].id, device.id);
    const newReport = store.analytics.report(actor.workspaceId, { source: 'device' }, now, [b.id]);
    assert.equal(newReport.revenueMinor, 2000); assert.equal(newReport.refundMinor, 0);
    assert.equal(oldReport.rows[0].onlineMs, 2000);
    assert.equal(newReport.rows[0].onlineMs, 2000);
  } finally { store.close(); }
});

test('a late order inherits the original payment location after its device moves', () => {
  const { store, actor, visibleLocation: a, hiddenLocation: b, visible: device } = fixture();
  const now = Date.now();
  const transactionId = randomUUID(), orderId = randomUUID();
  try {
    store.analytics.payment(device, { transactionId, amountMinor: 1500, currency: 'CNY', occurredAt: now - 2000 }, 'device', now - 1000);
    store.devices.update(actor, device.id, { name: 'Moved booth', locationId: b.id });
    const moved = store.devices.get(actor.workspaceId, device.id)!;
    store.telemetry.ingest(moved, {
      v: 1, id: randomUUID(), type: 'order', orderId, transactionId, amountMinor: 1500,
      currency: 'CNY', paidAt: now - 2000, photoCount: 1, photos: [`${actor.workspaceId}/${device.id}/${orderId}/1.jpg`]
    }, now);
    assert.equal(store.orders.get(actor.workspaceId, orderId, [a.id]).locationId, a.id);
    assert.equal(store.orders.photo(actor.workspaceId, orderId, 0, false, [a.id]).key.includes(orderId), true);
    assert.throws(() => store.orders.get(actor.workspaceId, orderId, [b.id]), /not found/i);
    assert.throws(() => store.orders.photo(actor.workspaceId, orderId, 0, false, [b.id]), /not found/i);
  } finally { store.close(); }
});
