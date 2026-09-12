import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createServiceTicketLinkPayload, isServiceHelpPath, normalizeServiceResponse, serviceRequestStatusLabel, serviceTicketHref, serviceWarrantyLabel } from '../src/service'

test('normalizes service records and preserves warranty revisions', () => {
  const result = normalizeServiceResponse({
    source: 'device', locations: [{ id: 'lobby', name: 'Lobby' }], devices: [{ device_id: 'station-1', device_name: 'Booth 1', location_id: 'lobby', custody_id: 'custody-1', warranty: { id: 'w-1', revision: 2, start_date: '2026-01-01', end_date: '2026-12-31' }, warranty_status: 'active' }],
    requests: [{ id: 'request-1', status: 'submitted', paper: 100, ribbon: 20, custody_id: 'custody-1', history: [{ action: 'submitted', status: 'submitted', reason: 'low stock' }] }],
  })
  assert.equal(result.devices[0].warranty?.revision, 2)
  assert.equal(result.devices[0].custody_id, 'custody-1')
  assert.equal(result.requests[0].history[0].reason, 'low stock')
  assert.equal(normalizeServiceResponse({ devices: [{ device_id: '' }] }).devices.length, 0)
})

test('labels service warranty and replenishment states', () => {
  assert.equal(serviceWarrantyLabel('active'), '保障中')
  assert.equal(serviceRequestStatusLabel('received'), '已收货')
})

test('creates a service ticket link payload for a replenishment request target', () => {
  assert.deepEqual(createServiceTicketLinkPayload({ kind: 'request', id: 'request-1', source: 'device', revision: 3, custody_id: 'custody-1' }, 'ticket-1', '  关联同一维修工单  '), {
    request_id: 'request-1', ticket_id: 'ticket-1', source: 'device', expected_revision: 3, expected_custody_id: 'custody-1', reason: '关联同一维修工单',
  })
})

test('builds an operations deep link for an existing service ticket', () => {
  assert.equal(serviceTicketHref('ticket/one'), '/operations?ticket=ticket%2Fone')
  assert.equal(serviceTicketHref(' ticket-2 '), '/operations?ticket=ticket-2')
})

test('recognizes the legacy service help path separately from service records', () => {
  assert.equal(isServiceHelpPath('/service/help'), true)
  assert.equal(isServiceHelpPath('/service/help?source=simulation'), true)
  assert.equal(isServiceHelpPath('/service'), false)
})
