import { ActionButton } from './ActionButton'
import { useEffect, useState, type ReactNode } from 'react'
import type { ApiClient } from './api'
import {
  createDealerOverviewDetailQuery, createDealerOverviewQuery, dealerOverviewPeriodLabel,
  dealerOverviewSourceLabel, dealerOverviewTrendDescription, dealerOverviewUpdatedAtLabel,
  normalizeDealerOverview, platformAnalyticsPath, type DealerOverview, type DealerOverviewDetailTarget,
  type DealerOverviewPeriod,
} from './dealerOverview'
import { operatorPath } from './operators'
import { PlatformOperatorSelect, usePlatformOperators } from './PlatformOperatorSelect'
import { RevenueBarChart } from './RevenueBarChart'

type AnalyticsPageProps = {
  client: ApiClient
  canRead: boolean
  isPlatformAdmin: boolean
  operatorId: string
  deviceId: string
  onNavigate: (path: string) => void
}

type AnalyticsResult = { query: string; revision: number; overview: DealerOverview | null }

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

function Metric({ title, value, children, href, linkLabel }: {
  title: string; value: string; children: ReactNode; href?: string; linkLabel?: string
}) {
  const body = <><h3>{title}</h3><strong className="metric-value">{value}</strong><p>{children}</p></>
  return href
    ? <a className="analytics-card metric-link" href={href} aria-label={linkLabel}>{body}<span className="metric-link-hint">{linkLabel} →</span></a>
    : <article className="analytics-card">{body}</article>
}

export function AnalyticsPage({ client, canRead, isPlatformAdmin, operatorId, deviceId, onNavigate }: AnalyticsPageProps) {
  const [period, setPeriod] = useState<DealerOverviewPeriod>('day')
  const [currency, setCurrency] = useState<DealerOverview['currency']>('CNY')
  const [source, setSource] = useState<'channel' | 'simulation' | ''>('')
  const [revision, setRevision] = useState(0)
  const [result, setResult] = useState<AnalyticsResult | null>(null)
  const directory = usePlatformOperators(client, canRead && isPlatformAdmin)
  const query = createDealerOverviewQuery({
    period, currency,
    ...(isPlatformAdmin ? { operatorId, deviceId, source } : {}),
  })

  useEffect(() => {
    if (!canRead) return
    const request = new AbortController()
    client.get<unknown>(`/api/v1/auth/dealer-overview?${query}`, request.signal).then(response => {
      if (!request.signal.aborted) setResult({ query, revision, overview: normalizeDealerOverview(response) })
    }).catch(() => {
      if (!request.signal.aborted) setResult({ query, revision, overview: null })
    })
    return () => request.abort()
  }, [canRead, client, query, revision])

  if (!canRead) return <section className="page-panel" aria-labelledby="analytics-title">
    <h2 id="analytics-title">经营分析</h2><p className="empty-state">当前角色没有经营分析权限。</p>
  </section>

  const current = result?.query === query && result.revision === revision ? result : null
  const overview = current?.overview
  const loading = current === null
  const operatorComparison = overview?.comparisonLevel === 'operator'
  const comparisonTitle = operatorComparison ? '运营商收入比较' : '设备收入比较'
  const devicesPath = operatorPath('/devices', operatorId)
  const detailHref = (target: DealerOverviewDetailTarget) => {
    if (!overview || isPlatformAdmin) return undefined
    const path = target === 'orders' ? '/bookings' : `/${target}`
    const detailQuery = createDealerOverviewDetailQuery(overview, target)
    return detailQuery ? `${path}?${detailQuery}` : path
  }

  return <section className="page-panel dealer-overview-page" aria-labelledby="analytics-title" aria-busy={loading}>
    <header className="page-heading">
      <h2 id="analytics-title">经营分析</h2>
      <ActionButton type="button" className="secondary-button" onClick={() => setRevision(value => value + 1)} disabled={loading}>刷新分析</ActionButton>
    </header>
    <div className="dealer-overview-controls" role="group" aria-label="经营分析筛选">
      {isPlatformAdmin && <PlatformOperatorSelect value={operatorId} directory={directory} onChange={id => onNavigate(platformAnalyticsPath(id))} />}
      <div className="period-tabs">{(['day', 'week', 'month'] as const).map(value =>
        <ActionButton type="button" className={`period-tab${period === value ? ' selected' : ''}`} aria-pressed={period === value}
          onClick={() => setPeriod(value)} key={value}>{dealerOverviewPeriodLabel(value)}</ActionButton>,
      )}</div>
      <label>币种<select value={currency} onChange={event => setCurrency(event.target.value as DealerOverview['currency'])}>
        <option value="CNY">CNY</option><option value="USD">USD</option><option value="EUR">EUR</option>
      </select></label>
      {isPlatformAdmin && <label>数据源<select value={source} onChange={event => setSource(event.target.value as typeof source)}>
        <option value="">默认数据源</option><option value="channel">渠道交易</option><option value="simulation">模拟交易</option>
      </select></label>}
      {overview && <span className="overview-source">数据源：{dealerOverviewSourceLabel(overview.source)}</span>}
      {overview && <span className="overview-updated">更新时间：<time dateTime={overview.updatedAt || undefined}>{dealerOverviewUpdatedAtLabel(overview.updatedAt)}</time></span>}
    </div>
    {deviceId && <nav className="button-row" aria-label="终端分析导航">
      <a className="secondary-button" href={platformAnalyticsPath(operatorId)}>返回运营商分析</a>
      <a className="secondary-button" href={operatorPath(`/devices/${encodeURIComponent(deviceId)}/data`, operatorId)}>查看设备数据</a>
    </nav>}
    {loading && <div className="analytics-grid" aria-label="正在加载经营分析">{Array.from({ length: 4 }, (_, index) => <div className="analytics-card skeleton" key={index} />)}</div>}
    {current && !overview && <p className="inline-error" role="alert">无法加载当前范围的经营分析，请核对运营商或设备后重试。</p>}
    {overview && <>
      {deviceId && <h3>{overview.comparisons.find(point => point.id === deviceId)?.name ?? deviceId}</h3>}
      <div className="analytics-grid dealer-overview-metrics" aria-label="经营分析指标">
        <Metric title="确认收入" value={money(overview.finance.grossMinor, overview.currency)} href={detailHref('orders')} linkLabel="查看订单明细">
          {overview.finance.paidOrders} 笔订单
        </Metric>
        <Metric title="退款率" value={percent(overview.finance.refundRate)} href={detailHref('settlements')} linkLabel="查看结算明细">
          退款 {money(overview.finance.refundMinor, overview.currency)} · {overview.finance.refundedOrders} 笔订单
        </Metric>
        <Metric title="交易净额" value={money(overview.finance.netMinor, overview.currency)} href={detailHref('settlements')} linkLabel="查看结算明细">
          平均客单 {money(overview.finance.averageOrderMinor, overview.currency)}
        </Metric>
        <Metric title="可营业设备" value={serviceableLabel(overview.devices)} href={detailHref('operations')} linkLabel="查看告警与工单">
          在线 {overview.devices.online} · 离线 {overview.devices.offline} · 故障 {overview.devices.blocked} · 未知 {overview.devices.unknown}
        </Metric>
      </div>
      <div className="analytics-chart-stack">
        <RevenueBarChart title="周期收入比较" timeOnYAxis description={dealerOverviewTrendDescription(overview.period)} currency={overview.currency}
          points={overview.trend.map(point => ({ id: point.label, ...point }))} emptyMessage="当前周期暂无交易。" />
        {!deviceId && <RevenueBarChart title={comparisonTitle}
          description={operatorComparison ? '各运营商的确认收入和退款' : '各设备的确认收入和退款'}
          currency={overview.currency} points={overview.comparisons.map(point => ({
            id: point.id, label: point.name, grossMinor: point.grossMinor, refundMinor: point.refundMinor,
          }))} />}
      </div>
      {isPlatformAdmin && !deviceId && overview.comparisons.length > 0 && <div className="table-scroll">
        <table className="legacy-table">
          <caption className="sr-only">{operatorComparison ? '运营商经营数据' : '设备经营数据'}</caption>
          <thead><tr><th scope="col">{operatorComparison ? '运营商' : '设备'}</th><th scope="col">确认收入</th>
            <th scope="col">退款</th><th scope="col">已支付订单</th><th scope="col">设备状态</th><th scope="col">查看</th>
          </tr></thead>
          <tbody>{overview.comparisons.map(point => <tr key={point.id}>
            <th scope="row"><a className="device-link" href={operatorComparison ? platformAnalyticsPath(point.id) : platformAnalyticsPath(operatorId, point.id)}>{point.name}</a></th>
            <td>{money(point.grossMinor, overview.currency)}</td><td>{money(point.refundMinor, overview.currency)}</td><td>{point.paidOrders}</td>
            <td>在线 {point.online} · 离线 {point.offline} · 故障 {point.blocked} · 未知 {point.unknown}</td>
            <td><a className="text-button" href={operatorComparison ? operatorPath('/devices', point.id) :
              operatorPath(`/devices/${encodeURIComponent(point.id)}/data`, operatorId)}>{operatorComparison ? '设备列表' : '设备数据'}</a></td>
          </tr>)}</tbody>
        </table>
      </div>}
      {!deviceId && <div className="button-row dealer-overview-links">
        {!isPlatformAdmin && <><a className="secondary-button" href={detailHref('orders')}>查看订单明细</a>
          <a className="secondary-button" href={detailHref('settlements')}>查看结算</a>
          <a className="secondary-button" href={detailHref('operations')}>查看告警与工单</a></>}
        <a className="secondary-button" href={devicesPath}>查看设备数据</a>
      </div>}
    </>}
  </section>
}
