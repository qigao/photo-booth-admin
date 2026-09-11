import { stationStatus, type Station } from './stations'

export type LocationSummary = {
  name: string
  total: number
  online: number
  offline: number
  attention: number
  deviceIds: string[]
}

export function summarizeLocations(stations: Station[]): LocationSummary[] {
  const summaries = new Map<string, LocationSummary>()
  for (const station of stations) {
    const name = station.location?.trim() || '未设置位置'
    const current = summaries.get(name) ?? { name, total: 0, online: 0, offline: 0, attention: 0, deviceIds: [] }
    const state = stationStatus(station)
    current.total += 1
    if (state.tone === 'online') current.online += 1
    if (state.tone === 'offline') current.offline += 1
    if (state.tone === 'fault') current.attention += 1
    current.deviceIds.push(station.id)
    summaries.set(name, current)
  }
  return [...summaries.values()]
}
