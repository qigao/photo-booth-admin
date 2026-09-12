import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizePhotoDeliveryResponse, normalizePhotoRetentionPolicy, photoDeliveryStateLabel, photoRetentionStateLabel } from '../src/photoDelivery'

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

test('normalizes retention policy and lifecycle fields', () => {
  const response = normalizePhotoDeliveryResponse({ collections: [{ order_id: 'o-1', source: 'simulation', retention_status: 'eligible', retention_due_at: '2026-09-10T00:00:00Z', retention_held: false, photo_count: 2, available_photos: 2 }] })
  assert.deepEqual(response.collections[0], { orderId: 'o-1', orderStatus: '', collectionState: 'unknown', source: 'simulation', retentionStatus: 'eligible', retentionDueAt: '2026-09-10T00:00:00Z', retentionHeld: false, retentionHoldReason: '', deviceId: '', stationName: '', stationSerial: '', location: '', createdAt: '', updatedAt: '', photoCount: 2, availablePhotos: 2, claim: null })
  assert.deepEqual(normalizePhotoRetentionPolicy({ policy: { operator_id: 'operator-a', tenant_id: 'legacy-operator', revision: 3, claim_ttl_seconds: 120, signed_ttl_seconds: 30, retention_days: null } }), { operatorId: 'operator-a', revision: 3, claimTtlSeconds: 120, signedTtlSeconds: 30, retentionDays: null, updatedBy: '' })
  assert.equal(photoRetentionStateLabel('pending'), '清理中，可重试')
})

test('falls back to tenant_id for old retention policies', () => {
  assert.equal(normalizePhotoRetentionPolicy({ tenant_id: 'operator-legacy' }).operatorId, 'operator-legacy')
})
