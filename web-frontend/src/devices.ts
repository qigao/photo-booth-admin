export type LegacyDevice = {
  id: string
  name: string
  serial: string
  model: string
  locationId: string
  locationName: string
  status: string
  credentialStatus: 'not-issued' | 'active' | 'revoked'
  lastSeen?: string
  lifecycleState: string
}

export type DeviceFilters = {
  q: string
  locationId: string
  credentialStatus: string
}

type RecordValue = Record<string, unknown>

function isRecord(value: unknown): value is RecordValue {
  return typeof value === 'object' && value !== null
}

function text(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

function credentialStatus(value: RecordValue): LegacyDevice['credentialStatus'] {
  const raw = text(value.credentialStatus || value.credential_status || value.mqtt_sync_status || (isRecord(value.mqtt) ? value.mqtt.sync_status : ''))
  if (raw === 'revoked' || raw === 'disabled') return 'revoked'
  if (raw === 'active' || raw === 'synced' || (isRecord(value.mqtt) && value.mqtt.enabled === true)) return 'active'
  return 'not-issued'
}

function normalizeDevice(value: unknown): LegacyDevice | null {
  if (!isRecord(value)) return null
  const id = text(value.id)
  const name = text(value.name)
  if (!id || !name) return null
  const locationName = text(value.locationName || value.location_name || value.location)
  const status = text(value.status || value.readiness || value.lifecycleState) || 'unknown'
  const lastSeen = text(value.lastSeen || value.last_seen)
  return {
    id,
    name,
    serial: text(value.serial) || id,
    model: text(value.model || value.type) || 'booth',
    locationId: text(value.locationId || value.location_id),
    locationName,
    status,
    credentialStatus: credentialStatus(value),
    ...(lastSeen ? { lastSeen } : {}),
    lifecycleState: text(value.lifecycleState || value.lifecycle_state) || (status === 'inactive' ? 'disabled' : 'active'),
  }
}

export function normalizeLegacyDevicesResponse(payload: unknown): LegacyDevice[] {
  if (!isRecord(payload)) return []
  const values = Array.isArray(payload.devices) ? payload.devices : Array.isArray(payload.stations) ? payload.stations : []
  return values.flatMap(value => {
    const device = normalizeDevice(value)
    return device ? [device] : []
  })
}

export function filterLegacyDevices(devices: LegacyDevice[], filters: DeviceFilters): LegacyDevice[] {
  const query = filters.q.trim().toLocaleLowerCase()
  return devices.filter(device => {
    const searchable = [device.name, device.serial, device.model, device.locationName].join(' ').toLocaleLowerCase()
    return (!query || searchable.includes(query)) &&
      (!filters.locationId || device.locationId === filters.locationId) &&
      (!filters.credentialStatus || device.credentialStatus === filters.credentialStatus)
  })
}

export function deviceStatus(device: LegacyDevice): { label: string; tone: 'online' | 'offline' | 'attention' | 'unknown' } {
  switch (device.status.toLocaleLowerCase()) {
    case 'online':
    case 'ready':
    case 'available':
      return { label: 'Online', tone: 'online' }
    case 'offline':
    case 'inactive':
      return { label: 'Offline', tone: 'offline' }
    case 'fault':
    case 'error':
    case 'blocked':
      return { label: 'Needs attention', tone: 'attention' }
    default:
      return { label: 'Unknown', tone: 'unknown' }
  }
}
