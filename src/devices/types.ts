import type { BoothName } from '../types.js';

export interface Location { id: string; workspaceId: string; name: string; address: string; }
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
}

export class RegistryError extends Error {
  constructor(public readonly status: number, message: string) { super(message); }
}
