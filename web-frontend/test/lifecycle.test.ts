import assert from 'node:assert/strict'
import { test } from 'node:test'
import { lifecycleStateLabel, normalizeLifecycleResponse } from '../src/lifecycle'

test('normalizes operator lifecycle state and immutable history', () => {
  const result = normalizeLifecycleResponse({ station: { name: 'Booth' }, lifecycle: { station_id: 'device-1', state: 'delivered', revision: 2, operator_id: 'operator-a', tenant_id: 'legacy-operator' }, events: [{ id: 'event-1', action: 'delivery', reason: 'Received' }], ownership_history: [{ id: 'history-1', location: 'Lobby', started_at: '2026-01-01T00:00:00Z', operator_id: 'operator-a', tenant_id: 'legacy-operator' }] })
  assert.equal(result?.lifecycle.state, 'delivered')
  assert.equal(result?.lifecycle.operator_id, 'operator-a')
  assert.equal(result?.events[0].reason, 'Received')
  assert.equal(result?.ownershipHistory[0].location, 'Lobby')
})

test('falls back to tenant_id for old lifecycle responses', () => {
  const result = normalizeLifecycleResponse({ lifecycle: { station_id: 'device-1', state: 'active', tenant_id: 'operator-legacy' } })
  assert.equal(result?.lifecycle.operator_id, 'operator-legacy')
})

test('labels lifecycle states without overstating unknown values', () => {
  assert.equal(lifecycleStateLabel('active'), '已激活')
  assert.equal(lifecycleStateLabel('future'), 'future')
})
