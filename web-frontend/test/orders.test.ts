import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeOrdersResponse, orderStatus, type PrintOrder } from '../src/orders'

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
