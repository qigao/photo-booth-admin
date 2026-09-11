import assert from 'node:assert/strict'
import { test } from 'node:test'
import { lifecycleStateLabel, normalizeLifecycleResponse } from '../src/lifecycle'

test('normalizes lifecycle state and immutable history', () => {
  const result = normalizeLifecycleResponse({ station: { name: 'Booth' }, lifecycle: { station_id: 'device-1', state: 'delivered', revision: 2 }, events: [{ id: 'event-1', action: 'delivery', reason: 'Received' }], ownership_history: [{ id: 'history-1', location: 'Lobby', started_at: '2026-01-01T00:00:00Z' }] })
  assert.equal(result?.lifecycle.state, 'delivered')
  assert.equal(result?.events[0].reason, 'Received')
  assert.equal(result?.ownershipHistory[0].location, 'Lobby')
})

test('labels lifecycle states without overstating unknown values', () => {
  assert.equal(lifecycleStateLabel('active'), '已激活')
  assert.equal(lifecycleStateLabel('future'), 'future')
})
