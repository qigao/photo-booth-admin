import { SimulatorConfiguration } from './simulator-configuration.js';
import { SimulatorPrint } from './simulator-print.js';
import { connect } from 'mqtt';
import { randomUUID } from 'node:crypto';
import { DatabaseSync } from 'node:sqlite';
import { mkdirSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { root } from './paths.js';

type Mode = 'success' | 'failure' | 'timeout' | 'duplicate';
interface SimulatorOptions {
  url: string; deviceId: string; workspaceId: string; credential: string;
  transactionIntervalMs?: number; mode?: Mode; printMode?:Mode|'partial'; stateFile: string; signal?: AbortSignal;
}
export async function startSimulator(options: SimulatorOptions) {
  const url = new URL(options.url);
  if (!['ws:', 'wss:'].includes(url.protocol) || (url.protocol === 'ws:' && !['127.0.0.1', 'localhost', '[::1]'].includes(url.hostname))) throw new Error('Use WSS, or local loopback WS');
  if (!/^[a-f0-9]{64}$/.test(options.credential)) throw new Error('Provide a valid device credential');
  if (options.stateFile !== ':memory:') mkdirSync(dirname(options.stateFile), { recursive: true });
  const cache = new DatabaseSync(options.stateFile);
  cache.exec('CREATE TABLE IF NOT EXISTS receipts (device_id TEXT NOT NULL, command_id TEXT NOT NULL, ack TEXT NOT NULL, result TEXT, expires_at INTEGER NOT NULL, fulfillment_json TEXT NOT NULL DEFAULT \'[]\', PRIMARY KEY(device_id,command_id)) STRICT;');
  if (!cache.prepare("SELECT 1 FROM pragma_table_info('receipts') WHERE name='fulfillment_json'").get()) cache.exec("ALTER TABLE receipts ADD COLUMN fulfillment_json TEXT NOT NULL DEFAULT '[]'");
  cache.prepare('DELETE FROM receipts WHERE expires_at<?').run(Date.now() - 86_400_000);
  const configuration=new SimulatorConfiguration(cache,options.workspaceId,options.deviceId);
  const printer=new SimulatorPrint(cache);
  const topic = `v1/${options.workspaceId}/devices/${options.deviceId}`;
  const client = connect(options.url, {
      username: options.deviceId, clientId: options.deviceId, password: options.credential,
      protocolVersion: 4, clean: true, keepalive: 10, reconnectPeriod: 1000, connectTimeout: 5000,
      will: { topic: `${topic}/events`, payload: Buffer.from(JSON.stringify({ v: 1, id: randomUUID(), type: 'offline' })), qos: 1, retain: false },
    });
  client.on('error', () => {});
  try {
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => failed(), 5000);
      const cleanup = () => { clearTimeout(timer); client.off('connect', ready); client.off('error', failed); client.off('close', failed); options.signal?.removeEventListener('abort', failed); };
      const ready = () => { cleanup(); resolve(); };
      const failed = () => { cleanup(); reject(new Error('Simulator connection failed or cancelled')); };
      client.once('connect', ready); client.once('error', failed); client.once('close', failed);
      options.signal?.addEventListener('abort', failed, { once: true });
      if (options.signal?.aborted) failed();
    });
  } catch (error) { await client.endAsync(true); cache.close(); throw error; }
  const publish = (payload: string) => client.publish(`${topic}/events`, payload, { qos: 1, retain: false }, () => {});
  const heartbeat = () => {
    if (!client.connected) return;
    const payload = JSON.stringify({ v: 1, id: randomUUID(), type: 'heartbeat', availability: 'available', health: options.mode === 'failure' ? 'fault' : 'healthy', firmware: 'sim-1', config: configuration.version(), printProtocol:1, configCapabilities:['config-apply','config-rollback'], capabilities: ['retry-upload', 'reprint'], components: {printer:'healthy',camera:options.mode==='failure'?'fault':'healthy',paper:'ready',upload:'healthy'} });
    publish(payload);
    if (options.mode === 'duplicate') publish(payload);
  };
  client.on('message', (receivedTopic, payload) => {
    if (receivedTopic !== `${topic}/commands` || payload.length > 4096) return;
    let command: { v?: unknown; type?: unknown; id?: unknown; expiresAt?: unknown; orderId?: unknown; reason?: unknown };
    try { command = JSON.parse(payload.toString()); } catch { return; }
    if(command?.type==='print.execute'||command?.type==='print.query') {
      for(const receipt of printer.receive(command,options.printMode??options.mode)??[])publish(receipt);
      return;
    }
    if(command?.type==='configuration.apply') {
      const replies=configuration.receive(command,options.mode);
      for(const reply of replies??[])publish(reply);
      if(options.mode==='duplicate')for(const reply of replies??[])publish(reply);
      if(replies)heartbeat();
      return;
    }
    const retry = command.type === 'retry-upload' || command.type === 'reprint';
    const expected = retry ? ['v', 'type', 'id', 'expiresAt', 'orderId', 'reason'] : ['v', 'type', 'id', 'expiresAt'];
    if (!command || command.v !== 1 || (command.type !== 'diagnostic' && !retry) || typeof command.id !== 'string' || !/^[a-f0-9-]{36}$/i.test(command.id)
      || typeof command.expiresAt !== 'number' || !Number.isSafeInteger(command.expiresAt) || command.expiresAt <= Date.now() || command.expiresAt > Date.now() + 30_000
      || (retry && (typeof command.orderId !== 'string' || !/^[a-f0-9-]{36}$/i.test(command.orderId) || typeof command.reason !== 'string' || command.reason.length > 500))
      || Object.keys(command).some(key => !expected.includes(key))) return;
    let receipt = cache.prepare('SELECT ack,result,fulfillment_json AS fulfillmentJson FROM receipts WHERE device_id=? AND command_id=?').get(options.deviceId, command.id);
    if (!receipt) {
      const ack = JSON.stringify({ v: 1, id: randomUUID(), type: 'ack', commandId: command.id });
      const result = options.mode === 'timeout' ? null : JSON.stringify({ v: 1, id: randomUUID(), type: 'result', commandId: command.id,
        outcome: options.mode === 'failure' ? 'failed' : 'succeeded', message: retry ? `Simulated ${command.type} ${options.mode === 'failure' ? 'failed' : 'succeeded'}; no physical device operation was performed.` : (options.mode === 'failure' ? 'Simulated camera unavailable' : 'Simulator diagnostic passed (no hardware checked)') });
      const stage = command.type === 'retry-upload' ? 'upload' : 'print';
      const fulfillment = retry ? ['queued', 'running', ...(options.mode === 'timeout' ? [] : [options.mode === 'failure' ? 'failed' : 'succeeded'])].map((status, sequence) => JSON.stringify({ v: 1, id: randomUUID(), type: 'fulfillment', orderId: command.orderId, operationId: command.id, stage, status, sequence, ...(stage==='print' && (status==='succeeded'||status==='failed')?{printedCopies:status==='succeeded'?1:0,wastedCopies:status==='failed'?1:0}:{}), occurredAt: Date.now(), message: `Simulated ${stage} ${status}; no photos were uploaded and no physical printer was operated.` })) : [];
      // Persist before responding; redelivery after a process restart reuses the same receipts.
      cache.prepare('INSERT INTO receipts(device_id,command_id,ack,result,expires_at,fulfillment_json) VALUES (?,?,?,?,?,?)').run(options.deviceId, command.id, ack, result, command.expiresAt, JSON.stringify(fulfillment));
      receipt = { ack, result, fulfillmentJson: JSON.stringify(fulfillment) };
    }
    publish(String(receipt.ack));
    for (const fulfillment of JSON.parse(String(receipt.fulfillmentJson)) as string[]) publish(fulfillment);
    if (typeof receipt.result === 'string') {
      publish(receipt.result);
      if (options.mode === 'duplicate') publish(receipt.result);
    }
  });
  const ready = () => {
    client.subscribe(`${topic}/commands`, { qos: 1 }, error => { if (!error) heartbeat(); });
  };
  client.on('connect', ready);
  client.on('error', () => {});
  ready();
  const timer = setInterval(heartbeat, 10_000);
  let orderSequence=0;
  const transactions=options.transactionIntervalMs?setInterval(()=>{
    if(!client.connected)return;
    const transactionId=randomUUID(),amountMinor=1800+(orderSequence++%5)*500,now=Date.now();
    publish(JSON.stringify({v:1,id:randomUUID(),type:'order',orderId:randomUUID(),transactionId,amountMinor,currency:'CNY',paidAt:now,photoCount:0,photos:[]}));
    if(orderSequence%4===0)publish(JSON.stringify({v:1,id:randomUUID(),type:'refund',transactionId:randomUUID(),paymentTransactionId:transactionId,amountMinor:500,currency:'CNY',occurredAt:now}));
  },Math.max(1000,options.transactionIntervalMs)):undefined;
  let closed = false;
  return {
    disconnect() { client.stream.destroy(); },
    async close() {
      if (closed) return;
      closed = true; clearInterval(timer);clearInterval(transactions); await client.endAsync(true); cache.close();
    },
  };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const scenario = process.env.FRAME_SIM_MODE ?? 'success';
  if (!['success', 'failure', 'timeout', 'duplicate', 'offline', 'reconnect'].includes(scenario)) throw new Error('Invalid FRAME_SIM_MODE');
  const simulator = await startSimulator({
    url: process.env.FRAME_MQTT_URL ?? 'ws://127.0.0.1:3000/mqtt',
    deviceId: process.env.FRAME_DEVICE_ID ?? '', workspaceId: process.env.FRAME_WORKSPACE_ID ?? '',
    credential: process.env.FRAME_DEVICE_CREDENTIAL ?? '', stateFile: process.env.FRAME_SIM_STATE ?? join(root, 'data/simulator.sqlite'),
    mode: scenario === 'offline' || scenario === 'reconnect' ? 'success' : scenario as Mode,
  });
  console.log(`Device simulator running (${scenario}); no physical hardware is controlled.`);
  if (scenario === 'offline') setTimeout(() => void simulator.close(), 2000);
  if (scenario === 'reconnect') setTimeout(() => simulator.disconnect(), 2000);
  for (const signal of ['SIGINT', 'SIGTERM'] as const) process.once(signal, () => void simulator.close());
}
