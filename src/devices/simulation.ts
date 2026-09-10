import { createHash, randomBytes, randomUUID, timingSafeEqual } from 'node:crypto';
import { EventEmitter } from 'node:events';
import { startSimulator } from '../simulator.js';
import { join } from 'node:path';
import type { PlatformStore } from '../store.js';
import type { User } from '../types.js';
import { RegistryError } from './types.js';

type Lease = { actorId: string; controller: AbortController; id: string; workspaceId: string; hash: Buffer; expiresAt: number; timer: NodeJS.Timeout; client?: Awaited<ReturnType<typeof startSimulator>> };
export class SimulationService extends EventEmitter {
  private readonly leases = new Map<string, Lease>();
  private stopping = false;
  constructor(private readonly store: PlatformStore, private readonly url: () => string, private readonly ttlMs = 15 * 60_000,private readonly stateDirectory?:string) { super(); }
  status(deviceId: string) {
    const lease = this.leases.get(deviceId);
    return lease ? { running: true, expiresAt: lease.expiresAt } : { running: false, expiresAt: null };
  }
  authorized(deviceId: string, leaseId: string) {
    const lease = this.leases.get(deviceId);
    const device = lease && this.store.devices.get(lease.workspaceId, deviceId);
    return !!lease && lease.id === leaseId && lease.expiresAt > Date.now() && !!device && device.lifecycleState !== 'disabled' && device.credentialStatus !== 'active' && this.store.can({id:lease.actorId,workspaceId:lease.workspaceId} as User,'device.simulate',device.locationId);
  }
  authenticate(deviceId: string, password: string) {
    const lease = this.leases.get(deviceId);
    if (!lease || !this.authorized(deviceId, lease.id) || !/^[a-f0-9]{64}$/.test(password)) return null;
    const hash = createHash('sha256').update(password).digest();
    return timingSafeEqual(hash, lease.hash) ? { device: this.store.devices.get(lease.workspaceId, deviceId)!, leaseId: lease.id } : null;
  }
  private check(actor: User, deviceId: string) {

    const device = this.store.devices.get(actor.workspaceId, deviceId);
    if (!device) throw new RegistryError(404, 'Device not found');
    this.store.authorize(actor,'device.simulate',device.locationId);
    return device;
  }
  async start(actor: User, deviceId: string, mode: unknown, transactionIntervalMs?: number,printMode?:'success'|'partial'|'failure'|'timeout') {
    const device = this.check(actor, deviceId);
    if (this.stopping) throw new RegistryError(503, 'Simulation is shutting down');
    if (device.credentialStatus === 'active') throw new RegistryError(409, 'Use an unprovisioned test device for simulation. This device has a physical-device credential.');
    if (mode !== 'success' && mode !== 'failure') throw new RegistryError(422, 'Choose a simulation scenario');
    if (this.leases.has(deviceId)) throw new RegistryError(409, 'Simulation is already running');
    if (this.leases.size >= 20) throw new RegistryError(429, 'Simulation capacity reached');
    this.store.recordAudit(actor, 'device.simulation.start', deviceId, mode);
    const credential = randomBytes(32).toString('hex');
    const lease: Lease = { actorId: actor.id, controller: new AbortController(), id: randomUUID(), workspaceId: device.workspaceId, hash: createHash('sha256').update(credential).digest(), expiresAt: Date.now() + this.ttlMs,
      timer: setTimeout(() => { void this.stopInternal(deviceId); }, this.ttlMs) };
    lease.timer.unref(); this.leases.set(deviceId, lease);
    try {
      const client = await startSimulator({ url: this.url(), deviceId, workspaceId: device.workspaceId, credential, mode, transactionIntervalMs,printMode, stateFile: this.stateDirectory?join(this.stateDirectory,`${device.workspaceId}-${deviceId}.sqlite`):':memory:', signal: lease.controller.signal });
      if (this.leases.get(deviceId) !== lease) { await client.close(); throw new RegistryError(409, 'Simulation stopped while connecting'); }
      lease.client = client;
    } catch {
      if (this.leases.get(deviceId) === lease) await this.stopInternal(deviceId);
      throw new RegistryError(502, 'Simulator could not connect. Check the server and try again.');
    }
    return this.status(deviceId);
  }
  async stop(actor: User, deviceId: string) {
    this.check(actor, deviceId);
    this.store.recordAudit(actor, 'device.simulation.stop', deviceId, 'requested');
    await this.stopInternal(deviceId);
  }
  reauthorize() { for(const id of this.leases.keys())this.invalidate(id); }
  invalidate(deviceId: string) {
    const lease = this.leases.get(deviceId);
    if (lease && !this.authorized(deviceId, lease.id)) void this.stopInternal(deviceId);
  }
  async stopInternal(deviceId: string) {
    const lease = this.leases.get(deviceId);
    if (!lease) return;
    this.leases.delete(deviceId); lease.controller.abort(); clearTimeout(lease.timer); this.emit('credential', deviceId);
    await lease.client?.close();
    this.store.devices.emit('change', lease.workspaceId);
  }
  async close() { this.stopping = true; await Promise.all([...this.leases.keys()].map(id => this.stopInternal(id))); }
}
