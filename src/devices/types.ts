import type { BoothName } from '../types.js';

export interface Location { id: string; workspaceId: string; name: string; address: string; latitude: number | null; longitude: number | null; operatingStatus: 'active' | 'maintenance' | 'inactive'; }
export interface LocationSummary extends Location { total: number; online: number; offline: number; attention: number; unknown: number; }
export type DeviceComponents = Partial<{printer:'healthy'|'fault'|'unknown';camera:'healthy'|'fault'|'unknown';upload:'healthy'|'fault'|'unknown';paper:'ready'|'empty'|'unknown'}>;
export interface Device {
  id: string;
  workspaceId: string;
  name: string;
  serial: string;
  model: BoothName;
  locationId: string;
  locationName: string;
  firmwareVersion: string | null;
  configVersion: string | null;
  lastSeenAt: number | null;
  connectionState: 'not-connected' | 'online' | 'offline' | 'stale';
  availability: 'unknown' | 'available' | 'busy' | 'maintenance';
  health: 'unknown' | 'healthy' | 'warning' | 'fault';
  credentialStatus: 'not-issued' | 'active' | 'revoked';
  credentialVersion: number;
  lifecycleState: 'legacy' | 'delivered' | 'active' | 'disabled';
  ownershipStartedAt: number;
  capabilities: DeviceCapability[];
  configCapabilities: ('config-apply'|'config-rollback')[];
  components: DeviceComponents;
  componentsSeenAt: number | null;
  observationSource: 'device' | 'simulation';
}

export type DeviceCapability = 'retry-upload' | 'reprint';

export class RegistryError extends Error {
  constructor(public readonly status: number, message: string) { super(message); }
}
