import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeOperationsResponse, operationKindLabel, operationSettingsFormKey, operationStatusLabel } from '../src/operations'

test('normalizes operation alerts, tickets and username-only assignees', () => {
  const result = normalizeOperationsResponse({
    alerts: [{ id: 'alert-1', status: 'open', kind: 'offline', device_id: 'station-1' }, { status: 'broken' }],
    tickets: [{ id: 'ticket-1', title: '检查设备', status: 'assigned', description: 'desc' }],
    stations: [{ id: 'station-1', name: 'Booth 1', location: 'Lobby' }, { name: 'broken' }],
    assignees: [{ id: 'user-1', username: 'alice', role: 'admin' }, { id: 'broken' }],
  })
  assert.equal(result.alerts.length, 1)
  assert.equal(result.tickets[0].title, '检查设备')
  assert.equal(result.stations[0].location, 'Lobby')
  assert.deepEqual(result.assignees, [{ id: 'user-1', username: 'alice', role: 'admin' }])
})

test('labels operation states and fault kinds', () => {
  assert.equal(operationStatusLabel('in_progress'), '处理中')
  assert.equal(operationKindLabel('offline'), '设备离线')
  assert.equal(operationKindLabel('custom'), 'custom')
})

test('changes the settings form identity when the selected location changes', () => {
  assert.notEqual(operationSettingsFormKey('location-a'), operationSettingsFormKey('location-b'))
  assert.equal(operationSettingsFormKey(''), 'no-location')
})

test('normalizes per-location operation timing settings', () => {
  const result = normalizeOperationsResponse({ settings: [{ operator_id: 'operator-a', tenant_id: 'legacy-operator', location_id: 'shop-a', delay_seconds: 45, recovery_seconds: 12, escalation_seconds: 600, reminder_seconds: 120 }] })
  assert.deepEqual(result.settings[0], { operator_id: 'operator-a', location_id: 'shop-a', delay_seconds: 45, recovery_seconds: 12, escalation_seconds: 600, reminder_seconds: 120 })
})

test('falls back to tenant_id for old operation settings', () => {
  const result = normalizeOperationsResponse({ settings: [{ tenant_id: 'operator-legacy', location_id: 'shop-a' }] })
  assert.equal(result.settings[0].operator_id, 'operator-legacy')
})

test('normalizes notification pagination metadata', () => {
  const result = normalizeOperationsResponse({ notifications: [], notification_page: 2, notification_page_size: 50, notification_total: 101 })
  assert.equal(result.notification_page, 2)
  assert.equal(result.notification_page_size, 50)
  assert.equal(result.notification_total, 101)
})
