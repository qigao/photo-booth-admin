export type PrintOrder = {
  id: string
  status: string
  total_amount: number
  created_at: string
  shipping_address?: string
  items: unknown[]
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

export function orderStatus(order: Pick<PrintOrder, 'status'>): string {
  return ({
    created: '待处理', paid: '已支付', received: '已接单', processing: '处理中',
    printed: '已打印', shipped: '已发货', delivered: '已送达', cancelled: '已取消',
  } as Record<string, string>)[order.status] ?? '未知状态'
}
