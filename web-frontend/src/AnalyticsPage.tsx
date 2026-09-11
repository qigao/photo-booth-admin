import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { normalizeAnalyticsResponse, type AnalyticsPoint, type AnalyticsReport } from './analytics'

type AnalyticsPageProps = { client: ApiClient; canRead: boolean }

function maxValue(points: AnalyticsPoint[]): number {
  return Math.max(1, ...points.map(point => point.value))
}

function BarList({ points, emptyLabel }: { points: AnalyticsPoint[]; emptyLabel: string }) {
  if (points.length === 0) return <p className="empty-state compact">{emptyLabel}</p>
  const maximum = maxValue(points)
  return <ul className="bar-list">{points.map(point => <li key={point.name}><div className="bar-label"><span>{point.name}</span><strong>{point.value}</strong></div><div className="bar-track" aria-hidden="true"><span style={{ width: `${Math.round((point.value / maximum) * 100)}%` }} /></div></li>)}</ul>
}

export function AnalyticsPage({ client, canRead }: AnalyticsPageProps) {
  const [report, setReport] = useState<AnalyticsReport>({ trends: [], formats: [], income: [], recentActivity: [] })
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!canRead) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError('')
    client.get<unknown>('/api/v1/auth/analytics').then(response => {
      if (!cancelled) setReport(normalizeAnalyticsResponse(response))
    }).catch(() => {
      if (!cancelled) setError('分析数据暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client])

  if (!canRead) return <section className="page-panel" aria-labelledby="analytics-title"><div className="section-heading"><div><p className="eyebrow">ANALYTICS</p><h2 id="analytics-title">运营分析</h2></div></div><p className="empty-state">当前角色没有运营分析权限。</p></section>

  return <section className="page-panel" aria-labelledby="analytics-title" aria-busy={loading}>
    <div className="section-heading"><div><p className="eyebrow">ANALYTICS</p><h2 id="analytics-title">运营分析</h2></div><span>Go 数据服务</span></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="analytics-grid" aria-label="正在加载分析数据">{Array.from({ length: 4 }, (_, index) => <div className="analytics-card skeleton" key={index} />)}</div> : <div className="analytics-grid">
      <article className="analytics-card"><h3>近 12 个月上传</h3>{report.trends.length === 0 ? <p className="empty-state compact">暂无趋势数据</p> : <ul className="trend-list">{report.trends.map(trend => <li key={trend.month}><span>{trend.month}</span><strong>{trend.count}</strong></li>)}</ul>}</article>
      <article className="analytics-card"><h3>图片格式</h3><BarList points={report.formats} emptyLabel="暂无格式数据" /></article>
      <article className="analytics-card"><h3>收入分布</h3><BarList points={report.income} emptyLabel="暂无收入数据" /></article>
      <article className="analytics-card"><h3>最近活动</h3>{report.recentActivity.length === 0 ? <p className="empty-state compact">暂无活动记录</p> : <ul className="activity-list">{report.recentActivity.map((activity, index) => <li key={`${activity.created_at}-${activity.action}-${index}`}><strong>{activity.action}</strong><span>{activity.status}</span><time dateTime={activity.created_at}>{activity.created_at ? new Date(activity.created_at).toLocaleString() : '时间未知'}</time></li>)}</ul>}</article>
    </div>}
  </section>
}
