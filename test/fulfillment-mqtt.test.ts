import test from 'node:test';
import assert from 'node:assert/strict';
import { randomUUID } from 'node:crypto';
import { PlatformStore } from '../src/store.js';
import { parseEvent } from '../src/devices/telemetry.js';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { connectAsync } from 'mqtt';
import { createApp } from '../src/app.js';
import { attachRuntime } from '../src/devices/runtime.js';

const heartbeat = (patch: Record<string, unknown> = {}) => ({ v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: 'sim-1', config: '1', ...patch });

test('heartbeat capabilities are strict, optional, and persisted only when supplied', () => {
  const parsed = parseEvent(heartbeat({ capabilities: ['retry-upload', 'reprint'] }));
  assert.equal(parsed.type, 'heartbeat');
  if (parsed.type === 'heartbeat') assert.deepEqual(parsed.capabilities, ['retry-upload', 'reprint']);
  for (const capabilities of [['diagnostic'], ['retry-upload', 'retry-upload'], ['retry-upload', 'reprint', 'retry-upload'], 'retry-upload']) assert.throws(() => parseEvent(heartbeat({ capabilities })), /Invalid event/);
  const store = new PlatformStore(':memory:');
  try {
    const workspace = store.createWorkspace('Capabilities');
    const actor = store.createUser({ email: 'capabilities@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
    const location = store.devices.addLocation(actor, { name: 'Store' });
    const device = store.devices.register(actor, { name: 'Booth', serial: 'CAP-1', model: 'Mini', locationId: location.id });
    assert.deepEqual(device.capabilities, []);
    store.telemetry.ingest(device, heartbeat({ capabilities: ['reprint'] }), 1000);
    assert.deepEqual(store.devices.get(workspace.id, device.id)?.capabilities, ['reprint']);
    store.telemetry.ingest(device, heartbeat(), 2000);
    assert.deepEqual(store.devices.get(workspace.id, device.id)?.capabilities, ['reprint']);
  } finally { store.close(); }
});

test('fulfillment events validate every field and reject unknown channel claims', () => {
  const event = { v: 1, id: randomUUID(), type: 'fulfillment', orderId: randomUUID(), operationId: randomUUID(), stage: 'upload', status: 'failed', sequence: 2, occurredAt: 1234, message: 'Simulated upload failed; no photos were uploaded.' };
  assert.deepEqual(parseEvent(event), event);
  for (const patch of [{ stage: 'payment' }, { status: 'refunded' }, { sequence: -1 }, { sequence: 1.5 }, { occurredAt: -1 }, { message: '' }, { message: 'x'.repeat(501) }, { operationId: 'bad' }, { paymentTransactionId: randomUUID() }]) assert.throws(() => parseEvent({ ...event, ...patch }), /Invalid event/);
});

test('fulfillment commands bind retry intent to the original order, device, capability, and request key', () => {
  const store = new PlatformStore(':memory:');
  try {
    const workspace = store.createWorkspace('Fulfillment commands');
    const actor = store.createUser({ email: 'fulfillment@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
    const first = store.devices.addLocation(actor, { name: 'First' });
    const second = store.devices.addLocation(actor, { name: 'Second' });
    const device = store.devices.register(actor, { name: 'Booth', serial: 'FUL-1', model: 'Mini', locationId: first.id });
    const order = { v: 1, id: randomUUID(), type: 'order', orderId: randomUUID(), transactionId: randomUUID(), amountMinor: 2500, currency: 'CNY', paidAt: 100, photoCount: 1, photos: [] };
    store.telemetry.ingest(device, order, 200);
    store.devices.issueCredential(actor, device.id);
    assert.throws(() => store.telemetry.fulfillmentCommand(actor, order.orderId, 'reprint', randomUUID(), 'paper jam', 300), /capability/);
    store.telemetry.ingest(device, heartbeat({ capabilities: ['retry-upload', 'reprint'] }), 250);
    const requestKey = randomUUID();
    const command = store.telemetry.fulfillmentCommand(actor, order.orderId, 'reprint', requestKey, ' paper jam ', 300);
    assert.equal(command.type, 'reprint'); assert.equal(command.orderId, order.orderId); assert.equal(command.reason, 'paper jam'); assert.equal(command.expiresAt, 30_300);
    assert.equal(store.telemetry.fulfillmentCommand(actor, order.orderId, 'reprint', requestKey, 'paper jam', 301).id, command.id);
    assert.throws(() => store.telemetry.fulfillmentCommand(actor, order.orderId, 'retry-upload', requestKey, 'paper jam', 301), /Conflicting/);
    assert.throws(() => store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'result', commandId: command.id, outcome: 'succeeded', message: 'spoofed simulation' }, 305, 'simulation'), /source/);
    assert.equal(store.telemetry.commands(workspace.id, device.id).find(value => value.id === command.id)?.status, 'pending');
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'result', commandId: command.id, outcome: 'succeeded', message: 'done' }, 310);
    const simulatedOrder = { ...order, id: randomUUID(), orderId: randomUUID(), transactionId: randomUUID() };
    store.telemetry.ingest(device, simulatedOrder, 311, 'simulation');
    const simulated = store.telemetry.fulfillmentCommand(actor, simulatedOrder.orderId, 'retry-upload', randomUUID(), 'simulation retry', 312, true);
    assert.throws(() => store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'ack', commandId: simulated.id }, 313, 'device'), /source/);
    assert.equal(store.telemetry.commands(workspace.id, device.id).find(value => value.id === simulated.id)?.status, 'pending');
    store.telemetry.ingest(device, { v: 1, id: randomUUID(), type: 'result', commandId: simulated.id, outcome: 'succeeded', message: 'simulated' }, 314, 'simulation');
    store.devices.update(actor, device.id, { name: device.name, locationId: second.id });
    assert.throws(() => store.telemetry.fulfillmentCommand(actor, order.orderId, 'reprint', randomUUID(), 'again', 320), /moved/);
  } finally { store.close(); }
});

test('MQTT dispatches bound retry packets and ingests success and failure fulfillment receipts', { timeout: 10_000 }, async () => {
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('MQTT fulfillment');
  const actor = store.createUser({ email: 'mqtt-fulfillment@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Store' });
  const device = store.devices.register(actor, { name: 'Booth', serial: 'MQTT-FUL-1', model: 'Mini', locationId: location.id });
  const credential = store.devices.issueCredential(actor, device.id);
  const server = createServer(createApp({ store }));
  const runtime = await attachRuntime(server, store, { tickMs: 20 });
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
  const client = await connectAsync(`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`, { username: device.id, clientId: device.id, password: credential, protocolVersion: 4, clean: true, keepalive: 10, reconnectPeriod: 0 });
  const prefix = `v1/${workspace.id}/devices/${device.id}`;
  try {
    await client.subscribeAsync(`${prefix}/commands`, { qos: 1 });
    await client.publishAsync(`${prefix}/events`, JSON.stringify(heartbeat({ firmware: 'device-1', capabilities: ['retry-upload', 'reprint'] })), { qos: 1 });
    const order = { v: 1, id: randomUUID(), type: 'order', orderId: randomUUID(), transactionId: randomUUID(), amountMinor: 2500, currency: 'CNY', paidAt: Date.now() - 1000, photoCount: 1, photos: [] };
    await client.publishAsync(`${prefix}/events`, JSON.stringify(order), { qos: 1 });
    const run = async (type: 'retry-upload' | 'reprint', outcome: 'succeeded' | 'failed') => {
      const packet = new Promise<Record<string, unknown>>(resolve => client.once('message', (_topic, payload) => resolve(JSON.parse(payload.toString()))));
      const command = store.telemetry.fulfillmentCommand(actor, order.orderId, type, randomUUID(), 'operator retry');
      const body = await packet;
      assert.deepEqual(body, { v: 1, type, id: command.id, expiresAt: command.expiresAt, orderId: order.orderId, reason: 'operator retry' });
      const stage = type === 'retry-upload' ? 'upload' : 'print';
      await client.publishAsync(`${prefix}/events`, JSON.stringify({ v: 1, id: randomUUID(), type: 'fulfillment', orderId: order.orderId, operationId: command.id, stage, status: outcome, sequence: 0, occurredAt: Date.now(), message: `Simulated ${stage} ${outcome}; no physical operation claimed.` }), { qos: 1 });
      await client.publishAsync(`${prefix}/events`, JSON.stringify({ v: 1, id: randomUUID(), type: 'result', commandId: command.id, outcome, message: `Simulated ${outcome}` }), { qos: 1 });
    };
    await run('retry-upload', 'succeeded');
    await run('reprint', 'failed');
    const stages = store.workflows.summary(workspace.id, order.orderId).stages;
    assert.deepEqual(stages.map(stage => [stage.stage, stage.status]), [['upload', 'succeeded'], ['print', 'failed']]);
  } finally {
    await client.endAsync(true); await runtime.close(); await new Promise<void>(resolve => server.close(() => resolve())); store.close();
  }
});
