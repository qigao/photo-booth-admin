import type { CommandOptions, Operation } from './StationMaintenance'

export type LegacyDevice = {
  id: string
  name: string
  serial: string
  model: string
  locationId: string
  locationName: string
  status: string
  credentialStatus: 'not-issued' | 'active' | 'revoked' | 'pending' | 'error'
  syncError?: string
  lastSeen?: string
  lifecycleState: string
  fieldQR?: string
  operatorId?: string
  latestOperation?: Operation
  commandOptions?: CommandOptions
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

export type DeviceRecord = {
  id: string
  eventId: string
  schema: string
  kind: string
  source: string
  category: string
  eventType: string
  status: string
  topic: string
  createdAt: string
  payload: Record<string, unknown>
}

export type DeviceDataPage = {
  station: LegacyDevice | null
  records: DeviceRecord[]
  total: number
  page: number
  pageSize: number
}

export const deviceDeleteDialogCopy = {
  title: '删除设备',
  confirmLabel: '确认删除设备',
  description: '删除前会撤销 MQTT 凭据，设备将断开与此运营账户的连接。',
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

function objectValue(value: unknown): Record<string, unknown> {
  if (isRecord(value)) return value
  if (typeof value === 'string') {
    try {
      const parsed: unknown = JSON.parse(value)
      return isRecord(parsed) ? parsed : {}
    } catch {
      return {}
    }
  }
  return {}
}

function positiveInteger(value: unknown, fallback: number): number {
  return typeof value === 'number' && Number.isInteger(value) && value > 0 ? value : fallback
}

export function normalizeDeviceDataResponse(value: unknown): DeviceDataPage {
  if (!isRecord(value)) return { station: null, records: [], total: 0, page: 1, pageSize: 25 }
  const station = normalizeDevice(value.station)
  const values = Array.isArray(value.records) ? value.records : []
  const records = values.flatMap(recordValue => {
    if (!isRecord(recordValue)) return []
    const id = text(recordValue.id)
    if (!id) return []
    return [{
      id,
      eventId: text(recordValue.event_id || recordValue.eventId),
      schema: text(recordValue.schema),
      kind: text(recordValue.kind),
      source: text(recordValue.source),
      category: text(recordValue.category),
      eventType: text(recordValue.event_type || recordValue.eventType),
      status: text(recordValue.status) || 'unknown',
      topic: text(recordValue.topic),
      createdAt: text(recordValue.created_at || recordValue.createdAt),
      payload: objectValue(recordValue.payload),
    }]
  })
  return {
    station,
    records,
    total: typeof value.total === 'number' && value.total >= 0 ? Math.trunc(value.total) : records.length,
    page: positiveInteger(value.page, 1),
    pageSize: positiveInteger(value.page_size || value.pageSize, 25),
  }
}

function credentialStatus(value: RecordValue): LegacyDevice['credentialStatus'] {
  const raw = text(value.credentialStatus || value.credential_status || value.mqtt_sync_status || (isRecord(value.mqtt) ? value.mqtt.sync_status : ''))
  if (raw === 'error') return 'error'
  if (raw === 'pending') return 'pending'
  if (raw === 'revoked' || raw === 'disabled') return 'revoked'
  if (raw === 'active' || raw === 'synced') return 'active'
  return 'not-issued'
}

export function normalizeDeviceMQTT(value: unknown): DeviceDetail['mqtt'] {
  if (!isRecord(value) || !isRecord(value.mqtt)) return null
  return {
    enabled: value.mqtt.enabled === true,
    syncStatus: text(value.mqtt.sync_status),
    lastError: text(value.mqtt.last_sync_error),
    lastSyncedAt: text(value.mqtt.last_synced_at),
  }
}

export function normalizeDeviceDetail(value: unknown): DeviceDetail | null {
  const source = isRecord(value) && isRecord(value.station) ? value.station : value
  if (!isRecord(source)) return null
  const device = normalizeDevice(source)
  if (!device) return null
  return {
    ...device,
    operatorId: device.operatorId ?? '',
    group: text(source.group),
    latitude: typeof source.latitude === 'number' ? source.latitude : null,
    longitude: typeof source.longitude === 'number' ? source.longitude : null,
    createdAt: text(source.created_at),
    updatedAt: text(source.updated_at),
    mqtt: normalizeDeviceMQTT(source),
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
  const operatorId = text(value.operator_id || value.tenant_id)
  const operation = isRecord(value.latest_operation) ? value.latest_operation : {}
  const latestOperation = text(operation.operation_id) && text(operation.status) ? {
    operation_id: text(operation.operation_id), command_type: text(operation.command_type), status: text(operation.status),
    created_at: text(operation.created_at), message_id: '', result: objectValue(operation.result),
  } : undefined
  const options = value.command_options
  const commandOptions = isRecord(options) && isRecord(options.commands) ? options as CommandOptions : undefined
  return {
    id,
    ...(operatorId ? { operatorId } : {}),
    name,
    serial: text(value.serial) || id,
    model: text(value.model || value.type) || 'booth',
    locationId: text(value.locationId || value.location_id),
    locationName,
    status,
    credentialStatus: credentialStatus(value),
    ...(isRecord(value.mqtt) && text(value.mqtt.last_sync_error) ? { syncError: text(value.mqtt.last_sync_error) } : {}),
    ...(lastSeen ? { lastSeen } : {}),
    lifecycleState: text(value.lifecycleState || value.lifecycle_state) || (status === 'inactive' ? 'disabled' : 'active'),
    ...(text(value.field_qr || value.fieldQR) ? { fieldQR: text(value.field_qr || value.fieldQR) } : {}),
    ...(latestOperation ? { latestOperation } : {}),
    ...(commandOptions ? { commandOptions } : {}),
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
  const lastSeen = device.lastSeen ? Date.parse(device.lastSeen) : NaN
  const status = device.status.toLowerCase()
  switch (status) {
    case 'disabled':
    case 'inactive':
    case 'blocked':
      return { label: '禁用', tone: 'offline' }
    case 'offline':
      return { label: '离线', tone: 'offline' }
    case 'fault':
    case 'error':
      return { label: '异常', tone: 'attention' }
  }
  if (Number.isFinite(lastSeen) && Date.now() - lastSeen > 120_000) return { label: '离线', tone: 'offline' }
  switch (status) {
    case 'online':
    case 'ready':
    case 'available':
      return { label: '在线', tone: 'online' }
    case 'active':
      if (Number.isFinite(lastSeen)) return { label: '在线', tone: 'online' }
  }
  return { label: '未知', tone: 'unknown' }
}
