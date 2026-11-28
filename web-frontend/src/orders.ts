import type { ApiClient } from './api'

export type PrintOrderItem = {
  id: string
  image_id?: string
  quantity?: number
  size?: string
  image?: { id: string; title?: string }
}

export type PrintOrder = {
  id: string
  status: string
  total_amount: number
  created_at: string
  business_currency?: string
  shipping_address?: string
  payment?: { currency: string }
  items: PrintOrderItem[]
}

export type OrderListScope = {
  locationId?: string
  startAt?: string
  endAt?: string
  currency?: string
  source?: string
}

function queryValue(params: URLSearchParams, key: string): string | undefined {
  const value = params.get(key)?.trim()
  return value ? value : undefined
}

export function orderListScopeFromSearch(search: string): OrderListScope {
  const params = new URLSearchParams(search)
  return {
    locationId: queryValue(params, 'location_id'),
    startAt: queryValue(params, 'start_at'), endAt: queryValue(params, 'end_at'),
    currency: queryValue(params, 'currency'), source: queryValue(params, 'source'),
  }
}

export function createOrderListQuery(input: { page: number; pageSize: number } & OrderListScope): string {
  const query = new URLSearchParams({ page: String(input.page), page_size: String(input.pageSize) })
  for (const [key, value] of [['location_id', input.locationId], ['start_at', input.startAt], ['end_at', input.endAt], ['currency', input.currency], ['source', input.source]] as const) {
    if (value?.trim()) query.set(key, value.trim())
  }
  return query.toString()
}

export type PrintOrderDetail = PrintOrder & {
  user?: { id: string; username: string }
  store?: { id: string; username: string }
  payment?: { id: string; provider: string; amount: number; currency: string; status: string; external_id?: string }
  print_fulfillments: Array<{ id: string; status: string; target_device_id: string; requested_copies?: number; printed_copies?: number; wasted_copies?: number; last_error?: string }>
  refund_requests: Array<{ id: string; payment_id: string; requested_by: string; approved_by?: string; amount: number; reason: string; status: string; early_refund: boolean; early_acknowledged: boolean; request_key?: string }>
  print_compensations: Array<{ id: string; refund_request_id: string; attempt_id: string; requested_by: string; reason: string; copies: number; status: string }>
  refund_safety_reason?: string
}

export type OrdersResponse = {
  total: number
  page: number
  pageSize: number
  orders: PrintOrder[]
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function normalizeOrderItems(payload: unknown): PrintOrderItem[] {
  if (!Array.isArray(payload)) return []
  return payload.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim()) return []
    const rawImage = isRecord(value.image) ? value.image : undefined
    const image = rawImage && typeof rawImage.id === 'string' && rawImage.id.trim()
      ? { id: rawImage.id.trim(), ...(typeof rawImage.title === 'string' && rawImage.title.trim() ? { title: rawImage.title.trim() } : {}) }
      : undefined
    return [{
      id: value.id.trim(),
      ...(typeof value.image_id === 'string' && value.image_id.trim() ? { image_id: value.image_id.trim() } : {}),
      ...(typeof value.quantity === 'number' ? { quantity: value.quantity } : {}),
      ...(typeof value.size === 'string' && value.size.trim() ? { size: value.size.trim() } : {}),
      ...(image ? { image } : {}),
    }]
  })
}

export function normalizeOrdersResponse(payload: unknown): OrdersResponse {
  if (!isRecord(payload)) return { total: 0, page: 1, pageSize: 20, orders: [] }
  const orders = Array.isArray(payload.orders) ? payload.orders.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim() || typeof value.status !== 'string') return []
    const payment = isRecord(value.payment) && typeof value.payment.currency === 'string' && value.payment.currency.trim() ? { currency: value.payment.currency.trim() } : undefined
    return [{
      id: value.id.trim(),
      status: value.status,
      total_amount: typeof value.total_amount === 'number' ? value.total_amount : 0,
      created_at: typeof value.created_at === 'string' ? value.created_at : '',
      ...(['CNY', 'USD', 'EUR'].includes(String(value.business_currency)) ? { business_currency: String(value.business_currency) } : {}),
      ...(typeof value.shipping_address === 'string' ? { shipping_address: value.shipping_address } : {}),
      ...(payment ? { payment } : {}),
      items: normalizeOrderItems(value.items),
    }]
  }) : []
  return {
    total: typeof payload.total === 'number' && payload.total >= 0 ? payload.total : orders.length,
    page: typeof payload.page === 'number' && payload.page > 0 ? payload.page : 1,
    pageSize: typeof payload.page_size === 'number' && payload.page_size > 0 ? payload.page_size : 20,
    orders,
  }
}

export function normalizeOrderDetail(payload: unknown): PrintOrderDetail | null {
  if (!isRecord(payload) || typeof payload.id !== 'string' || !payload.id.trim() || typeof payload.status !== 'string') return null
  const normalizeActor = (value: unknown): { id: string; username: string } | undefined => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim()) return undefined
    const username = typeof value.username === 'string' && value.username.trim()
      ? value.username.trim()
      : typeof value.email === 'string' ? value.email.trim().split('@')[0] : ''
    return { id: value.id.trim(), username }
  }
  const user = normalizeActor(payload.user)
  const store = normalizeActor(payload.store)
  const payment = isRecord(payload.payment) && typeof payload.payment.id === 'string' && typeof payload.payment.status === 'string'
    ? {
        id: payload.payment.id,
        provider: typeof payload.payment.provider === 'string' ? payload.payment.provider : '',
        amount: typeof payload.payment.amount === 'number' ? payload.payment.amount : 0,
        currency: typeof payload.payment.currency === 'string' ? payload.payment.currency : 'CNY',
        status: payload.payment.status,
        ...(typeof payload.payment.external_id === 'string' && payload.payment.external_id ? { external_id: payload.payment.external_id } : {}),
      }
    : undefined
  const fulfillments = Array.isArray(payload.print_fulfillments) ? payload.print_fulfillments.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || typeof value.status !== 'string') return []
    return [{ id: value.id, status: value.status, target_device_id: typeof value.target_device_id === 'string' ? value.target_device_id : '', ...(typeof value.requested_copies === 'number' ? { requested_copies: value.requested_copies } : {}), ...(typeof value.printed_copies === 'number' ? { printed_copies: value.printed_copies } : {}), ...(typeof value.wasted_copies === 'number' ? { wasted_copies: value.wasted_copies } : {}), ...(typeof value.last_error === 'string' && value.last_error ? { last_error: value.last_error } : {}) }]
  }) : []
  const refunds = Array.isArray(payload.refund_requests) ? payload.refund_requests.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || typeof value.status !== 'string') return []
    return [{ id: value.id, payment_id: typeof value.payment_id === 'string' ? value.payment_id : '', requested_by: typeof value.requested_by === 'string' ? value.requested_by : '', ...(typeof value.approved_by === 'string' && value.approved_by ? { approved_by: value.approved_by } : {}), amount: typeof value.amount === 'number' ? value.amount : 0, reason: typeof value.reason === 'string' ? value.reason : '', status: value.status, early_refund: value.early_refund === true, early_acknowledged: value.early_acknowledged === true, ...(typeof value.request_key === 'string' && value.request_key ? { request_key: value.request_key } : {}) }]
  }) : []
  const compensations = Array.isArray(payload.print_compensations) ? payload.print_compensations.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || typeof value.status !== 'string') return []
    return [{ id: value.id, refund_request_id: typeof value.refund_request_id === 'string' ? value.refund_request_id : '', attempt_id: typeof value.attempt_id === 'string' ? value.attempt_id : '', requested_by: typeof value.requested_by === 'string' ? value.requested_by : '', reason: typeof value.reason === 'string' ? value.reason : '', copies: typeof value.copies === 'number' ? value.copies : 0, status: value.status }]
  }) : []
  return {
    id: payload.id.trim(),
    status: payload.status,
    total_amount: typeof payload.total_amount === 'number' ? payload.total_amount : 0,
    created_at: typeof payload.created_at === 'string' ? payload.created_at : '',
    ...(['CNY', 'USD', 'EUR'].includes(String(payload.business_currency)) ? { business_currency: String(payload.business_currency) } : {}),
    ...(typeof payload.shipping_address === 'string' ? { shipping_address: payload.shipping_address } : {}),
    items: normalizeOrderItems(payload.items),
    ...(user ? { user } : {}),
    ...(store ? { store } : {}),
    ...(payment ? { payment } : {}),
    print_fulfillments: fulfillments,
    refund_requests: refunds,
    print_compensations: compensations,
    ...(typeof payload.refund_safety_reason === 'string' && payload.refund_safety_reason ? { refund_safety_reason: payload.refund_safety_reason } : {}),
  }
}

export function orderStatus(order: Pick<PrintOrder, 'status'>): string {
  return ({
    created: '待处理', paid: '已支付', received: '已接单', processing: '处理中',
    printed: '已打印', shipped: '已发货', delivered: '已送达', cancelled: '已取消',
  } as Record<string, string>)[order.status] ?? '未知状态'
}

export async function getOrderImageViewURL(client: ApiClient, orderId: string, imageId: string): Promise<{ url: string; originalReady: boolean }> {
  const response = await client.get<{ url?: unknown; original_ready?: unknown }>(`/api/v1/orders/${encodeURIComponent(orderId)}/items/${encodeURIComponent(imageId)}/view-url`)
  if (typeof response.url !== 'string') throw new Error('图片地址不可用')
  const value = response.url.trim()
  let parsed: URL
  try { parsed = new URL(value) } catch { throw new Error('图片地址无效') }
  if (!['http:', 'https:'].includes(parsed.protocol) || parsed.username || parsed.password) throw new Error('图片地址无效')
  return { url: value, originalReady: response.original_ready !== false }
}
