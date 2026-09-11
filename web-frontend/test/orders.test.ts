import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeOrderDetail, normalizeOrdersResponse, orderStatus, type PrintOrder } from '../src/orders'

test('normalizes paginated Go orders and preserves server pagination', () => {
  assert.deepEqual(normalizeOrdersResponse({ total: 1, page: 2, page_size: 20, orders: [{ id: 'order-1', status: 'processing', total_amount: 12.5, created_at: '2026-09-11T08:00:00Z', items: [] }] }), {
    total: 1,
    page: 2,
    pageSize: 20,
    orders: [{ id: 'order-1', status: 'processing', total_amount: 12.5, created_at: '2026-09-11T08:00:00Z', items: [] }],
  })
})

test('maps order status to readable labels', () => {
  const base: PrintOrder = { id: 'order-1', status: 'created', total_amount: 0, created_at: '', items: [] }
  assert.equal(orderStatus({ ...base, status: 'processing' }), '处理中')
  assert.equal(orderStatus({ ...base, status: 'delivered' }), '已送达')
  assert.equal(orderStatus({ ...base, status: 'unexpected' }), '未知状态')
})

test('normalizes an order detail without exposing actor email fields', () => {
  assert.deepEqual(normalizeOrderDetail({
    id: 'order-1', status: 'paid', total_amount: 12, created_at: '2026-09-11T10:00:00Z', items: [{ id: 'item-1' }],
    user: { id: 'user-1', email: 'alice@example.test' }, store: { id: 'store-1', username: 'counter' },
    payment: { id: 'payment-1', provider: 'wechat', amount: 12, currency: 'CNY', status: 'success', external_id: 'wx-1' },
    print_fulfillments: [{ id: 'fulfillment-1', status: 'pending', target_device_id: 'printer-1', last_error: '' }, { status: 'broken' }],
  }), {
    id: 'order-1', status: 'paid', total_amount: 12, created_at: '2026-09-11T10:00:00Z', items: [{ id: 'item-1' }],
    user: { id: 'user-1', username: 'alice' }, store: { id: 'store-1', username: 'counter' },
    payment: { id: 'payment-1', provider: 'wechat', amount: 12, currency: 'CNY', status: 'success', external_id: 'wx-1' },
    print_fulfillments: [{ id: 'fulfillment-1', status: 'pending', target_device_id: 'printer-1' }],
  })
  assert.equal(normalizeOrderDetail({ id: '', status: 'paid' }), null)
})
