import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeSuppliesResponse, suppliesConfidenceLabel } from '../src/supplies'

test('normalizes operator supply records without guessing missing counts', () => {
  const result = normalizeSuppliesResponse({ devices: [{ device_id: 'device-1', model: 'Mini', confidence: 'unknown', paper_remaining: null }], inventory: [{ operator_id: 'operator-a', tenant_id: 'legacy-operator', location_id: 'lobby', model: 'Mini', source: 'device', paper: 100, ribbon: 50 }], profiles: [{ model: 'Mini', source: 'device', paper_capacity: 200 }] })
  assert.equal(result.devices[0].availableCopies, null)
  assert.equal(result.inventory[0].paper, 100)
  assert.equal(result.inventory[0].operator_id, 'operator-a')
  assert.equal(result.profiles[0].model, 'Mini')
})

test('falls back to tenant_id for old supply records', () => {
  const result = normalizeSuppliesResponse({ profiles: [{ tenant_id: 'operator-legacy', model: 'Mini' }] })
  assert.equal(result.profiles[0].operator_id, 'operator-legacy')
})

test('keeps supply source labels explicit', () => {
  assert.equal(suppliesConfidenceLabel('uncertain'), '需要复核')
  assert.equal(suppliesConfidenceLabel('unknown'), '未知')
})

test('normalizes paginated supply workspace metadata and summary', () => {
  const result = normalizeSuppliesResponse({
    view: 'history', page: 3, page_size: 10, models: ['Mini'],
    summary: { total: 12, low: 2, uncertain: 1, unknown: 4 },
    workspace: { history: { total: 205, page: 3, page_size: 10, pages: 21 } },
  })
  assert.deepEqual(result.summary, { total: 12, low: 2, uncertain: 1, unknown: 4 })
  assert.equal(result.workspace.history.total, 205)
  assert.equal(result.workspace.history.pages, 21)
  assert.equal(result.view, 'history')
  assert.deepEqual(result.models, ['Mini'])
})

test('normalizes the operator scope carried by device supply rows', () => {
  const result = normalizeSuppliesResponse({ devices: [{ tenant_id: 'dealer-2', device_id: 'booth-2', available_copies: null }] })
  assert.equal(result.devices[0]?.operator_id, 'dealer-2')
})
