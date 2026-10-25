import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { createDealerOverviewDetailQuery, createDealerOverviewQuery, dealerOverviewPeriodLabel, dealerOverviewSourceLabel, dealerOverviewTrendDescription, dealerOverviewUpdatedAtLabel, normalizeDealerOverview, type DealerOverview, type DealerOverviewDetailTarget, type DealerOverviewPeriod } from './dealerOverview'
import { useOperatorScope } from './OperatorScopeContext'
import { RevenueBarChart } from './RevenueBarChart'

type AnalyticsPageProps = { client: ApiClient; canRead: boolean; isPlatformAdmin: boolean }

const emptyOverview: DealerOverview = normalizeDealerOverview(null)

function money(minor: number | null, currency: DealerOverview['currency']): string {
  if (minor === null) return '未知'
  return new Intl.NumberFormat('zh-CN', { style: 'currency', currency }).format(minor / 100)
}

function percent(value: number | null): string {
  return value === null ? '0%' : `${(value * 100).toFixed(1)}%`
}

function serviceableLabel(devices: DealerOverview['devices']): string {
  return devices.known > 0 ? `${devices.serviceable} / ${devices.known}` : '0'
}

export function AnalyticsPage({ client, canRead, isPlatformAdmin }: AnalyticsPageProps) {
  const [period, setPeriod] = useState<DealerOverviewPeriod>('day')
  const [currency, setCurrency] = useState<DealerOverview['currency']>('CNY')
  const { operatorId } = useOperatorScope()
  const [overview, setOverview] = useState<DealerOverview>(emptyOverview)
  const [loading, setLoading] = useState(canRead)
  const [error, setError] = useState('')

  const load = () => {
    if (!canRead) {
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    let cancelled = false
    const query = createDealerOverviewQuery({ period, currency, operatorId: isPlatformAdmin ? operatorId : undefined })
    client.get<unknown>(`/api/v1/auth/dealer-overview?${query}`).then(response => { if (!cancelled) setOverview(normalizeDealerOverview(response)) }).catch(() => { if (!cancelled) setError('经营分析暂不可用，请稍后重试') }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }

  useEffect(() => { const cancel = load(); return typeof cancel === 'function' ? cancel : undefined }, [canRead, client, period, currency, isPlatformAdmin, operatorId])

  const detailHref = (target: DealerOverviewDetailTarget, locationId?: string) => {
    const path = target === 'orders' ? '/bookings' : `/${target}`
    const query = createDealerOverviewDetailQuery(overview, target, { operatorId: isPlatformAdmin ? operatorId : undefined, locationId })
    return query ? `${path}?${query}` : path
  }
  if (!canRead) return <section className="page-panel" aria-labelledby="analytics-title"><div className="section-heading"><div><p className="eyebrow">ANALYTICS</p><h2 id="analytics-title">经营分析</h2></div></div><p className="empty-state">当前角色没有经营分析权限。</p></section>

  return <section className="page-panel dealer-overview-page" aria-labelledby="analytics-title" aria-busy={loading}>
    <header className="page-heading"><div><p className="eyebrow">ANALYTICS</p><h2 id="analytics-title">经营分析</h2><p className="page-description">平台范围按运营商比较；进入单个运营商后按设备比较。订单、照片和设备历史仍在专用页面查看。</p></div><ActionButton type="button" className="secondary-button" onClick={load} disabled={loading}>刷新分析</ActionButton></header>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="dealer-overview-controls" role="group" aria-label="经营分析周期"><div className="period-tabs">{(['day', 'week', 'month'] as DealerOverviewPeriod[]).map(value => <ActionButton type="button" className={`period-tab${period === value ? ' selected' : ''}`} aria-pressed={period === value} onClick={() => setPeriod(value)} disabled={loading} key={value}>{dealerOverviewPeriodLabel(value)}</ActionButton>)}</div><label>币种<select value={currency} onChange={event => setCurrency(event.target.value as DealerOverview['currency'])} disabled={loading}><option value="CNY">CNY</option><option value="USD">USD</option><option value="EUR">EUR</option></select></label><span className="overview-source">数据源：{dealerOverviewSourceLabel(overview.source)}</span><span className="overview-updated">更新时间：<time dateTime={overview.updatedAt || undefined}>{dealerOverviewUpdatedAtLabel(overview.updatedAt)}</time></span></div>
    {loading ? <div className="analytics-grid" aria-label="正在加载经营分析">{Array.from({ length: 4 }, (_, index) => <div className="analytics-card skeleton" key={index} />)}</div> : <>
      <div className="analytics-grid dealer-overview-metrics" aria-label="经营分析指标"><a className="analytics-card metric-link" href={detailHref('orders')} aria-label="查看当前范围订单明细"><h3>确认收入</h3><strong className="metric-value">{money(overview.finance.grossMinor, overview.currency)}</strong><p>{overview.finance.paidOrders} 笔订单 · {dealerOverviewSourceLabel(overview.source)}</p><span className="metric-link-hint">查看订单明细 →</span></a><a className="analytics-card metric-link" href={detailHref('settlements')} aria-label="查看当前范围结算明细"><h3>退款率</h3><strong className="metric-value">{percent(overview.finance.refundRate)}</strong><p>退款 {money(overview.finance.refundMinor, overview.currency)} · {overview.finance.refundedOrders} 笔订单</p><span className="metric-link-hint">查看结算明细 →</span></a><a className="analytics-card metric-link" href={detailHref('settlements')} aria-label="查看当前范围结算明细"><h3>净收（不是利润）</h3><strong className="metric-value">{money(overview.finance.netMinor, overview.currency)}</strong><p>平均客单 {money(overview.finance.averageOrderMinor, overview.currency)}</p><span className="metric-link-hint">查看结算明细 →</span></a><a className="analytics-card metric-link" href={detailHref('operations')} aria-label="查看当前范围告警与工单"><h3>可营业设备</h3><strong className="metric-value">{serviceableLabel(overview.devices)}</strong><p>已知设备 · 在线 {overview.devices.online} · 离线 {overview.devices.offline} · 故障 {overview.devices.blocked} · 未知 {overview.devices.unknown}</p><span className="metric-link-hint">查看运维明细 →</span></a></div>
      <div className="analytics-chart-stack"><RevenueBarChart title="周期收入比较" description={dealerOverviewTrendDescription(overview.period)} currency={overview.currency} points={overview.trend.map(point => ({ id: point.label, label: point.label, grossMinor: point.grossMinor, refundMinor: point.refundMinor }))} emptyMessage="当前周期暂无交易。" /><RevenueBarChart title={overview.comparisonLevel === 'operator' ? '运营商收入比较' : '设备收入比较'} description={overview.comparisonLevel === 'operator' ? '平台管理员按运营商比较确认收入和退款。' : '当前运营商只按设备比较确认收入和退款。'} currency={overview.currency} points={overview.comparisons.map(point => ({ id: point.id, label: point.name, grossMinor: point.grossMinor, refundMinor: point.refundMinor }))} /></div>
      <div className="button-row dealer-overview-links"><a className="secondary-button" href={detailHref('orders')}>查看订单明细</a><a className="secondary-button" href={detailHref('settlements')}>查看结算</a><a className="secondary-button" href={detailHref('operations')}>查看告警与工单</a><a className="secondary-button" href="/devices">查看设备数据</a></div>
    </>}
  </section>
}
