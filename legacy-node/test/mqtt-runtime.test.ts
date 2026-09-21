import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { execFileSync } from 'node:child_process';
import { once } from 'node:events';
import { randomUUID } from 'node:crypto';
import type { AddressInfo } from 'node:net';
import { connect, connectAsync, type IClientOptions, type MqttClient, type IPublishPacket } from 'mqtt';
import WebSocket from 'ws';
import { PlatformStore } from '../src/store.js';
import { createApp } from '../src/app.js';

async function until(check: () => boolean): Promise<void> {
  const deadline = Date.now() + 3000;
  while (!check()) { if (Date.now() > deadline) throw new Error('State did not converge'); await new Promise(r => setTimeout(r, 10)); }
}

async function rejectedConnect(url: string, options: IClientOptions): Promise<void> {
  const client = connect(url, options);
  let connected = false;
  let closed = false;
  client.on('close', () => { closed = true; });
  client.on('error', () => {});
  client.on('connect', () => { connected = true; });
  try { await until(() => closed); assert.equal(connected, false); }
  finally { await client.endAsync(true); }
}

test('real MQTT over WS authenticates devices, enforces ACL and executes diagnostics with scoped live snapshots', { timeout: 15000 }, async () => {
  const module = await import('../src/devices/runtime.js').catch(() => null);
  assert.ok(module?.attachRuntime, 'MQTT runtime must be implemented');
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Studio');
  const actor = store.createUser({ email: 'a@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Lobby' });
  const device = store.devices.register(actor, { name: 'Booth', serial: 'RT-1', model: 'Mini', locationId: location.id });
  const secret = store.devices.issueCredential(actor, device.id);
  const otherWs = store.createWorkspace('Other');
  const other = store.createUser({ email: 'b@example.com', passwordHash: 'test', workspaceId: otherWs.id, role: 'admin' });
  const otherSession = store.createSession(other.id);
  const server = createApp({ store }).listen(0, '127.0.0.1');
  await once(server, 'listening');
  const base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  const wsBase = base.replace('http:', 'ws:');
  const runtime = await module.attachRuntime(server, store, { tickMs: 20 });
  const clients: MqttClient[] = [];
  const sockets: WebSocket[] = [];
  try {
    const session = store.createSession(actor.id);
    const live = new WebSocket(`${wsBase}/live?device=${device.id}`, { origin: base, headers: { Cookie: `frame_session=${session.token}` } });
    sockets.push(live);
    const snapshots: any[] = [];
    live.on('message', data => snapshots.push(JSON.parse(data.toString())));
    await once(live, 'open');
    await until(() => snapshots.length > 0);
    assert.equal(snapshots[0].device.id, device.id);
    assert.equal(snapshots[0].device.connectionState, 'not-connected');
    const denied = async (url: string, cookie?: string, origin = base) => {
      const socket = new WebSocket(url, { origin, headers: cookie ? { Cookie: `frame_session=${cookie}` } : {} });
      socket.on('error', () => {});
      const [, response] = await once(socket, 'unexpected-response');
      assert.equal(response.statusCode, !cookie ? 401 : origin !== base ? 403 : 404);
      socket.terminate();
      assert.ok(response);
    };
    await denied(`${wsBase}/live?device=${device.id}`);
    await denied(`${wsBase}/live?device=${device.id}`, otherSession.token);
    await denied(`${wsBase}/live?device=${device.id}`, session.token, 'https://evil.example');
    const options = { username: device.id, password: secret, clientId: device.id, reconnectPeriod: 0, connectTimeout: 1000, keepalive: 10, protocolVersion: 4 as const };
    await assert.rejects(connectAsync(`${wsBase}/mqtt`, { ...options, password: 'invalid' }));
    const client = await connectAsync(`${wsBase}/mqtt`, options); clients.push(client);
    const prefix = `v1/${workspace.id}/devices/${device.id}`;
    const heartbeat = { v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: 'sim-1', config: '1' };
    await client.publishAsync(`${prefix}/events`, JSON.stringify(heartbeat), { qos: 1 });
    await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'online');
    const seen = store.devices.get(workspace.id, device.id)?.lastSeenAt;
    await client.publishAsync(`${prefix}/events`, JSON.stringify(heartbeat), { qos: 1 });
    assert.equal(store.devices.get(workspace.id, device.id)?.lastSeenAt, seen);
    await until(() => snapshots.some(s => s.device.connectionState === 'online'));
    await client.subscribeAsync(`${prefix}/commands`, { qos: 1 });
    const delivered = new Promise<[string, Buffer, IPublishPacket]>(resolve => client.once('message', (...args) => resolve(args)));
    const body = new URLSearchParams({ _csrf: session.csrf, requestKey: randomUUID() });
    const response = await fetch(`${base}/devices/${device.id}/commands`, { method: 'POST', redirect: 'manual', headers: { Cookie: `frame_session=${session.token}`, Origin: base }, body });
    assert.equal(response.status, 303);
    const [, payload, packet] = await delivered;
    const command = JSON.parse(payload.toString());
    assert.equal(command.type, 'diagnostic'); assert.equal(packet.retain, false);
    assert.equal(store.telemetry.commands(workspace.id, device.id)[0].status, 'pending');
    await client.publishAsync(`${prefix}/events`, JSON.stringify({ v: 1, id: randomUUID(), type: 'ack', commandId: command.id }), { qos: 1 });
    assert.equal(store.telemetry.commands(workspace.id, device.id)[0].status, 'acknowledged');
    await client.publishAsync(`${prefix}/events`, JSON.stringify({ v: 1, id: randomUUID(), type: 'result', commandId: command.id, outcome: 'succeeded', message: 'Ready' }), { qos: 1 });
    assert.equal(store.telemetry.commands(workspace.id, device.id)[0].status, 'succeeded');
    const forbidden = await client.subscribeAsync('v1/#', { qos: 1 }).catch(() => []);
    assert.ok(!forbidden.length || forbidden[0].qos === 128);
    const viewer = store.createUser({ email: 'v@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'viewer' });
    const viewerSession = store.createSession(viewer.id);
    for (const [cookie, csrf, status] of [[session.token, '', 403], [viewerSession.token, viewerSession.csrf, 403], [otherSession.token, otherSession.csrf, 404]] as const) {
      const deniedCommand = await fetch(`${base}/devices/${device.id}/commands`, { method: 'POST', redirect: 'manual', headers: { Cookie: `frame_session=${cookie}`, Origin: base }, body: new URLSearchParams({ _csrf: csrf, requestKey: randomUUID() }) });
      assert.equal(deniedCommand.status, status);
    }
    const rotatedClose = new Promise<void>(resolve => client.once('close', resolve));
    const rotated = store.devices.issueCredential(actor, device.id); await rotatedClose;
    await assert.rejects(connectAsync(`${wsBase}/mqtt`, options));
    const replacement = await connectAsync(`${wsBase}/mqtt`, { ...options, password: rotated }); clients.push(replacement);
    const closed = new Promise<void>(resolve => replacement.once('close', resolve));
    store.devices.revokeCredential(actor, device.id);
    await closed;
    await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'offline');
    const liveClosed = once(live, 'close'); store.revokeSession(session.token); await liveClosed;
  } finally {
    for (const socket of sockets) socket.terminate();
    for (const client of clients) await client.endAsync(true);
    await runtime.close();
    await new Promise<void>(resolve => server.close(() => resolve()));
    store.close();
  }
});


test('simulator reports failure, duplicate events, timeout and reconnect against the real broker', { timeout: 15000 }, async () => {
  const module = await import('./fixtures/simulator.js').catch(() => null);
  assert.ok(module?.startSimulator, 'credential-driven simulator must exist');
  const { attachRuntime } = await import('../src/devices/runtime.js');
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('Simulator');
  const actor = store.createUser({ email: 'sim@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Lab' });
  const device = store.devices.register(actor, { name: 'Simulator', serial: 'SIM-1', model: 'Mini', locationId: location.id });
  const secret = store.devices.issueCredential(actor, device.id);
  const server = createApp({ store }).listen(0, '127.0.0.1'); await once(server, 'listening');
  const runtime = await attachRuntime(server, store, { tickMs: 20 });
  const dir = await mkdtemp(join(tmpdir(), 'frame-simulator-'));
  let simulator: Awaited<ReturnType<typeof module.startSimulator>> | undefined;
  try {
    const url = `ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`;
    for (const mode of ['success', 'failure', 'timeout', 'duplicate'] as const) {
      simulator = await module.startSimulator({ url, deviceId: device.id, workspaceId: workspace.id, credential: secret, mode, stateFile: ':memory:' });
      await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'online');
      const command = store.telemetry.command(actor, device.id, randomUUID());
      if (mode === 'timeout') {
        await until(() => store.telemetry.commands(workspace.id, device.id)[0].status === 'acknowledged');
        store.telemetry.sweep(command.expiresAt + 1);
        assert.equal(store.telemetry.commands(workspace.id, device.id)[0].status, 'timed-out');
      } else {
        await until(() => store.telemetry.commands(workspace.id, device.id)[0].status === (mode === 'failure' ? 'failed' : 'succeeded'));
      }
      if (mode === 'duplicate') {
        simulator.disconnect();
        await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'offline');
        await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'online');
      }
      await simulator.close(); simulator = undefined;
      await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'offline');
    }
    const stateFile = join(dir, 'simulator.sqlite');
    const common = { url, deviceId: device.id, workspaceId: workspace.id, credential: secret, stateFile };
    simulator = await module.startSimulator({ ...common, mode: 'timeout' });
    await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'online');
    const requestKey = randomUUID();
    const cached = store.telemetry.command(actor, device.id, requestKey);
    await until(() => store.telemetry.commands(workspace.id, device.id)[0].status === 'acknowledged');
    await simulator.close();
    await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'offline');
    // A restarted simulator configured for success must reuse the previously cached timeout receipt.
    simulator = await module.startSimulator({ ...common, mode: 'success' });
    await until(() => store.devices.get(workspace.id, device.id)?.connectionState === 'online');
    store.telemetry.command(actor, device.id, requestKey);
    await new Promise(resolve => setTimeout(resolve, 100));
    assert.equal(store.telemetry.commands(workspace.id, device.id)[0].id, cached.id);
    assert.equal(store.telemetry.commands(workspace.id, device.id)[0].status, 'acknowledged');
    store.telemetry.sweep(cached.expiresAt + 1);
    assert.equal(store.telemetry.commands(workspace.id, device.id)[0].status, 'timed-out');
  } finally {
    await simulator?.close(); await runtime.close();
    await new Promise<void>(resolve => server.close(() => resolve())); store.close();
    await rm(dir, { recursive: true, force: true });
  }
});


test('broker rejects foreign topics, retained events, invalid versions and oversized MQTT packets', { timeout: 15000 }, async () => {
  const { attachRuntime } = await import('../src/devices/runtime.js');
  const store = new PlatformStore(':memory:');
  const workspace = store.createWorkspace('ACL');
  const actor = store.createUser({ email: 'acl@example.com', passwordHash: 'test', workspaceId: workspace.id, role: 'admin' });
  const location = store.devices.addLocation(actor, { name: 'Lab' });
  const device = store.devices.register(actor, { name: 'ACL', serial: 'ACL-1', model: 'Mini', locationId: location.id });
  const secret = store.devices.issueCredential(actor, device.id);
  const server = createApp({ store }).listen(0, '127.0.0.1'); await once(server, 'listening');
  const runtime = await attachRuntime(server, store, { tickMs: 20 });
  const clients: MqttClient[] = [];
  try {
    const url = `ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`;
    const options = { username: device.id, password: secret, clientId: device.id, reconnectPeriod: 0, connectTimeout: 1000, keepalive: 10, protocolVersion: 4 as const };
    await rejectedConnect(url, { ...options, clean: false });
    await rejectedConnect(url, { ...options, will: { topic: 'v1/foreign/events', payload: Buffer.from('{}'), qos: 1, retain: true } });
    const event = { v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: 'healthy', firmware: 'sim', config: '1' };
    const topic = `v1/${workspace.id}/devices/${device.id}/events`;
    for (const attempt of [
      { topic: 'v1/foreign/events', payload: JSON.stringify(event), retain: false },
      { topic, payload: JSON.stringify(event), retain: true },
      { topic, payload: JSON.stringify({ ...event, v: 2 }), retain: false },
      { topic, payload: JSON.stringify({ ...event, health: 'untrusted' }), retain: false },
      { topic, payload: 'x'.repeat(9000), retain: false },
    ]) {
      const client = await connectAsync(url, options); clients.push(client);
      client.on('error', () => {});
      const closed = new Promise<void>(resolve => client.once('close', resolve));
      client.publish(attempt.topic, attempt.payload, { qos: 1, retain: attempt.retain }, () => {});
      await closed;
      assert.equal(store.devices.get(workspace.id, device.id)?.lastSeenAt, null);
    }
  } finally {
    for (const client of clients) await client.endAsync(true);
    await runtime.close(); await new Promise<void>(resolve => server.close(() => resolve())); store.close();
  }
});


test('malformed upgrade addresses receive 400 without crashing the server', () => {
  const script = `
    import { createServer } from 'node:http';
    import { connect } from 'node:net';
    import { once } from 'node:events';
    import assert from 'node:assert/strict';
    import { PlatformStore } from './legacy-node/src/store.ts';
    import { attachRuntime } from './legacy-node/src/devices/runtime.ts';
    const store = new PlatformStore(':memory:');
    const server = createServer(); const runtime = await attachRuntime(server, store);
    server.listen(0, '127.0.0.1'); await once(server, 'listening');
    const socket = connect(server.address().port, '127.0.0.1');
    await once(socket, 'connect');
    socket.write(['GET //[ HTTP/1.1','Host: localhost','Connection: Upgrade','Upgrade: websocket','Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==','Sec-WebSocket-Version: 13','',''].join(String.fromCharCode(13,10)));
    const [data] = await once(socket, 'data'); assert.match(data.toString(), /400/);
    socket.destroy(); await runtime.close(); await new Promise(resolve => server.close(resolve)); store.close();
  `;
  assert.doesNotThrow(() => execFileSync(process.execPath, ['--import', 'tsx', '--input-type=module', '-e', script], { cwd: process.cwd(), timeout: 5000, stdio: 'pipe' }));
});

test('connection resets after rejected raw upgrades cannot terminate the runtime process', () => {
  // Use a child process so an unhandled raw Socket error is observed as a process crash.
  // Inject ECONNRESET on the real server socket after rejection, before it finishes closing.
  const script = `
    import { createServer } from 'node:http';
    import { connect } from 'node:net';
    import { once } from 'node:events';
    import assert from 'node:assert/strict';
        import { PlatformStore } from './legacy-node/src/store.ts';
        import { attachRuntime } from './legacy-node/src/devices/runtime.ts';
    const store = new PlatformStore(':memory:');
    const server = createServer((_req, res) => res.end('still alive'));
    const runtime = await attachRuntime(server, store);
    let rejected = 0;
    server.on('upgrade', (_req, socket) => {
      assert.equal(socket.writableEnded, true, 'runtime rejected the upgrade before ownership transfer');
      rejected++;
      socket.destroy(Object.assign(new Error('read ECONNRESET'), { code: 'ECONNRESET' }));
    });
    server.listen(0, '127.0.0.1'); await once(server, 'listening');
    const port = server.address().port;
    for (const [path, origin] of [['//[','http://localhost'], ['/events','http://localhost'], ['/events','https://wrong.example'], ['/unknown','http://localhost']]) {
      const socket = connect(port, '127.0.0.1'); socket.on('error', () => {});
      const closed = new Promise(resolve => socket.once('close', resolve));
      await once(socket, 'connect');
      socket.write(['GET '+path+' HTTP/1.1','Host: localhost','Origin: '+origin,'Connection: Upgrade','Upgrade: websocket','Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==','Sec-WebSocket-Version: 13','',''].join(String.fromCharCode(13,10)));
      socket.resume(); await closed;
    }
    assert.equal(rejected, 4);
    assert.equal(await (await fetch('http://127.0.0.1:'+port)).text(), 'still alive');
    assert.equal(runtime.health(), 'healthy');
    await runtime.close(); await new Promise(resolve => server.close(resolve)); store.close();
  `;
  assert.doesNotThrow(() => execFileSync(process.execPath, ['--import', 'tsx', '--input-type=module', '-e', script], { cwd: process.cwd(), timeout: 5000, stdio: 'pipe' }));
});

test('rejected raw MQTT CONNECT closes server-side instead of consuming a socket slot', async () => {
  const { attachRuntime } = await import('../src/devices/runtime.js');
  const store = new PlatformStore(':memory:');
  const server = createApp({ store }).listen(0, '127.0.0.1'); await once(server, 'listening');
  const runtime = await attachRuntime(server, store);
  const ws = new WebSocket(`ws://127.0.0.1:${(server.address() as AddressInfo).port}/mqtt`);
  ws.on('error', () => {});
  try {
    await once(ws, 'open');
    const body = Buffer.from('00044d5154540400000a0003626164', 'hex');
    ws.send(Buffer.concat([Buffer.from([0x10, body.length]), body]));
    await until(() => ws.readyState === WebSocket.CLOSED);
  } finally { ws.terminate(); await runtime.close(); await new Promise<void>(resolve => server.close(() => resolve())); store.close(); }
});
