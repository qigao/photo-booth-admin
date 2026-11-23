import { useEffect, useRef, useState } from 'react'
import { ActionButton } from './ActionButton'
import { ApiError, type ApiClient } from './api'
import './station-history.css'

type Duration = { online_seconds: number; offline_seconds: number; unknown_seconds: number }
type Bucket = Duration & {
  from: number; cpu_percent: number | null; memory_used_percent: number | null; disk_used_percent: number | null
}
type HistoryEvent = { id: string; at: number; kind: 'fault' | 'command'; name: string; status: string; target?: string; code?: string; completion_basis?: string }
type History = {
  from: number; to: number; step_seconds: number; summary: Duration; buckets: Bucket[]
  events: HistoryEvent[]; truncated: boolean; more_events: boolean
}

const ranges = [['1h', '1 小时'], ['24h', '24 小时'], ['7d', '7 天']] as const
const states = [
  ['online_seconds', '在线', 'online'], ['offline_seconds', '心跳超时', 'offline'], ['unknown_seconds', '未知', 'unknown'],
] as const
const eventLabels: Record<string, string> = { raised: '故障出现', cleared: '故障恢复', submitted: '提交' }
const metrics = [
  { key: 'cpu_percent', title: 'CPU 利用率', color: '#197360' },
  { key: 'memory_used_percent', title: '内存使用率', color: '#3a65a1' },
  { key: 'disk_used_percent', title: '磁盘使用率', color: '#85592e' },
] as const
type Metric = typeof metrics[number]

const dateTime = new Intl.DateTimeFormat('zh-CN', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hour12: false })
const formatTime = (seconds: number) => dateTime.format(seconds * 1000)
const percent = (value: number | null) => value == null ? '无采样' : `${value.toFixed(1)}%`

function duration(seconds: number): string {
  if (seconds < 60) return `${seconds} 秒`
  const minutes = Math.round(seconds / 60)
  const hours = Math.floor(minutes / 60)
  return hours ? `${hours} 小时 ${minutes % 60} 分` : `${minutes} 分钟`
}

function trendTitle(event: HistoryEvent, commandLabels: Record<string, string>, operationStatus: (status: string, basis?: unknown) => string) {
  const label = event.kind === 'fault' ? event.name : commandLabels[event.name] ?? event.name
  const state = eventLabels[event.status] ?? operationStatus(event.status, event.completion_basis)
  return [label, state, event.target, event.code].filter(Boolean).join(' · ')
}

function MetricChart({ buckets, metric, selected }: { buckets: Bucket[]; metric: Metric; selected: number }) {
  const ref = useRef<HTMLCanvasElement>(null)
  useEffect(() => {
    const canvas = ref.current
    if (!canvas) return
    const draw = () => {
      const { width, height } = canvas.getBoundingClientRect()
      const ctx = canvas.getContext('2d')
      if (!ctx || !width || !height) return
      const ratio = Math.min(window.devicePixelRatio || 1, 3)
      canvas.width = width * ratio
      canvas.height = height * ratio
      ctx.scale(ratio, ratio)
      const left = 1, right = width - 1, top = 5, bottom = height - 5
      const x = (index: number) => left + (right - left) * (index + 0.5) / buckets.length
      const y = (value: number) => bottom - (bottom - top) * value / 100
      ctx.strokeStyle = '#cbd7d2'
      for (const value of [0, 50, 100]) {
        ctx.beginPath(); ctx.moveTo(left, y(value)); ctx.lineTo(right, y(value)); ctx.stroke()
      }
      ctx.strokeStyle = '#84928d'
      ctx.setLineDash([3, 3])
      ctx.beginPath(); ctx.moveTo(x(selected), top); ctx.lineTo(x(selected), bottom); ctx.stroke()
      ctx.setLineDash([])
      ctx.strokeStyle = metric.color
      ctx.fillStyle = metric.color
      ctx.lineWidth = 2
      ctx.beginPath()
      let connected = false
      buckets.forEach((bucket, index) => {
        const value = bucket[metric.key]
        if (value == null) { connected = false; return }
        if (connected) ctx.lineTo(x(index), y(value))
        else ctx.moveTo(x(index), y(value))
        connected = true
      })
      ctx.stroke()
      buckets.forEach((bucket, index) => {
        const value = bucket[metric.key]
        if (value == null) return
        if (index === selected || buckets[index - 1]?.[metric.key] == null && buckets[index + 1]?.[metric.key] == null) {
          ctx.beginPath(); ctx.arc(x(index), y(value), index === selected ? 4 : 2, 0, 2 * Math.PI); ctx.fill()
        }
      })
    }
    draw()
    const resize = new ResizeObserver(draw)
    resize.observe(canvas)
    return () => resize.disconnect()
  }, [buckets, metric, selected])

  return <div className="station-history-metric">
    <div className="station-history-metric-label"><h5>{metric.title}</h5><strong>{percent(buckets[selected][metric.key])}</strong></div>
    <div className="station-history-plot" aria-hidden="true"><div><span>100%</span><span>0%</span></div><canvas ref={ref} /></div>
  </div>
}

export function StationHistory({ client, path, scopeQuery, commandLabels, operationStatus }: {
  client: ApiClient; path: string; scopeQuery: string; commandLabels: Record<string, string>
  operationStatus: (status: string, basis?: unknown) => string
}) {
  const [range, setRange] = useState<typeof ranges[number][0]>('24h')
  const [history, setHistory] = useState<History | null>(null)
  const [selectedAt, setSelectedAt] = useState<number | null>(null)
  const [error, setError] = useState('')
  const [reload, setReload] = useState(0)
  const selection = useRef<HTMLInputElement>(null)

  useEffect(() => {
    let active = true
    let loading = false
    const load = async () => {
      if (loading) return
      loading = true
      try {
        const query = new URLSearchParams(scopeQuery)
        query.set('range', range)
        const next = await client.get<History>(`${path}/history?${query}`)
        if (!Array.isArray(next.buckets) || !Array.isArray(next.events) || !next.summary) throw new Error('运行历史响应不完整。')
        if (active) { setHistory(next); setError('') }
      } catch (cause) {
        if (!active) return
        if (cause instanceof ApiError && [401, 403, 404].includes(cause.status)) setHistory(null)
        setError(cause instanceof Error ? cause.message : '无法读取运行历史')
      } finally { loading = false }
    }
    void load()
    const refreshVisible = () => { if (document.visibilityState === 'visible') void load() }
    const tick = window.setInterval(refreshVisible, range === '7d' ? 300000 : 60000)
    document.addEventListener('visibilitychange', refreshVisible)
    return () => { active = false; window.clearInterval(tick); document.removeEventListener('visibilitychange', refreshVisible) }
  }, [client, path, range, reload, scopeQuery])

  const selected = history ? Math.max(0, Math.min(history.buckets.length - 1,
    selectedAt == null ? history.buckets.length - 1 : Math.floor((selectedAt - history.from) / history.step_seconds))) : 0
  const bucket = history?.buckets[selected]
  const selectedTime = history && bucket ? `${formatTime(bucket.from)} – ${formatTime(bucket.from + history.step_seconds)}` : ''
  const pin = (at: number) => setSelectedAt(at)

  return <section className="station-history" aria-labelledby="station-history-title">
    <div className="station-history-toolbar">
      <h4 id="station-history-title">运行历史</h4>
      <div>
        <label>时间范围 <select value={range} onChange={event => {
          setRange(event.target.value as typeof range); setHistory(null); setError(''); setSelectedAt(null)
        }}>{ranges.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select></label>
        <ActionButton type="button" className="secondary-button" onClick={() => setReload(value => value + 1)}>刷新历史</ActionButton>
      </div>
    </div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {!history && !error && <p role="status">正在读取运行历史…</p>}
    {history && bucket && <>
      {history.truncated && <p className="muted">较早心跳超出查询上限，覆盖范围以图中数据为准。</p>}
      <div className="station-history-availability">
        <dl className="station-history-summary">
          {states.map(([key, label, style]) => <div key={key}><dt><i aria-hidden="true" className={style} />{label}</dt><dd>{duration(history.summary[key])}</dd></div>)}
        </dl>
        <div className="station-history-timeline" aria-hidden="true">
          {history.buckets.map((entry, index) => <div key={entry.from} className={index === selected ? 'selected' : ''}>
            {states.map(([key, , style]) => entry[key] > 0 && <span key={key} className={style} style={{ flexGrow: entry[key] }} />)}
          </div>)}
        </div>
        <div className="station-history-axis" aria-hidden="true"><span>{formatTime(history.from)}</span><span>{formatTime(history.to)}</span></div>
        <label className="station-history-selection">查看时段 <input ref={selection} type="range" min={0} max={history.buckets.length - 1} value={selected}
          aria-valuetext={selectedTime} onChange={event => pin(history.buckets[Number(event.target.value)].from + 1)} /></label>
        <p className="station-history-reading" aria-live="polite"><strong>{selectedTime}</strong><span>{states.map(([key, label]) => `${label} ${duration(bucket[key])}`).join(' · ')}</span></p>
      </div>
      <div className="station-history-metrics">{metrics.map(metric => <MetricChart key={metric.key} buckets={history.buckets} metric={metric} selected={selected} />)}</div>
      <div className="station-history-events" aria-label="故障与操作">
        <h5>故障与操作</h5>
        {history.events.length ? <ul>{history.events.map(event => <li key={event.id}>
          <button type="button" onClick={() => { pin(event.at); selection.current?.focus() }}><time dateTime={new Date(event.at * 1000).toISOString()}>{formatTime(event.at)}</time><span>{trendTitle(event, commandLabels, operationStatus)}</span></button>
        </li>)}</ul> : <p className="muted">此时间范围内暂无记录</p>}
        {history.more_events && <p className="muted">显示最近 {history.events.length} 条，可缩短时间范围查看更多。</p>}
      </div>
    </>}
  </section>
}
