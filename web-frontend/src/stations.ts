export type Station = {
  id: string
  name: string
  type?: string
  location?: string
  latitude?: number | null
  longitude?: number | null
  status?: string
  last_seen?: string
  mqttStatus?: {
    category: string
    eventType: string
    status: string
    message: string
    observedAt: string
  }
  recentSales?: Array<{
    currency: string
    amount: number
    orderCount: number
    printCopies: number
  }>
}

/**
 * Builds the explicit dealer scope used by platform-admin station screens.
 * Ordinary dealer sessions remain bound to their session tenant and therefore
 * must not send a client-selected tenant id.
 */
export function stationScopeQuery(isPlatformAdmin: boolean, operatorId: string): string {
  const id = operatorId.trim()
  return isPlatformAdmin && id ? `?tenant_id=${encodeURIComponent(id)}` : ''
}

export type LocationMarker = {
  id: string
  name: string
  location: string
  latitude: number
  longitude: number
}

export const stationCommands = [
  { type: 'status_app', label: '刷新状态' },
  { type: 'restart_app', label: '重启应用' },
] as const

export type StationCommandType = typeof stationCommands[number]['type']

export function createStationCommand(type: string): { type: StationCommandType; payload: Record<string, never> } | null {
  if (!stationCommands.some(command => command.type === type)) return null
  return { type: type as StationCommandType, payload: {} }
}

type StationsResponse = { stations?: unknown }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

export function normalizeStationsResponse(payload: unknown): Station[] {
  if (!isRecord(payload) || !Array.isArray((payload as StationsResponse).stations)) return []
  return (payload.stations as unknown[]).flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim() || typeof value.name !== 'string' || !value.name.trim()) return []
    const mqttStatus = isRecord(value.mqtt_status) ? value.mqtt_status : null
    const recentSales = Array.isArray(value.recent_sales) ? value.recent_sales.flatMap(item => {
      if (!isRecord(item) || typeof item.currency !== 'string' || typeof item.amount !== 'number' || typeof item.order_count !== 'number' || typeof item.print_copies !== 'number') return []
      return [{ currency: item.currency.trim() || 'CNY', amount: item.amount, orderCount: item.order_count, printCopies: item.print_copies }]
    }) : []
    return [{
      id: value.id.trim(),
      name: value.name.trim(),
      ...(typeof value.type === 'string' ? { type: value.type } : {}),
      ...(typeof value.location === 'string' ? { location: value.location } : {}),
      ...(typeof value.latitude === 'number' ? { latitude: value.latitude } : {}),
      ...(typeof value.longitude === 'number' ? { longitude: value.longitude } : {}),
      ...(typeof value.status === 'string' ? { status: value.status } : {}),
      ...(typeof value.last_seen === 'string' ? { last_seen: value.last_seen } : {}),
      ...(mqttStatus && typeof mqttStatus.message === 'string' && typeof mqttStatus.observed_at === 'string' ? { mqttStatus: {
        category: typeof mqttStatus.category === 'string' ? mqttStatus.category : '',
        eventType: typeof mqttStatus.event_type === 'string' ? mqttStatus.event_type : '',
        status: typeof mqttStatus.status === 'string' ? mqttStatus.status : '',
        message: mqttStatus.message,
        observedAt: mqttStatus.observed_at,
      } } : {}),
      ...(recentSales.length > 0 ? { recentSales } : {}),
    }]
  })
}

export function locationMarkers(stations: Station[]): LocationMarker[] {
  return stations.flatMap(station => {
    const latitude = station.latitude
    const longitude = station.longitude
    if (typeof latitude !== 'number' || !Number.isFinite(latitude) || latitude < -90 || latitude > 90) return []
    if (typeof longitude !== 'number' || !Number.isFinite(longitude) || longitude < -180 || longitude > 180) return []
    return [{ id: station.id, name: station.name, location: station.location?.trim() || '未设置位置', latitude, longitude }]
  })
}

export function stationStatus(station: Station): { label: string; tone: 'online' | 'offline' | 'fault' | 'unknown' } {
  switch (station.status?.trim().toLowerCase()) {
    case 'online':
    case 'ready':
      return { label: '在线', tone: 'online' }
    case 'offline':
      return { label: '离线', tone: 'offline' }
    case 'fault':
    case 'error':
      return { label: '故障', tone: 'fault' }
    default:
      return { label: station.last_seen ? '运行中' : '未连接', tone: 'unknown' }
  }
}
