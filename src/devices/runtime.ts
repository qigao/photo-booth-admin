import type { PrintEnvelope } from '../print-jobs.js';
import { eventSnapshot } from '../event-center.js';
import { validatePublicOrigin } from '../deployment.js';
import { EventEmitter } from 'node:events';
import type { SimulationService } from './simulation.js';
import type { Server, IncomingMessage } from 'node:http';
import { randomUUID } from 'node:crypto';
import { Transform, Duplex } from 'node:stream';
import { Aedes, type Client } from 'aedes';
import { WebSocketServer, WebSocket, createWebSocketStream } from 'ws';
import type { PlatformStore } from '../store.js';
import type { Device } from './types.js';
import { parseEvent, type Command } from './telemetry.js';

const prefix = (device: Device) => `v1/${device.workspaceId}/devices/${device.id}`;
const paymentTopic = 'v1/internal/payment/events';
const sessionToken = (req: IncomingMessage) => (req.headers.cookie ?? '').split(';').map(v => v.trim()).find(v => v.startsWith('frame_session='))?.slice(14) ?? '';

// Bound a complete MQTT packet even when its bytes span many WebSocket messages.
class PacketLimit extends Transform {
  private state = 0;
  private length = 0;
  private multiplier = 1;
  private remaining = 0;
  override _transform(chunk: Buffer, _encoding: BufferEncoding, done: (error?: Error | null, data?: Buffer) => void): void {
    for (const byte of chunk) {
      if (this.state === 0) { this.state = 1; this.length = 0; this.multiplier = 1; }
      else if (this.state === 1) {
        this.length += (byte & 127) * this.multiplier;
        if (this.length > 8192 || this.multiplier > 128 ** 3) { done(new Error('MQTT packet too large')); return; }
        if (byte & 128) this.multiplier *= 128;
        else { this.remaining = this.length; this.state = this.remaining ? 2 : 0; }
      } else if (--this.remaining === 0) this.state = 0;
    }
    done(null, chunk);
  }
}

export async function attachRuntime(server: Server, store: PlatformStore, options: { publicOrigin?: string; tickMs?: number; simulation?: SimulationService } = {}) {
  validatePublicOrigin(options.publicOrigin);
  const broker = await Aedes.createBroker({ connectTimeout: 5000, drainTimeout: 1000, queueLimit: 10, maxClientsIdLength: 64 });
  const mqtt = new WebSocketServer({ noServer: true, maxPayload: 8192, perMessageDeflate: false });
  const live = new WebSocketServer({ noServer: true, maxPayload: 1024, perMessageDeflate: false });
  const identities = new WeakMap<Client, Device>();
  const simulationIds = new WeakMap<Client, string>();
  const active = new Map<string, Client>();
  const browsers = new Map<WebSocket, { token: string; deviceId: string; workspaceId: string; signature?: string; sentAt?: number }>();
  let stopping = false;
  let brokerHealthy = true;
  // A persisted healthy row may belong to a process that crashed moments ago.
  // Each broker starts a fresh observation epoch, regardless of the last tick.
  store.operations.observeRuntime(false);
  store.operations.observeRuntime(true);
  const brokerFailed=()=>{brokerHealthy=false;store.operations.observeRuntime(false);};
  // Aedes implements EventEmitter; its overloads omit the generic error event.
  EventEmitter.prototype.on.call(broker, 'error', brokerFailed);
  mqtt.on('error',brokerFailed);
  const current = (client: Client): Device | null => {
    const identity = identities.get(client);
    if (!identity) return null;
    const device = store.devices.get(identity.workspaceId, identity.id);
    const leaseId = simulationIds.get(client);
    if (leaseId) return device && options.simulation?.authorized(device.id, leaseId) ? device : null;
    return device?.credentialStatus === 'active' && device.credentialVersion === identity.credentialVersion ? device : null;
  };
  store.configuration.setSimulationAuthorizer(deviceId=>{const client=active.get(deviceId);return !!client && simulationIds.has(client) && !!current(client);});
  broker.preConnect = (client, packet, done) => {
    let valid = packet.clean === true && packet.clientId === packet.username && typeof packet.keepalive === 'number' && packet.keepalive > 0 && packet.keepalive <= 30;
    if (packet.will) {
      try {
        const event = parseEvent(JSON.parse(packet.will.payload.toString()));
        const device = (store.devices.authenticate(packet.username ?? '', packet.password?.toString() ?? '') ?? options.simulation?.authenticate(packet.username ?? '', packet.password?.toString() ?? '')?.device);
        valid &&= !!device && packet.will.topic === `${prefix(device)}/events` && !packet.will.retain && event.type === 'offline';
      } catch { valid = false; }
    }
    done(valid ? null : new Error('CONNECT denied'), valid);
  };
  broker.authenticate = (client, username, password, done) => {
    const allowed = store.consumeLimit(`mqtt-auth:${username ?? ''}`, 30, 60_000);
    const simulated = allowed ? options.simulation?.authenticate(username ?? '', password?.toString() ?? '') : null;
    const device = allowed ? (simulated?.device ?? store.devices.authenticate(username ?? '', password?.toString() ?? '')) : null;
    if (simulated) simulationIds.set(client, simulated.leaseId);
    if (device && client.id === device.id) identities.set(client, device);
    done(null, !!device && client.id === device.id);
  };
  broker.authorizePublish = (client, packet, done) => {
    // Internal broker publications include LWT. Connectivity is recorded from the
    // authenticated disconnect lifecycle below, never from an unscoped LWT payload.
    if (!client) { done(); return; }
    const device = current(client);
    if (!device || active.get(device.id) !== client || packet.topic !== `${prefix(device)}/events` || packet.retain || packet.qos > 1 || packet.payload.length > 4096) { done(new Error('Publish denied')); return; }
    try {
      if (!store.consumeLimit(`mqtt-events:${device.id}`, 120, 60_000)) throw new Error('Event rate exceeded');
      const value = parseEvent(JSON.parse(packet.payload.toString()));
      // The legacy CLI identifies itself with reserved sim-* firmware. Keep its
      // data out of device-reported analytics even when it uses a provisioned credential.
      const simulated = simulationIds.has(client) || store.analytics.isDemo(device.id) || (value.type === 'heartbeat' ? value.firmware.startsWith('sim-') : device.firmwareVersion?.startsWith('sim-'));
      if(!brokerHealthy){brokerHealthy=true;store.operations.observeRuntime(true);}
      const applied = store.telemetry.ingest(device, value, Date.now(), simulated ? 'simulation' : 'device');
      store.telemetry.received(device, value, applied);
      done();
    } catch { done(new Error('Invalid device event')); }
  };
  broker.authorizeSubscribe = (client, subscription, done) => {
    const device = current(client);
    done(null, device && subscription.topic === `${prefix(device)}/commands` && subscription.qos <= 1 ? subscription : null);
  };
  const configurationSource=(client:Client,device:Device):'device'|'simulation'=>simulationIds.has(client)||store.analytics.isDemo(device.id)||device.firmwareVersion?.startsWith('sim-')?'simulation':'device';
  broker.authorizeForward = (client, packet) => {
    const device = current(client);
    if (!device || packet.topic !== `${prefix(device)}/commands` || packet.retain) return null;
    try {
      const value = JSON.parse(packet.payload.toString()) as { expiresAt?: number; id?: string; type?: unknown; orderId?: unknown; reason?: unknown };
      if (typeof value.expiresAt !== 'number' || value.expiresAt <= Date.now()) return null;
      if(value.type==='print.execute'||value.type==='print.query'){
        const input=JSON.parse(packet.payload.toString()) as PrintEnvelope;
        if(Object.keys(input).some(k=>!['v','type','id','jobId','orderId','copies','expiresAt','manifestPath'].includes(k))||!store.printJobs.forwarded(device,configurationSource(client,device),input))return null;
        return packet;
      }
      if(value.type==='configuration.apply') {
        const input=JSON.parse(packet.payload.toString()) as Record<string,unknown>;
        const expected=typeof input.deploymentId==='string'?store.configuration.command(device,configurationSource(client,device),input.deploymentId):null;
        if(!expected || JSON.stringify(input)!==JSON.stringify({v:1,id:expected.deploymentId,...expected}))return null;
        if(!store.configuration.forward(device,configurationSource(client,device),expected.deploymentId))return null;
        return packet;
      }
      const command=store.telemetry.commands(device.workspaceId,device.id).find(c=>c.id===value.id);
      if(!command || command.expiresAt!==value.expiresAt || value.type!==command.type || value.orderId!==(command.orderId ?? undefined) || value.reason!==(command.reason ?? undefined) || !['pending','acknowledged'].includes(command.status))return null;
      if(command.type==='reprint'&&command.orderId)store.printJobs.assertLegacyReprintSafe(command.workspaceId,command.orderId);
      const author=store.user(command.actorId);
      if(!author)return null;
      if(command.type==='diagnostic') { if(!store.can({...author,workspaceId:command.workspaceId},'device.diagnose',device.locationId))return null; }
      else {
        if(!command.orderId || !device.capabilities.includes(command.type))return null;
        const order=store.orders.get(command.workspaceId,command.orderId);
        if(order.deviceId!==device.id || order.locationId!==device.locationId || (order.source==='simulation')!==simulationIds.has(client) || !store.can({...author,workspaceId:command.workspaceId},'order.manage',order.locationId))return null;
      }
      store.telemetry.forwarded(device, command);
      return packet;
    } catch { return null; }
  };
  broker.on('client', client => {
    const device = identities.get(client);
    if (device) active.set(device.id, client);
  });
  broker.on('clientDisconnect', client => {
    const device = identities.get(client);
    if (!device || active.get(device.id) !== client) return;
    const registered=store.devices.get(device.workspaceId,device.id);
    const stillCurrent=registered?.credentialVersion===device.credentialVersion?registered:null;
    active.delete(device.id);
    // Revoked or transferred sessions cannot change the new owner's live state.
    if(stillCurrent) {
      try { store.telemetry.ingest(stillCurrent, { v: 1, id: randomUUID(), type: 'offline' }); }
      catch { console.error('Unable to persist disconnect; heartbeat freshness will expire.'); }
    }
  });
  // Expected malformed/unauthorized clients must not become unhandled errors or log secrets.
  broker.on('clientError', () => {});
  broker.on('connectionError', () => {});
  // Only publications created inside this broker can advance the durable queue.
  // Device ACLs permit their exact events/commands topics only.
  broker.on('publish', (packet, client) => {
    if (client || stopping || packet.topic !== paymentTopic || packet.retain || packet.qos !== 1) return;
    try {
      const event = JSON.parse(packet.payload.toString()) as Record<string, unknown>;
      if (event.v !== 1 || event.type !== 'payment.process' || typeof event.id !== 'string'
        || !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(event.id)
        || Object.keys(event).some(key => !['v', 'type', 'id'].includes(key))) return;
      store.customerPrint.processPayment(event.id);
    } catch {
      // Domain failures are terminal; transient storage failures remain queued.
      console.error('Queued payment processing unavailable; retrying on a later tick.');
    }
  });
  const publishPayments = () => {
    if (stopping || !brokerHealthy) return;
    try {
      for (const request of store.customerPrint.pendingPayments().slice(0, 100)) {
        broker.publish({ cmd: 'publish', dup: false, topic: paymentTopic, qos: 1, retain: false,
          payload: Buffer.from(JSON.stringify({ v: 1, type: 'payment.process', id: request.id })) }, () => {});
      }
    } catch {
      console.error('Payment queue unavailable; retrying on a later tick.');
    }
  };
  const dispatch = (command: Command) => {
    const client = active.get(command.deviceId);
    if (!client || !current(client) || command.expiresAt <= Date.now() || !['pending', 'acknowledged'].includes(command.status)) return;
    const device = current(client)!;
    if(command.type==='reprint'&&command.orderId){try{store.printJobs.assertLegacyReprintSafe(command.workspaceId,command.orderId);}catch{return;}}
    const author=store.user(command.actorId);
    if(!author)return;
    if(command.type==='diagnostic') { if(!store.can({...author,workspaceId:command.workspaceId},'device.diagnose',device.locationId))return; }
    else {
      if(!command.orderId || !device.capabilities.includes(command.type))return;
      let order;
      try { order=store.orders.get(command.workspaceId,command.orderId); } catch { return; }
      if(order.deviceId!==device.id || order.locationId!==device.locationId || (order.source==='simulation')!==simulationIds.has(client) || !store.can({...author,workspaceId:command.workspaceId},'order.manage',order.locationId))return;
    }
    const body: Record<string, unknown> = { v: 1, type: command.type, id: command.id, expiresAt: command.expiresAt };
    if(command.orderId) { body.orderId=command.orderId; body.reason=command.reason; }
    broker.publish({ cmd: 'publish', dup: false, topic: `${prefix(device)}/commands`, qos: 1, retain: false,
      payload: Buffer.from(JSON.stringify(body)) }, () => {});
  };
  const sendPending = (client: Client) => {
    const device = current(client);
    if (device) {
      for(const command of store.printJobs.commands(device,configurationSource(client,device)))broker.publish({cmd:'publish',dup:false,topic:`${prefix(device)}/commands`,qos:1,retain:false,payload:Buffer.from(JSON.stringify(command))},()=>{});
      for (const command of store.telemetry.commands(device.workspaceId, device.id)) dispatch(command);
      for(const deployment of store.configuration.pending(device,configurationSource(client,device))) {
        const command=store.configuration.command(device,configurationSource(client,device),deployment.id);
        if(command)broker.publish({cmd:'publish',dup:false,topic:`${prefix(device)}/commands`,qos:1,retain:false,payload:Buffer.from(JSON.stringify({v:1,id:command.deploymentId,...command}))},()=>{});
      }
    }
  };
  broker.on('subscribe', (_subscriptions, client) => sendPending(client));
  store.telemetry.on('command', dispatch);

  const sendSnapshot = (socket: WebSocket) => {
    const identity = browsers.get(socket);
    if (!identity || socket.readyState !== WebSocket.OPEN) return;
    const user = store.session(identity.token)?.user;
    if(!identity.deviceId){
      if(!user || user.mustChangePassword || user.workspaceId!==identity.workspaceId){socket.close(1008,'Session expired');return;}
      const event=eventSnapshot(store,user),{updatedAt:_updatedAt,financeLinks:_financeLinks,...content}=event;
      // Cutoff metadata advances with time; only business changes bypass the heartbeat.
      const signature=JSON.stringify(content),payload=JSON.stringify(event);
      if(socket.bufferedAmount>65536){socket.terminate();return;}
      if(identity.signature!==signature||Date.now()-(identity.sentAt??0)>15000){socket.send(payload);identity.signature=signature;identity.sentAt=Date.now();}
      return;
    }
    const device = user?.workspaceId === identity.workspaceId ? store.devices.get(user.workspaceId, identity.deviceId, store.scope(user,'device.read')) : null;
    if (!user || user.mustChangePassword || !device) { socket.close(1008, 'Session expired'); return; }
    const payload = JSON.stringify({ type: 'snapshot', device, commands: store.telemetry.commands(user.workspaceId, device.id).filter(command => command.type === 'diagnostic') });
    if (socket.bufferedAmount > 65536) { socket.terminate(); return; }
    socket.send(payload);
  };
  const snapshot=(socket:WebSocket)=>{try{sendSnapshot(socket);}catch{socket.close(1011,'Live data unavailable');}};
  const evaluateOperations = () => {
    try { store.operations.evaluate(); }
    catch { console.error('Operations evaluation failed; retrying on the next tick.'); }
    try { store.dealerHome.observe(); }
    catch { console.error('Dealer readiness observation failed; retrying on the next tick.'); }
  };
  const changed = (workspaceId: string) => {
    evaluateOperations();
    options.simulation?.reauthorize();
    for (const [socket, identity] of browsers) if (identity.workspaceId === workspaceId) snapshot(socket);
  };
  store.telemetry.on('change', changed);
  store.devices.on('change', changed);
  const membershipChanged=({workspaceId}:{workspaceId:string})=>{options.simulation?.reauthorize();changed(workspaceId);};
  store.memberships.on('change',membershipChanged);
  const credentialChanged = (deviceId: string) => {
    options.simulation?.invalidate(deviceId);
    const client = active.get(deviceId);
    if (client && !current(client)) { client.close(); if (simulationIds.has(client)) void options.simulation?.stopInternal(deviceId); }
  };
  store.devices.on('credential', credentialChanged);
  options.simulation?.on('credential', credentialChanged);
  const upgrade = (req: IncomingMessage, socket: import('node:stream').Duplex, head: Buffer) => {
    const reject = (status: number) => {
      // HTTP relinquishes the upgraded socket; rejected requests never reach ws's error handler.
      // A peer can reset while this rejection is being written or the socket is closing.
      socket.on('error', () => socket.destroy());
      socket.end(`HTTP/1.1 ${status} Rejected\r\nConnection: close\r\nContent-Length: 0\r\n\r\n`);
    };
    if (stopping) { reject(503); return; }
    let url: URL;
    try {
      if (!req.url?.startsWith('/') || req.url.startsWith('//')) throw new Error('Invalid target');
      url = new URL(req.url, 'http://localhost');
    } catch { reject(400); return; }
    if (url.pathname === '/mqtt') {
      if (mqtt.clients.size >= 1000 || !store.consumeLimit(`mqtt-upgrade:${req.socket.remoteAddress}`, 120, 60_000)) { reject(429); return; }
      mqtt.handleUpgrade(req, socket, head, ws => {
        const stream = createWebSocketStream(ws);
        const limit = new PacketLimit();
        // Duplex input is gated independently from broker output.
        const duplex = Duplex.from({ readable: stream.pipe(limit), writable: stream });
        const close = () => { ws.terminate(); limit.destroy(); duplex.destroy(); };
        ws.on('error', close); stream.on('error', close); limit.on('error', close); duplex.on('error', close);
        ws.on('close', () => { limit.destroy(); duplex.destroy(); });
        broker.handle(duplex, req);
      });
    } else if (url.pathname === '/live' || url.pathname === '/events') {
      const token = sessionToken(req);
      const user = store.session(token)?.user;
      const deviceId = url.pathname==='/events'?'':url.searchParams.get('device') ?? '';
      if (req.headers.origin !== (options.publicOrigin ?? `http://${req.headers.host}`)) { reject(403); return; }
      if (!user || user.mustChangePassword) { reject(401); return; }
      if (url.pathname==='/live' && !store.devices.get(user.workspaceId, deviceId, store.scope(user,'device.read'))) { reject(404); return; }
      if (live.clients.size >= 1000 || [...browsers.values()].filter(b => b.token === token).length >= 10) { reject(429); return; }
      live.handleUpgrade(req, socket, head, ws => {
        browsers.set(ws, { token, deviceId, workspaceId: user.workspaceId });
        ws.on('error', () => ws.terminate());
        ws.on('close', () => browsers.delete(ws));
        ws.on('message', () => ws.close(1008, 'Read only connection'));
        snapshot(ws);
      });
    } else reject(404);
  };
  server.on('upgrade', upgrade);
  store.telemetry.recover();
  store.analytics.beginObservation(Date.now());
  publishPayments();
  let ticks = 0;
  let healthTickAt=Date.now();
  const timer = setInterval(() => {
    healthTickAt=Date.now();
    try { store.operations.observeRuntime(brokerHealthy); }
    catch { console.error('Operations observation failed; freshness will expire until recovery.'); }
    evaluateOperations();
    store.analytics.observe(Date.now());
    store.telemetry.sweep();
    store.configuration.expire();
    publishPayments();
    ticks++;
    for (const [id, client] of active) { credentialChanged(id); if (ticks % 5 === 0) sendPending(client); }
    for (const [socket, identity] of browsers) {
      if(!identity.deviceId){snapshot(socket);continue;}
      const user=store.session(identity.token)?.user;
      if(!user || user.mustChangePassword || user.workspaceId!==identity.workspaceId || !store.devices.get(user.workspaceId,identity.deviceId,store.scope(user,'device.read')))socket.close(1008,'Session expired');
    }
  }, options.tickMs ?? 1000);
  timer.unref();
  return { health() {return brokerHealthy&&!stopping&&Date.now()-healthTickAt<=Math.max(5000,(options.tickMs??1000)*3)?'healthy' as const:'unavailable' as const;}, async close() {
    brokerHealthy=false;
    stopping = true; clearInterval(timer); server.off('upgrade', upgrade);
    try {
      try { store.operations.observeRuntime(false); }
      finally { await options.simulation?.close(); }
    } finally {
    options.simulation?.off('credential', credentialChanged);
    store.configuration.setSimulationAuthorizer(()=>false);
    store.memberships.off('change',membershipChanged);
    store.telemetry.off('change', changed); store.devices.off('change', changed); store.telemetry.off('command', dispatch); store.devices.off('credential', credentialChanged);
    for (const socket of live.clients) socket.terminate();
    for (const socket of mqtt.clients) socket.terminate();
    await new Promise<void>(resolve => broker.close(resolve));
    await Promise.all([new Promise<void>(resolve => mqtt.close(() => resolve())), new Promise<void>(resolve => live.close(() => resolve()))]);
    }
  } };
}
