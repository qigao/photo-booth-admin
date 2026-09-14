import { useEffect, useMemo, useState } from 'react'
import type { ApiClient } from './api'
import { createDealerOverviewDetailQuery, createDealerOverviewQuery, dealerOverviewPeriodLabel, dealerOverviewSourceLabel, dealerOverviewUpdatedAtLabel, hasTrendActivity, normalizeDealerOverview, type DealerOverview, type DealerOverviewDetailTarget, type DealerOverviewPeriod } from './dealerOverview'
import { normalizeOperatorsResponse, type Operator } from './operators'

type DealerOverviewPageProps = { client: ApiClient; canRead: boolean; isPlatformAdmin: boolean }

const emptyOverview: DealerOverview = normalizeDealerOverview(null)

function money(minor: number | null, currency: DealerOverview['currency']): string {
  if (minor === null) return '未知'
  return new Intl.NumberFormat('zh-CN', { style: 'currency', currency }).format(minor / 100)
}

function percent(value: number | null): string {
  return value === null ? '未知' : `${(value * 100).toFixed(1)}%`
}

function serviceableLabel(devices: DealerOverview['devices']): string {
  return devices.known > 0 ? `${devices.serviceable} / ${devices.known}` : '未知'
}

function maxTrendValue(overview: DealerOverview): number {
  return Math.max(1, ...overview.trend.flatMap(point => [point.grossMinor, point.refundMinor]))
}

export function DealerOverviewPage({ client, canRead, isPlatformAdmin }: DealerOverviewPageProps) {
  const [period, setPeriod] = useState<DealerOverviewPeriod>('day')
  const [currency, setCurrency] = useState<DealerOverview['currency']>('CNY')
  const [operators, setOperators] = useState<Operator[]>([])
  const [operatorId, setOperatorId] = useState('')
  const [operatorLoading, setOperatorLoading] = useState(isPlatformAdmin && canRead)
  const [overview, setOverview] = useState<DealerOverview>(emptyOverview)
  const [loading, setLoading] = useState(canRead)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!canRead || !isPlatformAdmin) {
      setOperatorLoading(false)
      return
    }
    let cancelled = false
    setOperatorLoading(true)
    client.get<unknown>('/api/v1/operator/distributors').then(response => {
      if (cancelled) return
      const values = normalizeOperatorsResponse(response)
      setOperators(values)
      setOperatorId(current => current && values.some(item => item.id === current) ? current : values[0]?.id ?? '')
    }).catch(() => {
      if (!cancelled) setError('运营商列表暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setOperatorLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client, isPlatformAdmin])

  const load = () => {
    if (!canRead || isPlatformAdmin && !operatorId) {
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    let cancelled = false
    const query = createDealerOverviewQuery({ period, currency, operatorId: isPlatformAdmin ? operatorId : undefined })
    client.get<unknown>(`/api/v1/auth/dealer-overview?${query}`).then(response => { if (!cancelled) setOverview(normalizeDealerOverview(response)) }).catch(() => { if (!cancelled) setError('经营概览暂不可用，请稍后重试') }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }

  useEffect(() => { const cancel = load(); return typeof cancel === 'function' ? cancel : undefined }, [canRead, client, period, currency, isPlatformAdmin, operatorId])

  const trendMaximum = useMemo(() => maxTrendValue(overview), [overview])
  const detailHref = (target: DealerOverviewDetailTarget, locationId?: string) => {
    const path = target === 'orders' ? '/bookings' : `/${target}`
    const query = createDealerOverviewDetailQuery(overview, target, { operatorId: isPlatformAdmin ? operatorId : undefined, locationId })
    return query ? `${path}?${query}` : path
  }
  if (!canRead) return <section className="page-panel" aria-labelledby="dealer-overview-title"><div className="section-heading"><div><p className="eyebrow">DEALER OVERVIEW</p><h2 id="dealer-overview-title">经营概览</h2></div></div><p className="empty-state">当前角色没有经营概览权限。</p></section>

  return <section className="page-panel dealer-overview-page" aria-labelledby="dealer-overview-title" aria-busy={loading || operatorLoading}>
    <header className="page-heading"><div><p className="eyebrow">DEALER OVERVIEW</p><h2 id="dealer-overview-title">经营概览</h2><p className="page-description">收入、退款和设备状态由后端按当前运营商范围聚合；详细订单、结算和运维记录仍在各自页面。</p></div><button type="button" className="secondary-button" onClick={load} disabled={loading}>刷新概览</button></header>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {isPlatformAdmin && <label className="configuration-scope" htmlFor="dealer-overview-operator">运营商<select id="dealer-overview-operator" value={operatorId} onChange={event => setOperatorId(event.target.value)} disabled={operatorLoading} required><option value="">请选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
    {isPlatformAdmin && !operatorId ? <p className="empty-state">请选择运营商后查看经营概览。</p> : <>
    <div className="dealer-overview-controls" role="group" aria-label="经营概览周期"><div className="period-tabs">{(['day', 'week', 'month'] as DealerOverviewPeriod[]).map(value => <button type="button" className={`period-tab${period === value ? ' selected' : ''}`} aria-pressed={period === value} onClick={() => setPeriod(value)} disabled={loading} key={value}>{dealerOverviewPeriodLabel(value)}</button>)}</div><label>币种<select value={currency} onChange={event => setCurrency(event.target.value as DealerOverview['currency'])} disabled={loading}><option value="CNY">CNY</option><option value="USD">USD</option><option value="EUR">EUR</option></select></label><span className="overview-source">数据源：{dealerOverviewSourceLabel(overview.source)}</span><span className="overview-updated">更新时间：<time dateTime={overview.updatedAt || undefined}>{dealerOverviewUpdatedAtLabel(overview.updatedAt)}</time></span></div>
    {loading ? <div className="analytics-grid" aria-label="正在加载经营概览">{Array.from({ length: 4 }, (_, index) => <div className="analytics-card skeleton" key={index} />)}</div> : <>
      <div className="analytics-grid dealer-overview-metrics" aria-label="经营概览指标"><a className="analytics-card metric-link" href={detailHref('orders')} aria-label="查看当前范围订单明细"><h3>确认收入</h3><strong className="metric-value">{money(overview.finance.grossMinor, overview.currency)}</strong><p>{overview.finance.paidOrders} 笔支付 · 后端{dealerOverviewSourceLabel(overview.source)}</p><span className="metric-link-hint">查看订单明细 →</span></a><a className="analytics-card metric-link" href={detailHref('settlements')} aria-label="查看当前范围结算明细"><h3>退款</h3><strong className="metric-value">{money(overview.finance.refundMinor, overview.currency)}</strong><p>{overview.finance.refundedOrders} 笔订单 · 退款率 {percent(overview.finance.refundRate)}</p><span className="metric-link-hint">查看结算明细 →</span></a><a className="analytics-card metric-link" href={detailHref('settlements')} aria-label="查看当前范围结算明细"><h3>净收（不是利润）</h3><strong className="metric-value">{money(overview.finance.netMinor, overview.currency)}</strong><p>平均客单 {money(overview.finance.averageOrderMinor, overview.currency)}</p><span className="metric-link-hint">查看结算明细 →</span></a><a className="analytics-card metric-link" href={detailHref('operations')} aria-label="查看当前范围告警与工单"><h3>可营业设备</h3><strong className="metric-value">{serviceableLabel(overview.devices)}</strong><p>已知设备 · 在线 {overview.devices.online} · 离线 {overview.devices.offline} · 故障 {overview.devices.blocked} · 未知 {overview.devices.unknown}</p><span className="metric-link-hint">查看运维明细 →</span></a></div>
      <div className="analytics-grid"><article className="analytics-card"><div className="section-heading"><div><h3>收入与退款趋势</h3><p className="page-description">按{dealerOverviewPeriodLabel(overview.period)}查看后端确认金额。</p></div></div>{!hasTrendActivity(overview) ? <div className="empty-state compact"><strong>当前周期还没有交易</strong><span>产生首笔支付后，这里会显示收入与退款趋势。</span></div> : <ul className="dealer-trend-list">{overview.trend.map(point => <li key={point.label}><div className="dealer-trend-label"><span>{point.label}</span><small>收 {money(point.grossMinor, overview.currency)} · 退 {money(point.refundMinor, overview.currency)}</small></div><div className="dealer-trend-bars" aria-label={`${point.label} 收入 ${money(point.grossMinor, overview.currency)}，退款 ${money(point.refundMinor, overview.currency)}`}><span className="dealer-trend-gross" style={{ width: `${Math.round((point.grossMinor / trendMaximum) * 100)}%` }} /><span className="dealer-trend-refund" style={{ width: `${Math.round((point.refundMinor / trendMaximum) * 100)}%` }} /></div></li>)}</ul>}</article><article className="analytics-card"><div className="section-heading"><div><h3>门店比较</h3><p className="page-description">按收入排序，净收不代表利润。</p></div></div>{overview.locations.length === 0 ? <p className="empty-state compact">当前范围没有门店收入。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">门店收入比较</caption><thead><tr><th scope="col">门店</th><th scope="col">收入</th><th scope="col">退款</th><th scope="col">净收</th><th scope="col">可营业</th><th scope="col">明细</th></tr></thead><tbody>{overview.locations.map(location => <tr key={location.locationId}><th scope="row">{location.name}<small>{location.paidOrders} 笔 · {location.earningDevices} 台</small></th><td>{money(location.grossMinor, overview.currency)}</td><td>{money(location.refundMinor, overview.currency)}</td><td>{money(location.netMinor, overview.currency)}</td><td>{location.serviceableRate === null ? '未知' : `${(location.serviceableRate * 100).toFixed(1)}% (${location.serviceable}/${location.known})`}</td><td><div className="button-row"><a className="text-button" href={detailHref('orders', location.locationId)}>订单</a><a className="text-button" href={detailHref('settlements', location.locationId)}>结算</a><a className="text-button" href={detailHref('operations', location.locationId)}>运维</a></div></td></tr>)}</tbody></table></div>}</article></div>
      <div className="button-row dealer-overview-links"><a className="secondary-button" href={detailHref('orders')}>查看订单明细</a><a className="secondary-button" href={detailHref('settlements')}>查看结算</a><a className="secondary-button" href={detailHref('operations')}>查看告警与工单</a></div>
    </>}
    </>}
  </section>
}
