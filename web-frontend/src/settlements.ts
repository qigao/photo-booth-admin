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

export type SettlementStatus = 'draft' | 'reviewed' | 'payable' | 'paid' | 'simulated_paid' | 'settled_zero'
export type SettlementTotals = {
  gross_minor: number
  refund_minor: number
  net_minor: number
  fees_minor: number
  platform_minor: number
  adjustment_minor: number
  due_minor: number
  pending_minor: number
  paid_minor: number
  simulated_paid_minor: number
}
export type SettlementEntry = { id: string; order_id: string; evidence_id: string; kind: string; amount_minor: number; currency: string; occurred_at: string; fee_minor: number; platform_minor: number; due_minor: number }
export type SettlementPayment = { direction: string; request_key: string; reference: string; reason: string; actor_id: string; at: string; amount_minor: number; currency: string; received_at: string; verified_by?: string; verified_at?: string; verification_reason?: string; rejected_by?: string; rejected_at?: string; rejection_reason?: string }
export type SettlementBill = { id: string; operator_id: string; location_id: string; currency: string; source: 'channel' | 'simulation'; from: string; to: string; request_key: string; status: SettlementStatus; creator_id: string; reviewer_id?: string; reviewed_at?: string; created_at: string; entries: SettlementEntry[]; totals: SettlementTotals; payment?: SettlementPayment | null }
export type SettlementCase = { id: string; location_id: string; order_id: string; source: string; currency: string; type: string; description: string; status: 'open' | 'submitted' | 'resolved'; opened_by: string; resolved_by?: string; created_at: string }
export type SettlementsResponse = { bills: SettlementBill[]; total: number; page: number; page_size: number; cases: SettlementCase[]; cases_total: number; cases_page: number; cases_page_size: number }

export type SettlementQuery = {
  page: number
  pageSize: number
  operatorId?: string
  status?: string
  provider?: string
  source?: string
  currency?: string
  locationId?: string
  startAt?: string
  endAt?: string
}

export type SettlementScope = Pick<SettlementQuery, 'operatorId' | 'locationId' | 'source' | 'currency' | 'startAt' | 'endAt'>

export function settlementScopeFromSearch(search: string): SettlementScope {
  const params = new URLSearchParams(search)
  const value = (key: string) => {
    const item = params.get(key)?.trim()
    return item || undefined
  }
  return { operatorId: value('operator_id') ?? value('tenant_id'), locationId: value('location_id'), source: value('source'), currency: value('currency'), startAt: value('start_at'), endAt: value('end_at') }
}

export function createSettlementQuery(params: SettlementQuery): string {
  const query = new URLSearchParams({ page: String(params.page), page_size: String(params.pageSize) })
  if (params.operatorId?.trim()) query.set('tenant_id', params.operatorId.trim())
  if (params.status?.trim()) query.set('status', params.status.trim())
  if (params.provider?.trim()) query.set('provider', params.provider.trim())
  if (params.source?.trim()) query.set('source', params.source.trim())
  if (params.currency?.trim()) query.set('currency', params.currency.trim())
  if (params.locationId?.trim()) query.set('location_id', params.locationId.trim())
  if (params.startAt?.trim()) query.set('start_at', params.startAt.trim())
  if (params.endAt?.trim()) query.set('end_at', params.endAt.trim())
  return query.toString()
}

export function normalizeSettlement(value: unknown): SettlementsResponse {
  if (!isRecord(value)) return { bills: [], total: 0, page: 1, page_size: 20, cases: [], cases_total: 0, cases_page: 1, cases_page_size: 20 }
  const bills = Array.isArray(value.bills) ? value.bills.flatMap(normalizeSettlementBill) : []
  const cases = Array.isArray(value.cases) ? value.cases.flatMap(item => isRecord(item) && text(item.id) ? [{ id: text(item.id), location_id: text(item.location_id), order_id: text(item.order_id), source: text(item.source), currency: text(item.currency), type: text(item.type), description: text(item.description), status: (text(item.status) || 'open') as SettlementCase['status'], opened_by: text(item.opened_by), resolved_by: text(item.resolved_by), created_at: text(item.created_at) }] : []) : []
  return { bills, total: Math.max(0, Math.trunc(number(value.total))), page: Math.max(1, Math.trunc(number(value.page)) || 1), page_size: Math.max(1, Math.trunc(number(value.page_size)) || 20), cases, cases_total: Math.max(0, Math.trunc(number(value.cases_total)) || cases.length), cases_page: Math.max(1, Math.trunc(number(value.cases_page)) || 1), cases_page_size: Math.max(1, Math.trunc(number(value.cases_page_size)) || 20) }
}

function settlementTotals(value: unknown): SettlementTotals {
  const source = isRecord(value) ? value : {}
  const result = (key: keyof SettlementTotals) => Math.trunc(number(source[key]))
  return { gross_minor: result('gross_minor'), refund_minor: result('refund_minor'), net_minor: result('net_minor'), fees_minor: result('fees_minor'), platform_minor: result('platform_minor'), adjustment_minor: result('adjustment_minor'), due_minor: result('due_minor'), pending_minor: result('pending_minor'), paid_minor: result('paid_minor'), simulated_paid_minor: result('simulated_paid_minor') }
}

function normalizeSettlementBill(value: unknown): SettlementBill[] {
  if (!isRecord(value) || !text(value.id) || !text(value.status)) return []
  const entries = Array.isArray(value.entries) ? value.entries.flatMap(item => isRecord(item) && text(item.id) ? [{ id: text(item.id), order_id: text(item.order_id), evidence_id: text(item.evidence_id), kind: text(item.kind), amount_minor: Math.trunc(number(item.amount_minor)), currency: text(item.currency) || 'CNY', occurred_at: text(item.occurred_at), fee_minor: Math.trunc(number(item.fee_minor)), platform_minor: Math.trunc(number(item.platform_minor)), due_minor: Math.trunc(number(item.due_minor)) }] : []) : []
  const payment = isRecord(value.payment) ? { direction: text(value.payment.direction), request_key: text(value.payment.request_key), reference: text(value.payment.reference), reason: text(value.payment.reason), actor_id: text(value.payment.actor_id), at: text(value.payment.at), amount_minor: Math.trunc(number(value.payment.amount_minor)), currency: text(value.payment.currency), received_at: text(value.payment.received_at), verified_by: text(value.payment.verified_by), verified_at: text(value.payment.verified_at), verification_reason: text(value.payment.verification_reason), rejected_by: text(value.payment.rejected_by), rejected_at: text(value.payment.rejected_at), rejection_reason: text(value.payment.rejection_reason) } : null
  return [{ id: text(value.id), operator_id: text(value.operator_id || value.tenant_id), location_id: text(value.location_id), currency: text(value.currency) || 'CNY', source: (text(value.source) || 'channel') as SettlementBill['source'], from: text(value.from), to: text(value.to), request_key: text(value.request_key), status: text(value.status) as SettlementStatus, creator_id: text(value.creator_id), reviewer_id: text(value.reviewer_id), reviewed_at: text(value.reviewed_at), created_at: text(value.created_at), entries, totals: settlementTotals(value.totals), payment }]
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
