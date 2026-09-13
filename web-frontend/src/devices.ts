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

export type DeviceDetail = LegacyDevice & {
  operatorId: string
  group: string
  latitude: number | null
  longitude: number | null
  createdAt: string
  updatedAt: string
  mqtt: { enabled: boolean; syncStatus: string; lastError: string; lastSyncedAt: string } | null
}

export type DeviceManagementDialog = 'edit' | 'status' | 'restart' | 'delete'

export function deviceManagementDialogCopy(kind: Exclude<DeviceManagementDialog, 'edit'>): {
  title: string
  confirmLabel: string
  description: string
  danger: boolean
} {
  switch (kind) {
    case 'status':
      return { title: '刷新设备状态', confirmLabel: '发送状态检查', description: '向设备发送一次状态检查命令，设备在线时会返回最新运行状态。', danger: false }
    case 'restart':
      return { title: '重启设备应用', confirmLabel: '确认重启', description: '设备会短暂断开 MQTT 连接并重新启动应用。', danger: false }
    case 'delete':
      return { title: '删除设备', confirmLabel: '确认删除设备', description: '删除前会撤销 MQTT 凭据，设备将不能继续连接此运营账户。', danger: true }
  }
}

export function deviceCredentialDialogCopy(): { title: string; description: string; tokenLabel: string } {
  return {
    title: '设备 MQTT 凭据',
    description: '凭据只在本窗口临时显示，不会写入浏览器存储；关闭窗口后需要重新从后端获取。',
    tokenLabel: '显示 Token',
  }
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

export function normalizeDeviceDetail(value: unknown): DeviceDetail | null {
  const source = isRecord(value) && isRecord(value.station) ? value.station : value
  if (!isRecord(source)) return null
  const device = normalizeDevice(source)
  if (!device) return null
  const mqtt = isRecord(source.mqtt) ? {
    enabled: source.mqtt.enabled === true,
    syncStatus: text(source.mqtt.sync_status),
    lastError: text(source.mqtt.last_sync_error),
    lastSyncedAt: text(source.mqtt.last_synced_at),
  } : null
  return {
    ...device,
    operatorId: text(source.operator_id || source.tenant_id),
    group: text(source.group),
    latitude: typeof source.latitude === 'number' ? source.latitude : null,
    longitude: typeof source.longitude === 'number' ? source.longitude : null,
    createdAt: text(source.created_at),
    updatedAt: text(source.updated_at),
    mqtt,
  }
}

export function normalizeDeviceDetailResponse(payload: unknown, deviceId: string): DeviceDetail | null {
  if (!isRecord(payload)) return null
  const values = Array.isArray(payload.stations) ? payload.stations : Array.isArray(payload.devices) ? payload.devices : []
  const station = values.find(value => isRecord(value) && text(value.id) === deviceId)
  return normalizeDeviceDetail(station)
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
