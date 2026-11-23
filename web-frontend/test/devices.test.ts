import assert from 'node:assert/strict'
import { test } from 'node:test'
import { deviceCredentialDialogCopy, deviceManagementDialogCopy, filterLegacyDevices, normalizeDeviceDataResponse, normalizeDeviceDetail, normalizeDeviceDetailResponse, normalizeLegacyDevicesResponse } from '../src/devices'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { DevicesPage } from '../src/DevicesPage'

test('device workspace presents its task copy in Chinese', () => {
  const client = { get: async () => ({ stations: [] }), post: async () => ({}) }
  const markup = renderToStaticMarkup(createElement(DevicesPage, {
    client: client as never, canManage: true, isPlatformAdmin: false, platformOperatorId: '',
    onSelectOperator: () => undefined, onCommand: async () => undefined,
  }))
  assert.match(markup, />设备</)
  assert.match(markup, />注册</)
  assert.match(markup, /每 10 秒自动刷新/)
  assert.doesNotMatch(markup, /Register device|Refresh|No devices|Loading devices/)
})

test('keeps device management confirmation copy aligned with each operation', () => {
  assert.deepEqual(deviceManagementDialogCopy('status'), {
    title: '刷新设备状态', confirmLabel: '发送状态检查', description: '向设备发送一次状态检查命令，设备在线时会返回最新运行状态。', danger: false,
  })
  assert.deepEqual(deviceManagementDialogCopy('restart'), {
    title: '重启设备应用', confirmLabel: '确认重启', description: '设备会短暂断开 MQTT 连接并重新启动应用。', danger: false,
  })
  assert.equal(deviceManagementDialogCopy('delete').danger, true)
})

test('keeps credential disclosure inside an explicit security dialog', () => {
  assert.deepEqual(deviceCredentialDialogCopy(), {
    title: '设备 MQTT 凭据',
    description: '凭据只在本窗口临时显示，不会写入浏览器存储；关闭窗口后需要重新从后端获取。',
    tokenLabel: '显示 Token',
  })
})

test('normalizes Go station data into the legacy device vocabulary', () => {
  const devices = normalizeLegacyDevicesResponse({
    stations: [{
      id: 'booth-1', name: 'Lobby booth', type: 'booth', location: 'Mall lobby', status: 'online',
      last_seen: '2026-09-11T01:02:03Z', mqtt: { enabled: true, sync_status: 'synced' },
    }],
  })

  assert.deepEqual(devices, [{
    id: 'booth-1', name: 'Lobby booth', serial: 'booth-1', model: 'booth',
    locationId: '', locationName: 'Mall lobby', status: 'online', credentialStatus: 'active',
    lastSeen: '2026-09-11T01:02:03Z', lifecycleState: 'active',
  }])
})

test('applies the same search and credential filters as the legacy device list', () => {
  const devices = normalizeLegacyDevicesResponse({ devices: [
    { id: 'a', name: 'Lobby', serial: 'PB-001', model: 'Mini', locationId: 'loc-1', locationName: 'Lobby', credentialStatus: 'active' },
    { id: 'b', name: 'Mall', serial: 'PB-002', model: 'Pro', locationId: 'loc-2', locationName: 'Mall', credentialStatus: 'revoked' },
  ] })

  assert.deepEqual(filterLegacyDevices(devices, { q: 'PB-002', locationId: '', credentialStatus: 'revoked' }).map(device => device.id), ['b'])
  assert.deepEqual(filterLegacyDevices(devices, { q: '', locationId: 'loc-1', credentialStatus: '' }).map(device => device.id), ['a'])
})

test('normalizes a legacy device detail from the Go station response', () => {
  assert.deepEqual(normalizeDeviceDetail({ station: {
    id: 'station-1', name: 'Lobby booth', serial: 'PB-001', type: 'booth', location: 'Lobby', status: 'online',
    operator_id: 'operator-1', tenant_id: 'legacy-operator', group: 'main', latitude: 31.2, longitude: 121.5,
    created_at: '2026-09-01T00:00:00Z', updated_at: '2026-09-02T00:00:00Z',
    mqtt: { enabled: true, sync_status: 'synced', last_synced_at: '2026-09-02T01:00:00Z' },
  } }), {
    id: 'station-1', name: 'Lobby booth', serial: 'PB-001', model: 'booth', locationId: '', locationName: 'Lobby', status: 'online', credentialStatus: 'active', lifecycleState: 'active',
    operatorId: 'operator-1', group: 'main', latitude: 31.2, longitude: 121.5, createdAt: '2026-09-01T00:00:00Z', updatedAt: '2026-09-02T00:00:00Z',
    mqtt: { enabled: true, syncStatus: 'synced', lastError: '', lastSyncedAt: '2026-09-02T01:00:00Z' },
  })
})

test('falls back to tenant_id for old station details', () => {
  assert.equal(normalizeDeviceDetail({ id: 'station-1', name: 'Lobby booth', tenant_id: 'operator-legacy' })?.operatorId, 'operator-legacy')
})

test('selects the requested device from a station collection', () => {
  assert.equal(normalizeDeviceDetailResponse({ stations: [{ id: 'other', name: 'Other' }, { id: 'wanted', name: 'Wanted', status: 'offline' }] }, 'wanted')?.name, 'Wanted')
  assert.equal(normalizeDeviceDetailResponse({ stations: [{ id: 'other', name: 'Other' }] }, 'missing'), null)
})

test('normalizes scoped device MQTT history without exposing malformed payloads', () => {
  const result = normalizeDeviceDataResponse({
    station: { id: 'station-1', name: 'Lobby booth', serial: 'PB-001', type: 'booth', location: 'Lobby', status: 'online' },
    records: [{ id: 'record-1', event_id: 'event-1', schema: 'picimpact.device.v2', kind: 'event', source: 'device', category: 'camera', event_type: 'payment.confirmed', status: 'accepted', topic: 'booth/service/station-1/camera/event', created_at: '2026-09-14T01:02:03Z', payload: '{"amount_minor":1200}' }, { id: '' }],
    total: 4, page: 2, page_size: 2,
  })

  assert.equal(result.station?.id, 'station-1')
  assert.equal(result.records.length, 1)
  assert.equal(result.records[0]?.eventType, 'payment.confirmed')
  assert.deepEqual(result.records[0]?.payload, { amount_minor: 1200 })
  assert.deepEqual({ total: result.total, page: result.page, pageSize: result.pageSize }, { total: 4, page: 2, pageSize: 2 })
})


test('enabled credentials do not conceal pending or failed synchronization', () => {
  const devices = normalizeLegacyDevicesResponse({ stations: [
    { id: 'pending', name: 'Pending', mqtt: { enabled: true, sync_status: 'pending' } },
    { id: 'error', name: 'Failed', mqtt: { enabled: true, sync_status: 'error', last_sync_error: 'RustFS unavailable' } },
    { id: 'unknown', name: 'Unknown', mqtt: { enabled: true } },
  ] })
  assert.deepEqual(devices.map(device => device.credentialStatus), ['pending', 'error', 'not-issued'])
  assert.equal(devices[1].syncError, 'RustFS unavailable')
})
