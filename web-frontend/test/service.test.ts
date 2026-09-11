import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeServiceResponse, serviceRequestStatusLabel, serviceWarrantyLabel } from '../src/service'

test('normalizes service records and preserves warranty revisions', () => {
  const result = normalizeServiceResponse({
    source: 'device', locations: [{ id: 'lobby', name: 'Lobby' }], devices: [{ device_id: 'station-1', device_name: 'Booth 1', location_id: 'lobby', warranty: { id: 'w-1', revision: 2, start_date: '2026-01-01', end_date: '2026-12-31' }, warranty_status: 'active' }],
    requests: [{ id: 'request-1', status: 'submitted', paper: 100, ribbon: 20, history: [{ action: 'submitted', status: 'submitted', reason: 'low stock' }] }],
  })
  assert.equal(result.devices[0].warranty?.revision, 2)
  assert.equal(result.requests[0].history[0].reason, 'low stock')
  assert.equal(normalizeServiceResponse({ devices: [{ device_id: '' }] }).devices.length, 0)
})

test('labels service warranty and replenishment states', () => {
  assert.equal(serviceWarrantyLabel('active'), '保障中')
  assert.equal(serviceRequestStatusLabel('received'), '已收货')
})
