export type Station = {
  id: string
  name: string
  type?: string
  location?: string
  status?: string
  last_seen?: string
}

type StationsResponse = { stations?: unknown }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

export function normalizeStationsResponse(payload: unknown): Station[] {
  if (!isRecord(payload) || !Array.isArray((payload as StationsResponse).stations)) return []
  return (payload.stations as unknown[]).flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim() || typeof value.name !== 'string' || !value.name.trim()) return []
    return [{
      id: value.id.trim(),
      name: value.name.trim(),
      ...(typeof value.type === 'string' ? { type: value.type } : {}),
      ...(typeof value.location === 'string' ? { location: value.location } : {}),
      ...(typeof value.status === 'string' ? { status: value.status } : {}),
      ...(typeof value.last_seen === 'string' ? { last_seen: value.last_seen } : {}),
    }]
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
