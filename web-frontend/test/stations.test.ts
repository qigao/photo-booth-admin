import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createStationCommand, locationMarkers, normalizeStationsResponse, stationCommands, stationScopeQuery, stationStatus, type Station } from '../src/stations'

test('builds an explicit operator scope only for platform-admin station views', () => {
  assert.equal(stationScopeQuery(true, 'operator a'), '?tenant_id=operator%20a')
  assert.equal(stationScopeQuery(true, '  '), '')
  assert.equal(stationScopeQuery(false, 'operator-a'), '')
})

test('normalizes the Go station response and drops incomplete records', () => {
  assert.deepEqual(normalizeStationsResponse({
    stations: [
      { id: 'station-1', name: 'Lobby', status: 'online' },
      { id: '', name: 'Invalid' },
      { id: 'station-2', name: '' },
    ],
  }), [{ id: 'station-1', name: 'Lobby', status: 'online' }])
  assert.deepEqual(normalizeStationsResponse({ stations: 'invalid' }), [])
})

test('normalizes persisted MQTT status and recent-sale totals for overview devices', () => {
  assert.deepEqual(normalizeStationsResponse({ stations: [{
    id: 'station-1', name: 'Lobby',
    mqtt_status: { category: 'runtime', event_type: 'device.ready', message: '设备就绪', observed_at: '2026-09-14T03:00:00Z' },
    recent_sales: [{ currency: 'CNY', amount: 28.5, order_count: 2, print_copies: 5 }],
  }] }), [{
    id: 'station-1', name: 'Lobby',
    mqttStatus: { category: 'runtime', eventType: 'device.ready', status: '', message: '设备就绪', observedAt: '2026-09-14T03:00:00Z' },
    recentSales: [{ currency: 'CNY', amount: 28.5, orderCount: 2, printCopies: 5 }],
  }])
})

test('keeps only bounded station coordinates for map markers', () => {
  const stations = normalizeStationsResponse({ stations: [
    { id: 'station-1', name: 'Lobby', location: 'Mall', latitude: 31.23, longitude: 121.47, status: 'online' },
    { id: 'station-2', name: 'Missing', latitude: null, longitude: 121.4 },
    { id: 'station-3', name: 'Invalid', latitude: 95, longitude: 121.4 },
  ] })

  assert.deepEqual(locationMarkers(stations), [{
    id: 'station-1', name: 'Lobby', location: 'Mall', latitude: 31.23, longitude: 121.47,
  }])
})

test('maps station runtime states to labels without overstating active configuration', () => {
  const base: Station = { id: 'station-1', name: 'Lobby' }
  assert.deepEqual(stationStatus({ ...base, status: 'online' }), { label: '在线', tone: 'online' })
  assert.deepEqual(stationStatus({ ...base, status: 'offline' }), { label: '离线', tone: 'offline' })
  assert.deepEqual(stationStatus({ ...base, status: 'fault' }), { label: '故障', tone: 'fault' })
  assert.deepEqual(stationStatus(base), { label: '未连接', tone: 'unknown' })
})

test('exposes only Go-supported station commands with an explicit payload envelope', () => {
  assert.deepEqual(stationCommands.map(command => command.type), ['status_app', 'restart_app'])
  assert.deepEqual(createStationCommand('restart_app'), { type: 'restart_app', payload: {} })
  assert.equal(createStationCommand('reboot_app'), null)
})
