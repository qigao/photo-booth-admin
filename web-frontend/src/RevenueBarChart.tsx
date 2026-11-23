import { useState } from 'react'

export type RevenueBarPoint = { id: string; label: string; grossMinor: number; refundMinor: number }

type RevenueBarChartProps = {
  title: string
  description: string
  currency: 'CNY' | 'USD' | 'EUR'
  points: RevenueBarPoint[]
  emptyMessage?: string
  timeOnYAxis?: boolean
}

function money(minor: number, currency: RevenueBarChartProps['currency']): string {
  return new Intl.NumberFormat('zh-CN', { style: 'currency', currency }).format(minor / 100)
}

export function RevenueBarChart({ title, description, currency, points, timeOnYAxis = false, emptyMessage = '当前范围暂无可比较数据。' }: RevenueBarChartProps) {
  const [zoom, setZoom] = useState(100)
  const maximum = Math.max(1, ...points.flatMap(point => [point.grossMinor, point.refundMinor]))
  const columnWidth = Math.round(58 * zoom / 100)
  return <article className="analytics-card revenue-chart-card">
    <div className="section-heading chart-heading"><div><h3>{title}</h3><p className="page-description">{description}</p></div>{points.length > 0 && <label className="chart-zoom">缩放 <input aria-label="柱状图缩放比例" type="range" min="60" max="180" step="10" value={zoom} onChange={event => setZoom(Number(event.target.value))} /><output>{zoom}%</output></label>}</div>
    {points.length === 0 ? <p className="empty-state compact">{emptyMessage}</p> : <>
      <div className="revenue-chart-legend" aria-label="图例"><span className="gross">收入</span><span className="refund">退款</span>{!timeOnYAxis && <small>横向滑动查看更多</small>}</div>
      {timeOnYAxis ? <div className="revenue-time-scroll" role="region" aria-label={`${title}，纵轴为时间`} tabIndex={0}>
        <div className="revenue-time-axis" aria-hidden="true"><span>时间</span><span>0</span><span>{money(maximum, currency)}</span><span>净收入</span></div>
        <ul className="revenue-time-plot">
          {points.map(point => <li className="revenue-time-row" key={point.id} style={{ minHeight: `${Math.round(42 * zoom / 100)}px` }}>
            <strong>{point.label}</strong>
            <span className="sr-only">收入 {money(point.grossMinor, currency)}，退款 {money(point.refundMinor, currency)}</span>
            <div className="revenue-time-bars" aria-hidden="true">
              <span className="gross" title={`收入 ${money(point.grossMinor, currency)}`} style={{ width: `${point.grossMinor / maximum * 100}%` }} />
              <span className="refund" title={`退款 ${money(point.refundMinor, currency)}`} style={{ width: `${point.refundMinor / maximum * 100}%` }} />
            </div>
            <small>{money(point.grossMinor - point.refundMinor, currency)}</small>
          </li>)}
        </ul>
      </div> : <div className="revenue-chart-scroll" role="region" aria-label={`${title}，可横向滚动`} tabIndex={0}>
        <div className="revenue-chart-plot" style={{ minWidth: `${Math.max(100, points.length * columnWidth)}px` }}>
          {points.map(point => <div className="revenue-bar-group" key={point.id} aria-label={`${point.label}：收入 ${money(point.grossMinor, currency)}，退款 ${money(point.refundMinor, currency)}`}>
            <div className="revenue-bars" aria-hidden="true"><span className="gross" style={{ height: `${Math.max(point.grossMinor > 0 ? 3 : 0, point.grossMinor / maximum * 100)}%` }} /><span className="refund" style={{ height: `${Math.max(point.refundMinor > 0 ? 3 : 0, point.refundMinor / maximum * 100)}%` }} /></div>
            <strong title={point.label}>{point.label}</strong><small>{money(point.grossMinor - point.refundMinor, currency)}</small>
          </div>)}
        </div>
      </div>}
    </>}
  </article>
}
