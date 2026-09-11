import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { parseEvent } from '../src/devices/telemetry.js';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { connectAsync, type MqttClient } from 'mqtt';
import { PlatformStore } from '../src/store.js';
import { attachRuntime } from '../src/devices/runtime.js';

async function until(check: () => boolean) {
  const deadline = Date.now() + 4000;
  while (!check()) {
    assert.ok(Date.now() < deadline, 'MQTT payment did not converge');
    await new Promise(resolve => setTimeout(resolve, 20));
  }
}

test('device payment requests accept only identity-free server-priced provider requests', () => {
  const request = { v: 1, id: randomUUID(), type: 'payment.request', orderId: randomUUID(), provider: 'alipay', requestKey: randomUUID() };
  assert.deepEqual(parseEvent(request), request);
  for (const provider of ['wechat', 'paypal']) assert.equal(parseEvent({ ...request, provider }).type, 'payment.request');
  for (const extra of [{ amountMinor: 1 }, { currency: 'CNY' }, { merchant: 'attacker' }, { workspaceId: randomUUID() }, { source: 'simulation' }]) {
    assert.throws(() => parseEvent({ ...request, ...extra }), /Invalid event/);
  }
  for (const invalid of [{ provider: 'cash' }, { requestKey: '' }, { orderId: 'invalid' }]) assert.throws(() => parseEvent({ ...request, ...invalid }), /Invalid event/);
});

test('MQTT accepts a deferred target printer receipt across its nonzero custody boundary', { timeout: 15000 }, async () => {
  const store = new PlatformStore(':memory:'), workspace = store.createWorkspace('Deferred MQTT');
  const actor = store.createUser({ email: 'deferred-mqtt@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Shop' });
  const source = store.devices.register(actor, { name: 'Camera', serial: randomUUID(), model: 'Mini', locationId: location.id });
  const target = store.devices.register(actor, { name: 'Printer', serial: randomUUID(), model: 'Mini', locationId: location.id });
  store['db'].prepare('UPDATE devices SET ownership_started_at=? WHERE id=?').run(Date.now() - 10, target.id);
  store.customerPrint.saveSettings(actor, source.id, { mode: 'deferred', copies: 1, enabledPrinter: false, expectedRevision: 0 });
  store.customerPrint.saveSettings(actor, target.id, { mode: 'immediate', copies: 1, enabledPrinter: true, expectedRevision: 0 });
  const credential = store.devices.issueCredential(actor, target.id);
  for (const device of [source, target]) store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: 'sim-1', config: '1', printProtocol: 1 }, Date.now(), 'simulation');
  const orderId = randomUUID();
  store.telemetry.ingest(source, { v: 1, id: randomUUID(), type: 'order', orderId, transactionId: randomUUID(), amountMinor: 2000, currency: 'CNY', paidAt: Date.now(), photoCount: 1, photos: [`${workspace.id}/${source.id}/${orderId}/photo.jpg`] }, Date.now(), 'simulation');
  const customer = store.customerPrint.createCustomer();
  store.customerPrint.claimAlbum(customer.id, store.customerPrint.issueAlbumClaim(actor, orderId).token);
  const payment = store.customerPrint.requestPayment(customer.id, orderId, 'alipay', randomUUID());
  store.customerPrint.processPayment(payment.id);
  const attempt = store.customerPrint.requestPrint(customer.id, orderId, store.customerPrint.issuePrinterCode(actor, target.id).token, randomUUID());
  const server = createServer(), runtime = await attachRuntime(server, store, { tickMs: 20 });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  let client: MqttClient | undefined;
  try {
    client = await connectAsync(`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`, { username: target.id, clientId: target.id, password: credential, clean: true, keepalive: 10, reconnectPeriod: 0, protocolVersion: 4 });
    client.on('error', () => {});
    const receipt = { v: 1, id: randomUUID(), type: 'fulfillment', orderId, operationId: attempt.id, stage: 'print', status: 'succeeded', sequence: 2, occurredAt: Date.now(), message: 'Printed', printedCopies: 1, wastedCopies: 0 };
    await client.publishAsync(`v1/${workspace.id}/devices/${target.id}/events`, JSON.stringify(receipt), { qos: 1 });
    assert.equal(store.printJobs.summary(workspace.id, orderId)?.state, 'completed');
    assert.equal(store['db'].prepare('SELECT COUNT(*) AS n FROM device_event_quarantine WHERE device_id=? AND event_id=?').get(target.id, receipt.id)!.n, 0);
  } finally {
    await client?.endAsync(true); await runtime.close();
    await new Promise<void>(resolve => server.close(() => resolve())); store.close();
  }
});

test('MQTT drains persisted payment requests exactly once and isolates trusted payment publications', { timeout: 15000 }, async () => {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Payment MQTT');
  const actor = store.createUser({ email: 'payment-mqtt@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Shop' });
  const device = store.devices.register(actor, { name: 'Booth', serial: randomUUID(), model: 'Mini', locationId: location.id });
  store.customerPrint.saveSettings(actor, device.id, { mode: 'immediate', copies: 1, enabledPrinter: true, expectedRevision: 0 });
  const credential = store.devices.issueCredential(actor, device.id);
  const order = (source: 'simulation' | 'device' = 'simulation') => {
    const orderId = randomUUID();
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'order', orderId, transactionId: randomUUID(), amountMinor: 2000, currency: 'CNY', paidAt: Date.now(), photoCount: 0, photos: [] }, Date.now(), source);
    return orderId;
  };
  const queuedOrder = order(), requestKey = randomUUID();
  const queued = store.customerPrint.requestAutomationPayment(actor, queuedOrder, { requestKey });
  assert.equal(store.workflows.summary(workspace.id, queuedOrder).channelPayments.length, 0);
  assert.ok(store.customerPrint.pendingPayments().some(value => value.id === queued.id));
  const server = createServer();
  const runtime = await attachRuntime(server, store, { tickMs: 20 });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  let client: MqttClient | undefined;
  try {
    await until(() => store.workflows.summary(workspace.id, queuedOrder).channelPayments.length === 1);
    const jobId = store.printJobs.summary(workspace.id, queuedOrder)?.id;
    assert.ok(jobId);
    assert.equal(store.customerPrint.requestAutomationPayment(actor, queuedOrder, { requestKey }).id, queued.id);
    store.customerPrint.processPayment(queued.id);
    assert.equal(store.workflows.summary(workspace.id, queuedOrder).channelPayments.length, 1);
    assert.equal(store.printJobs.summary(workspace.id, queuedOrder)?.id, jobId);
    const url = `ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`;
    client = await connectAsync(url, { username: device.id, clientId: device.id, password: credential, clean: true, keepalive: 10, reconnectPeriod: 0, protocolVersion: 4 });
    client.on('error', () => {});
    const topic = `v1/${workspace.id}/devices/${device.id}/events`;
    await client.publishAsync(topic, JSON.stringify({ v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: 'sim-1', config: '1' }), { qos: 1 });
    const deviceOrder = order();
    const request = { v: 1, id: randomUUID(), type: 'payment.request', orderId: deviceOrder, provider: 'wechat', requestKey: randomUUID() };
    await client.publishAsync(topic, JSON.stringify(request), { qos: 1 });
    await until(() => store.workflows.summary(workspace.id, deviceOrder).channelPayments.length === 1);
    await client.publishAsync(topic, JSON.stringify(request), { qos: 1 });
    await client.publishAsync(topic, JSON.stringify({ ...request, id: randomUUID() }), { qos: 1 });
    assert.equal(store.workflows.summary(workspace.id, deviceOrder).channelPayments.length, 1);
    assert.throws(() => store.telemetry.ingest(device, { ...request, id: randomUUID(), orderId: order('device'), requestKey: randomUUID() }, Date.now(), 'simulation'));
    await assert.rejects(client.subscribeAsync('v1/internal/payment/events', { qos: 1 }));
    let closed = false;
    client.on('close', () => { closed = true; });
    client.publish('v1/internal/payment/events', JSON.stringify({ v: 1, type: 'payment.process', id: queued.id }), { qos: 1 }, () => {});
    await until(() => closed);
    assert.equal(store.workflows.summary(workspace.id, queuedOrder).channelPayments.length, 1);
  } finally {
    await client?.endAsync(true);
    await runtime.close();
    await new Promise<void>(resolve => server.close(() => resolve()));
    store.close();
  }
});
