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
