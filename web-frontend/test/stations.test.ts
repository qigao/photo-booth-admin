import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createStationCommand, locationMarkerSignature, locationMarkers, normalizeStationsResponse, stationActivityRecords, stationCommands, stationScopeQuery, stationStatus, type Station } from '../src/stations'
import { initialRealtimeState, normalizeRealtimeEvent, reduceRealtime } from '../src/realtime'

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

test('uses a stable coordinate signature so status-only updates do not reset the map viewport', () => {
  const markers = locationMarkers([
    { id: 'station-b', name: 'B', latitude: 23.12, longitude: 113.26 },
    { id: 'station-a', name: 'A', latitude: 31.23, longitude: 121.47 },
  ])

  assert.equal(locationMarkerSignature(markers), locationMarkerSignature([...markers].reverse()))
})

test('uses the latest MQTT message to distinguish ready, offline, and fault map markers', () => {
  const base: Station = { id: 'station-1', name: 'Lobby', status: 'active', last_seen: '2026-09-14T03:00:00Z' }
  assert.deepEqual(stationStatus({ ...base, mqttStatus: { category: 'runtime', eventType: 'device.ready', status: 'ready', message: '设备就绪', observedAt: '2026-09-14T03:00:00Z' } }), { label: '在线', tone: 'online' })
  assert.deepEqual(stationStatus({ ...base, mqttStatus: { category: 'runtime', eventType: 'device.offline', status: 'offline', message: '设备已离线', observedAt: '2026-09-14T03:00:00Z' } }), { label: '离线', tone: 'offline' })
  assert.deepEqual(stationStatus({ ...base, mqttStatus: { category: 'printer', eventType: 'printer.error', status: 'error', message: '打印机故障', observedAt: '2026-09-14T03:00:00Z' } }), { label: '故障', tone: 'fault' })
  assert.deepEqual(stationStatus(base, { type: 'device.runtime', message: '网络断开，设备离线' }), { label: '离线', tone: 'offline' })
})

test('builds latest device message records in reverse chronological order', async () => {
  const stationModule = await import('../src/stations')
  const stationActivityRecords = (stationModule as Record<string, unknown>).stationActivityRecords
  if (typeof stationActivityRecords !== 'function') assert.fail('stationActivityRecords is not implemented')

  const records = stationActivityRecords([
    { id: 'station-a', name: 'A', location: 'Lobby', mqttStatus: { category: 'runtime', eventType: 'device.ready', status: 'ready', message: 'A ready', observedAt: '2026-09-14T03:00:00Z' } },
    { id: 'station-b', name: 'B', location: 'Garden', mqttStatus: { category: 'runtime', eventType: 'device.offline', status: 'offline', message: 'B offline', observedAt: '2026-09-14T04:00:00Z' } },
  ], [
    { id: 'live-a', type: 'device.runtime', deviceId: 'station-a', message: 'A camera error', at: Date.parse('2026-09-14T05:00:00Z') },
    { id: 'other', type: 'device.runtime', deviceId: 'not-on-map', message: 'ignore', at: Date.parse('2026-09-14T06:00:00Z') },
  ])

  assert.deepEqual(records, [
    { id: 'live-a', deviceId: 'station-a', stationName: 'A', location: 'Lobby', message: 'A camera error', observedAt: Date.parse('2026-09-14T05:00:00Z'), status: { label: '故障', tone: 'fault' } },
    { id: 'mqtt:station-b:2026-09-14T04:00:00Z', deviceId: 'station-b', stationName: 'B', location: 'Garden', message: 'B offline', observedAt: Date.parse('2026-09-14T04:00:00Z'), status: { label: '离线', tone: 'offline' } },
  ])
})

test('does not replace a newer persisted MQTT record with an older socket message', async () => {
  const stationModule = await import('../src/stations')
  const stationActivityRecords = stationModule.stationActivityRecords
  const records = stationActivityRecords([{
    id: 'station-a', name: 'A',
    mqttStatus: { category: 'runtime', eventType: 'device.ready', status: 'ready', message: 'new persisted state', observedAt: '2026-09-14T05:00:00Z' },
  }], [{
    id: 'old-live', type: 'device.runtime', deviceId: 'station-a', message: 'old socket state', at: Date.parse('2026-09-14T04:00:00Z'),
  }])

  assert.equal(records[0].message, 'new persisted state')
  assert.equal(records[0].id, 'mqtt:station-a:2026-09-14T05:00:00Z')
})

test('newer websocket state replaces stale persisted status in both transition directions', () => {
  const ready = normalizeRealtimeEvent({
    type: 'device.runtime',
    payload: {
      operator_id: 'operator-a', device_id: 'station-a', kind: 'runtime/event', seen_at: '2026-09-14T05:00:00Z',
      payload: { event_type: 'device.ready', status: 'ready', message: '设备恢复在线' },
    },
  })
  const offline = normalizeRealtimeEvent({
    type: 'device.runtime',
    payload: {
      operator_id: 'operator-a', device_id: 'station-b', kind: 'runtime/event', seen_at: '2026-09-14T05:00:00Z',
      payload: { event_type: 'device.offline', status: 'offline', message: '设备连接断开' },
    },
  })
  assert.ok(ready)
  assert.ok(offline)
  const state = reduceRealtime(reduceRealtime(initialRealtimeState, ready), offline)
  const records = stationActivityRecords([
    { id: 'station-a', name: 'A', mqttStatus: { category: 'network', eventType: 'device.offline', status: 'offline', message: '旧离线状态', observedAt: '2026-09-14T04:00:00Z' } },
    { id: 'station-b', name: 'B', mqttStatus: { category: 'runtime', eventType: 'device.ready', status: 'ready', message: '旧在线状态', observedAt: '2026-09-14T04:00:00Z' } },
  ], state.messages)

  assert.deepEqual(records.map(record => [record.deviceId, record.message, record.status.tone]).sort(), [
    ['station-a', '设备恢复在线', 'online'],
    ['station-b', '设备连接断开', 'offline'],
  ])
})

test('exposes only Go-supported station commands with an explicit payload envelope', () => {
  assert.deepEqual(stationCommands.map(command => command.type), ['status_app', 'restart_app'])
  assert.deepEqual(createStationCommand('restart_app'), { type: 'restart_app', payload: {} })
  assert.equal(createStationCommand('reboot_app'), null)
})
