import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizePhotoDeliveryResponse, photoDeliveryStateLabel } from '../src/photoDelivery'

test('normalizes photo delivery collections without exposing claim secrets', () => {
  const result = normalizePhotoDeliveryResponse({ collections: [{ order_id: 'order-1', status: 'available', photo_count: 4, available_photos: 3, claim: { id: 'claim-1', expires_at: '2026-09-11T12:00:00Z' } }] })
  assert.equal(result.collections[0].orderId, 'order-1')
  assert.equal(result.collections[0].claim?.id, 'claim-1')
  assert.equal('token' in result.collections[0], false)
})

test('labels only the states supported by the migrated contract', () => {
  assert.equal(photoDeliveryStateLabel('available'), '可发放访问码')
  assert.equal(photoDeliveryStateLabel('unavailable'), '订单暂不可用')
  assert.equal(photoDeliveryStateLabel('unknown'), '状态未知')
})
