export type BillingSummary = {
  plan: string
  status: string
  storageQuota: number
  storageUsed: number
  usagePercent: number
  nextBilling: string
}

export type PaymentRecord = {
  id: string
  order_id: string
  amount: number
  currency: string
  provider: string
  status: string
  created_at: string
  user_email: string
  store_email: string
}

export type PaymentsResponse = {
  total: number
  page: number
  pageSize: number
  payments: PaymentRecord[]
}

export type SettlementQuery = {
  page: number
  pageSize: number
  operatorId?: string
  status?: string
  provider?: string
}

export function createSettlementQuery(params: SettlementQuery): string {
  const query = new URLSearchParams({ page: String(params.page), page_size: String(params.pageSize) })
  if (params.operatorId?.trim()) query.set('tenant_id', params.operatorId.trim())
  if (params.status?.trim()) query.set('status', params.status.trim())
  if (params.provider?.trim()) query.set('provider', params.provider.trim())
  return query.toString()
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function text(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

function number(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0
}

export function normalizeBilling(payload: unknown): BillingSummary {
  if (!isRecord(payload)) return { plan: '', status: '', storageQuota: 0, storageUsed: 0, usagePercent: 0, nextBilling: '' }
  return {
    plan: text(payload.plan), status: text(payload.status), storageQuota: number(payload.storage_quota), storageUsed: number(payload.storage_used),
    usagePercent: number(payload.usage_percent), nextBilling: text(payload.next_billing),
  }
}

export function normalizePayments(payload: unknown): PaymentsResponse {
  if (!isRecord(payload)) return { total: 0, page: 1, pageSize: 20, payments: [] }
  const values = Array.isArray(payload.payments) ? payload.payments : []
  return {
    total: Math.max(0, Math.trunc(number(payload.total))), page: Math.max(1, Math.trunc(number(payload.page)) || 1), pageSize: Math.max(1, Math.trunc(number(payload.page_size)) || 20),
    payments: values.flatMap(value => {
      if (!isRecord(value) || !text(value.id) || !text(value.order_id) || !text(value.status)) return []
      return [{ id: text(value.id), order_id: text(value.order_id), amount: number(value.amount), currency: text(value.currency) || 'CNY', provider: text(value.provider), status: text(value.status), created_at: text(value.created_at), user_email: text(value.user_email), store_email: text(value.store_email) }]
    }),
  }
}

export function paymentProvider(payment: Pick<PaymentRecord, 'provider'>): string {
  return (({ wechat: '微信支付', alipay: '支付宝', paypal: 'PayPal', dummy: '模拟支付' } as Record<string, string>)[payment.provider] ?? payment.provider) || '未知渠道'
}

export function paymentStatus(payment: Pick<PaymentRecord, 'status'>): string {
  return (({ pending: '待支付', success: '已支付', failed: '失败', refunded: '已退款', closed: '已关闭' } as Record<string, string>)[payment.status] ?? payment.status) || '未知状态'
}
