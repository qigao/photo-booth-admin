import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeBilling, normalizePayments, paymentProvider, paymentStatus, createSettlementQuery, type BillingSummary, type PaymentsResponse } from './settlements'
import { normalizeOperatorsResponse, type Operator } from './operators'

type SettlementsPageProps = { client: ApiClient; canRead: boolean; isPlatformAdmin: boolean }

const statuses = [
  { value: '', label: '全部状态' },
  { value: 'pending', label: '待支付' },
  { value: 'success', label: '已支付' },
  { value: 'failed', label: '失败' },
  { value: 'refunded', label: '已退款' },
  { value: 'closed', label: '已关闭' },
]

const providers = [
  { value: '', label: '全部渠道' },
  { value: 'wechat', label: '微信支付' },
  { value: 'alipay', label: '支付宝' },
  { value: 'paypal', label: 'PayPal' },
  { value: 'dummy', label: '模拟支付' },
]

function emptyPayments(): PaymentsResponse { return { total: 0, page: 1, pageSize: 20, payments: [] } }

function formatAmount(amount: number, currency: string): string {
  try { return new Intl.NumberFormat('zh-CN', { style: 'currency', currency }).format(amount) } catch { return `${currency} ${amount.toFixed(2)}` }
}

function formatBytes(value: number): string {
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KB`
  if (value < 1024 * 1024 * 1024) return `${(value / 1024 / 1024).toFixed(1)} MB`
  return `${(value / 1024 / 1024 / 1024).toFixed(1)} GB`
}

export function SettlementsPage({ client, canRead, isPlatformAdmin }: SettlementsPageProps) {
  const [billing, setBilling] = useState<BillingSummary>(() => normalizeBilling(null))
  const [payments, setPayments] = useState<PaymentsResponse>(emptyPayments)
  const [operators, setOperators] = useState<Operator[]>([])
  const [operatorId, setOperatorId] = useState('')
  const [operatorLoading, setOperatorLoading] = useState(isPlatformAdmin)
  const [status, setStatus] = useState('')
  const [provider, setProvider] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!canRead || isPlatformAdmin && !operatorId) { setLoading(false); return }
    let cancelled = false
    setLoading(true)
    setError('')
    const query = createSettlementQuery({ page: payments.page, pageSize: payments.pageSize, operatorId: isPlatformAdmin ? operatorId : undefined, status, provider })
    const billingQuery = isPlatformAdmin ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''
    Promise.all([client.get<unknown>(`/api/v1/billing/tenant${billingQuery}`), client.get<unknown>(`/api/v1/payments/history/tenant?${query}`)]).then(([billingResponse, paymentResponse]) => {
      if (cancelled) return
      setBilling(normalizeBilling(billingResponse))
      setPayments(normalizePayments(paymentResponse))
    }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError ? cause.message : '结算数据暂不可用，请稍后重试')
    }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [canRead, client, isPlatformAdmin, operatorId, payments.page, payments.pageSize, provider, status])

  useEffect(() => {
    if (!canRead || !isPlatformAdmin) { setOperatorLoading(false); return }
    setOperatorLoading(true)
    client.get<unknown>('/api/v1/operator/distributors').then(response => {
      const values = normalizeOperatorsResponse(response)
      setOperators(values)
      setOperatorId(current => current && values.some(operator => operator.id === current) ? current : values[0]?.id ?? '')
    }).catch(cause => setError(cause instanceof ApiError ? cause.message : '运营商列表暂不可用')).finally(() => setOperatorLoading(false))
  }, [canRead, client, isPlatformAdmin])

  const pageCount = Math.max(1, Math.ceil(payments.total / payments.pageSize))
  if (!canRead) return <section className="page-panel" aria-labelledby="settlements-title"><div className="section-heading"><div><p className="eyebrow">DEALER FINANCE</p><h2 id="settlements-title">结算</h2></div></div><p className="empty-state">当前角色没有结算查看权限。</p></section>

  return <section className="page-panel" aria-labelledby="settlements-title" aria-busy={loading || operatorLoading}>
    <div className="section-heading"><div><p className="eyebrow">DEALER FINANCE</p><h2 id="settlements-title">结算</h2></div><span>{payments.total} 条支付流水</span></div>
    <p className="page-description">以下数据来自 Go 支付与账单接口。平台管理员需先选择运营商；支付流水不会被误标为 legacy 的账单复核状态。</p>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {isPlatformAdmin && <label className="configuration-scope" htmlFor="settlement-operator">运营商<select id="settlement-operator" value={operatorId} onChange={event => { setOperatorId(event.target.value); setPayments(current => ({ ...current, page: 1 })); setBilling(normalizeBilling(null)) }} required><option value="">请选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
    {isPlatformAdmin && !operatorId ? <p className="empty-state">请选择运营商后查看账单和支付流水。</p> : <>
    <div className="analytics-grid" aria-label="运营商账单概览"><article className="analytics-card"><h3>套餐</h3><strong className="metric-value">{billing.plan || '未配置'}</strong><p>{billing.status || '状态未知'}</p></article><article className="analytics-card"><h3>存储用量</h3><strong className="metric-value">{formatBytes(billing.storageUsed)}</strong><p>配额 {formatBytes(billing.storageQuota)} · {billing.usagePercent.toFixed(1)}%</p></article><article className="analytics-card"><h3>下次账期</h3><strong className="metric-value">{billing.nextBilling ? new Date(billing.nextBilling).toLocaleDateString('zh-CN') : '未提供'}</strong><p>账期由 Go 后端计算</p></article></div>
    <div className="device-filters settlement-filters"><label>支付状态<select className="filter-select" value={status} onChange={event => { setStatus(event.target.value); setPayments(current => ({ ...current, page: 1 })) }}>{statuses.map(option => <option value={option.value} key={option.value}>{option.label}</option>)}</select></label><label>支付渠道<select className="filter-select" value={provider} onChange={event => { setProvider(event.target.value); setPayments(current => ({ ...current, page: 1 })) }}>{providers.map(option => <option value={option.value} key={option.value}>{option.label}</option>)}</select></label></div>
    {loading ? <div className="operator-table-skeleton skeleton" aria-label="正在加载支付流水" /> : payments.payments.length === 0 ? <p className="empty-state">当前筛选没有支付流水。</p> : <div className="table-scroll"><table className="legacy-table settlement-table"><caption className="sr-only">支付流水</caption><thead><tr><th scope="col">支付记录</th><th scope="col">订单</th><th scope="col">金额</th><th scope="col">渠道</th><th scope="col">状态</th><th scope="col">时间</th></tr></thead><tbody>{payments.payments.map(payment => <tr key={payment.id}><th scope="row"><strong>{payment.id}</strong><small>{payment.user_email || '客户账号未提供'}</small></th><td>{payment.order_id}</td><td>{formatAmount(payment.amount, payment.currency)}</td><td>{paymentProvider(payment)}</td><td><span className="status-badge online">{paymentStatus(payment)}</span></td><td>{payment.created_at ? new Date(payment.created_at).toLocaleString('zh-CN') : '时间未知'}</td></tr>)}</tbody></table></div>}
    <nav className="pagination" aria-label="支付流水分页"><button type="button" className="secondary-button" disabled={loading || payments.page <= 1} onClick={() => setPayments(current => ({ ...current, page: current.page - 1 }))}>上一页</button><span>第 {payments.page} / {pageCount} 页</span><button type="button" className="secondary-button" disabled={loading || payments.page >= pageCount} onClick={() => setPayments(current => ({ ...current, page: current.page + 1 }))}>下一页</button></nav>
    </>}
  </section>
}
