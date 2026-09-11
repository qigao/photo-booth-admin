export type PrintOrder = {
  id: string
  status: string
  total_amount: number
  created_at: string
  shipping_address?: string
  items: unknown[]
}

export type PrintOrderDetail = PrintOrder & {
  user?: { id: string; username: string }
  store?: { id: string; username: string }
  payment?: { id: string; provider: string; amount: number; currency: string; status: string; external_id?: string }
  print_fulfillments: Array<{ id: string; status: string; target_device_id: string; last_error?: string }>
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

export function normalizeOrdersResponse(payload: unknown): OrdersResponse {
  if (!isRecord(payload)) return { total: 0, page: 1, pageSize: 20, orders: [] }
  const orders = Array.isArray(payload.orders) ? payload.orders.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim() || typeof value.status !== 'string') return []
    return [{
      id: value.id.trim(),
      status: value.status,
      total_amount: typeof value.total_amount === 'number' ? value.total_amount : 0,
      created_at: typeof value.created_at === 'string' ? value.created_at : '',
      ...(typeof value.shipping_address === 'string' ? { shipping_address: value.shipping_address } : {}),
      items: Array.isArray(value.items) ? value.items : [],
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
    return [{ id: value.id, status: value.status, target_device_id: typeof value.target_device_id === 'string' ? value.target_device_id : '', ...(typeof value.last_error === 'string' && value.last_error ? { last_error: value.last_error } : {}) }]
  }) : []
  return {
    id: payload.id.trim(),
    status: payload.status,
    total_amount: typeof payload.total_amount === 'number' ? payload.total_amount : 0,
    created_at: typeof payload.created_at === 'string' ? payload.created_at : '',
    ...(typeof payload.shipping_address === 'string' ? { shipping_address: payload.shipping_address } : {}),
    items: Array.isArray(payload.items) ? payload.items : [],
    ...(user ? { user } : {}),
    ...(store ? { store } : {}),
    ...(payment ? { payment } : {}),
    print_fulfillments: fulfillments,
  }
}

export function orderStatus(order: Pick<PrintOrder, 'status'>): string {
  return ({
    created: '待处理', paid: '已支付', received: '已接单', processing: '处理中',
    printed: '已打印', shipped: '已发货', delivered: '已送达', cancelled: '已取消',
  } as Record<string, string>)[order.status] ?? '未知状态'
}
