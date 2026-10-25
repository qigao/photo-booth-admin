import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createOrderListQuery, getOrderImageViewURL, normalizeOrderDetail, normalizeOrdersResponse, orderListScopeFromSearch, orderStatus, type PrintOrder } from '../src/orders'

test('builds and reads scoped order detail filters', () => {
  assert.equal(createOrderListQuery({ page: 1, pageSize: 20, locationId: 'shop/2', startAt: '2026-09-12T16:00:00Z', endAt: '2026-09-13T16:00:00Z', currency: 'USD', source: 'channel' }), 'page=1&page_size=20&location_id=shop%2F2&start_at=2026-09-12T16%3A00%3A00Z&end_at=2026-09-13T16%3A00%3A00Z&currency=USD&source=channel')
  assert.deepEqual(orderListScopeFromSearch('?tenant_id=dealer+two&location_id=shop%2F2&start_at=2026-09-12T16%3A00%3A00Z&end_at=2026-09-13T16%3A00%3A00Z&currency=USD&source=channel'), {
    locationId: 'shop/2', startAt: '2026-09-12T16:00:00Z', endAt: '2026-09-13T16:00:00Z', currency: 'USD', source: 'channel',
  })
})

test('ignores operator query parameters because order scope comes from login', () => {
  assert.deepEqual(orderListScopeFromSearch('?operator_id=dealer-two&tenant_id=dealer-two'), {
    locationId: undefined, startAt: undefined, endAt: undefined, currency: undefined, source: undefined,
  })
})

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
    refund_requests: [], print_compensations: [],
  })
  assert.equal(normalizeOrderDetail({ id: '', status: 'paid' }), null)
})

test('normalizes order photo metadata and requests an order-scoped preview URL', async () => {
  const detail = normalizeOrderDetail({
    id: 'order/1', status: 'paid', total_amount: 12, created_at: '',
    items: [{ id: 'item-1', image_id: 'image/1', quantity: 2, size: '4x6', image: { id: 'image/1', title: 'Portrait' } }],
  })
  assert.deepEqual(detail?.items, [{ id: 'item-1', image_id: 'image/1', quantity: 2, size: '4x6', image: { id: 'image/1', title: 'Portrait' } }])

  let requestedPath = ''
  const client = { get: async (path: string) => { requestedPath = path; return { url: 'https://objects.example.test/photo.jpg', original_ready: true } } }
  assert.deepEqual(await getOrderImageViewURL(client as never, 'order/1', 'image/1'), { url: 'https://objects.example.test/photo.jpg', originalReady: true })
  assert.equal(requestedPath, '/api/v1/orders/order%2F1/items/image%2F1/view-url')
})

test('normalizes refund safety, print evidence and compensation records', () => {
  const detail = normalizeOrderDetail({
    id: 'order-early', status: 'paid',
    refund_safety_reason: 'print evidence is unresolved',
    print_fulfillments: [{ id: 'attempt-1', status: 'failed', requested_copies: 2, printed_copies: 1, wasted_copies: 1 }],
    refund_requests: [{ id: 'refund-1', payment_id: 'payment-1', requested_by: 'operator-1', amount: 20, reason: 'early', status: 'processed', early_refund: true, early_acknowledged: true, request_key: 'refund-key' }],
    print_compensations: [{ id: 'comp-1', refund_request_id: 'refund-1', attempt_id: 'attempt-2', requested_by: 'operator-2', reason: 'replace', copies: 1, status: 'queued' }],
  })
  assert.equal(detail?.refund_safety_reason, 'print evidence is unresolved')
  assert.deepEqual(detail?.print_fulfillments[0], { id: 'attempt-1', status: 'failed', target_device_id: '', requested_copies: 2, printed_copies: 1, wasted_copies: 1 })
  assert.equal(detail?.refund_requests[0].early_acknowledged, true)
  assert.equal(detail?.print_compensations[0].copies, 1)
})
