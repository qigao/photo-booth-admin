import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createSettlementQuery, normalizeBilling, normalizePayments, normalizeSettlement, paymentProvider, paymentStatus, settlementScopeFromSearch } from '../src/settlements'

test('creates a settlement query with an explicit operator scope', () => {
  assert.equal(createSettlementQuery({ page: 1, pageSize: 20, operatorId: 'operator-a', status: 'success', provider: 'wechat' }), 'page=1&page_size=20&operator_id=operator-a&status=success&provider=wechat')
  assert.equal(createSettlementQuery({ page: 1, pageSize: 20, source: 'channel', currency: 'CNY', locationId: 'shop/2', startAt: '2026-09-12T16:00:00Z', endAt: '2026-09-13T16:00:00Z' }), 'page=1&page_size=20&source=channel&currency=CNY&location_id=shop%2F2&start_at=2026-09-12T16%3A00%3A00Z&end_at=2026-09-13T16%3A00%3A00Z')
  assert.equal(createSettlementQuery({ page: 1, pageSize: 20 }), 'page=1&page_size=20')
  assert.deepEqual(settlementScopeFromSearch('?operator_id=dealer-b&location_id=shop%2F2&source=simulation&currency=USD&start_at=2026-09-12T16%3A00%3A00Z&end_at=2026-09-13T16%3A00%3A00Z'), { operatorId: 'dealer-b', locationId: 'shop/2', source: 'simulation', currency: 'USD', startAt: '2026-09-12T16:00:00Z', endAt: '2026-09-13T16:00:00Z' })
})

test('normalizes immutable settlement bills and reconciliation cases', () => {
  const result = normalizeSettlement({ total: 1, page: 1, page_size: 20, bills: [{ id: 'bill-1', operator_id: 'operator-a', tenant_id: 'legacy-operator', status: 'payable', currency: 'CNY', source: 'channel', totals: { due_minor: 1234 }, entries: [{ id: 'entry-1', amount_minor: 1234, kind: 'payment' }] }], cases: [{ id: 'case-1', status: 'open', type: 'amount_difference', description: 'evidence differs' }] })
  assert.equal(result.bills[0].operator_id, 'operator-a')
  assert.equal(result.bills[0].totals.due_minor, 1234)
  assert.equal(result.bills[0].entries[0].kind, 'payment')
  assert.equal(result.cases[0].status, 'open')
})

test('falls back to tenant_id for old settlement bills', () => {
  const result = normalizeSettlement({ bills: [{ id: 'bill-1', tenant_id: 'operator-legacy', status: 'draft' }] })
  assert.equal(result.bills[0].operator_id, 'operator-legacy')
})

test('normalizes Go billing usage for the operator settlement summary', () => {
  assert.deepEqual(normalizeBilling({ plan: 'pro', status: 'active', storage_quota: 1000, storage_used: 250, usage_percent: 25, next_billing: '2026-10-01T00:00:00Z' }), {
    plan: 'pro', status: 'active', storageQuota: 1000, storageUsed: 250, usagePercent: 25, nextBilling: '2026-10-01T00:00:00Z',
  })
})

test('normalizes paginated payment history and labels known providers/statuses', () => {
  const result = normalizePayments({ total: 1, page: 2, page_size: 20, payments: [{ id: 'pay-1', order_id: 'order-1', amount: 12.5, currency: 'CNY', provider: 'wechat', status: 'success', created_at: '2026-09-11T01:00:00Z' }, { id: '', order_id: 'bad' }] })
  assert.equal(result.total, 1)
  assert.equal(result.page, 2)
  assert.equal(result.pageSize, 20)
  assert.deepEqual(result.payments[0], { id: 'pay-1', order_id: 'order-1', amount: 12.5, currency: 'CNY', provider: 'wechat', status: 'success', created_at: '2026-09-11T01:00:00Z', user_email: '', store_email: '' })
  assert.equal(paymentProvider(result.payments[0]), '微信支付')
  assert.equal(paymentStatus(result.payments[0]), '已支付')
})
