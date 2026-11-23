import { Button, Canvas, Picker, Slider, Text, View } from '@tarojs/components'
import Taro from '@tarojs/taro'
import { useEffect, useState } from 'react'
import { api } from '../../api'
import { ApiError } from '../../http'
import './history.scss'

type Duration = { online_seconds: number; offline_seconds: number; unknown_seconds: number }
type Bucket = Duration & {
  from: number; cpu_percent: number | null; memory_used_percent: number | null; disk_used_percent: number | null
}
type HistoryEvent = { id: string; at: number; kind: 'fault' | 'command'; name: string; status: string; target?: string; code?: string; completion_basis?: string }
type History = {
  from: number; to: number; step_seconds: number; summary: Duration; buckets: Bucket[]
  events: HistoryEvent[]; truncated: boolean; more_events: boolean
}

const ranges = [{ key: '1h', title: '1 小时' }, { key: '24h', title: '24 小时' }, { key: '7d', title: '7 天' }] as const
const states = [
  ['online_seconds', '在线', 'online'], ['offline_seconds', '心跳超时', 'offline'], ['unknown_seconds', '未知', 'unknown'],
] as const
const metrics = [
  { key: 'cpu_percent', title: 'CPU 利用率', color: '#197360' },
  { key: 'memory_used_percent', title: '内存使用率', color: '#3a65a1' },
  { key: 'disk_used_percent', title: '磁盘使用率', color: '#85592e' },
] as const
const eventLabels: Record<string, string> = { raised: '故障出现', cleared: '故障恢复', submitted: '提交' }
const plotId = 'station-history-native-plot'

function formatTime(seconds: number) {
  const date = new Date(seconds * 1000)
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${date.getMonth() + 1}/${date.getDate()} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

function duration(seconds: number) {
  if (seconds < 60) return `${seconds} 秒`
  const minutes = Math.round(seconds / 60)
  const hours = Math.floor(minutes / 60)
  return hours ? `${hours} 小时 ${minutes % 60} 分` : `${minutes} 分钟`
}

function eventTitle(event: HistoryEvent, commands: Record<string, string>, operationStatus: (status: string, basis?: unknown) => string) {
  const label = event.kind === 'fault' ? event.name : commands[event.name] ?? event.name
  return [label, eventLabels[event.status] ?? operationStatus(event.status, event.completion_basis), event.target, event.code].filter(Boolean).join(' · ')
}

function MetricChart({ buckets, metricIndex, selected, visible }: {
  buckets: Bucket[]; metricIndex: number; selected: number; visible: boolean
}) {
  const metric = metrics[metricIndex]
  useEffect(() => {
    if (!visible) return
    let active = true
    Taro.nextTick(() => {
      if (!active) return
      Taro.createSelectorQuery().select(`#${plotId}`).boundingClientRect(rect => {
        if (!active || !rect || Array.isArray(rect) || !rect.width || !rect.height) return
        const ctx = Taro.createCanvasContext(plotId)
        const right = rect.width - 1, top = 5, bottom = rect.height - 5
        const x = (index: number) => 1 + (right - 1) * (index + 0.5) / buckets.length
        const y = (value: number) => bottom - (bottom - top) * value / 100
        ctx.setStrokeStyle('#cbd7d2'); ctx.setLineWidth(1)
        for (const value of [0, 50, 100]) {
          ctx.beginPath(); ctx.moveTo(1, y(value)); ctx.lineTo(right, y(value)); ctx.stroke()
        }
        ctx.setStrokeStyle('#84928d')
        ctx.beginPath(); ctx.moveTo(x(selected), top); ctx.lineTo(x(selected), bottom); ctx.stroke()
        ctx.setStrokeStyle(metric.color); ctx.setFillStyle(metric.color); ctx.setLineWidth(2)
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
        ctx.draw()
      }).exec()
    })
    return () => { active = false }
  }, [buckets, metric, selected, visible])

  return <View className='history-plot'>
    <View className='history-plot-axis'><Text>100%</Text><Text>0%</Text></View>
    <Canvas className='history-canvas' id={plotId} canvasId={plotId} />
  </View>
}

export function DeviceHistory({ path, visible, commands, operationStatus }: {
  path: string; visible: boolean; commands: Record<string, string>; operationStatus: (status: string, basis?: unknown) => string
}) {
  const [rangeIndex, setRangeIndex] = useState(1)
  const [metricIndex, setMetricIndex] = useState(0)
  const [history, setHistory] = useState<History | null>(null)
  const [selectedAt, setSelectedAt] = useState<number | null>(null)
  const [error, setError] = useState('')
  const [reload, setReload] = useState(0)
  const range = ranges[rangeIndex].key

  useEffect(() => {
    if (!visible) return
    let active = true
    let loading = false
    const load = async () => {
      if (loading) return
      loading = true
      try {
        const next = await api<History>(`${path}/history?range=${range}`)
        if (active) { setHistory(next); setError('') }
      } catch (cause) {
        if (!active) return
        if (cause instanceof ApiError && [401, 403, 404].includes(cause.status)) setHistory(null)
        setError(cause instanceof Error ? cause.message : '无法读取运行历史')
      } finally { loading = false }
    }
    void load()
    const tick = setInterval(() => void load(), range === '7d' ? 300000 : 60000)
    return () => { active = false; clearInterval(tick) }
  }, [path, range, reload, visible])

  const selected = history ? Math.max(0, Math.min(history.buckets.length - 1,
    selectedAt == null ? history.buckets.length - 1 : Math.floor((selectedAt - history.from) / history.step_seconds))) : 0
  const bucket = history?.buckets[selected]
  const reading = bucket?.[metrics[metricIndex].key]

  return <View className='card device-history'>
    <View className='history-toolbar'>
      <Text className='section-title'>运行历史</Text>
      <Picker mode='selector' range={ranges.map(value => value.title)} value={rangeIndex} onChange={event => {
        const next = Number(event.detail.value)
        if (!ranges[next] || next === rangeIndex) return
        setRangeIndex(next); setHistory(null); setSelectedAt(null); setError('')
      }}><View className='history-picker'>时间范围 · {ranges[rangeIndex].title}</View></Picker>
      <Button className='secondary history-refresh' onClick={() => setReload(value => value + 1)}>刷新历史</Button>
    </View>
    {error && <View className='page-error'>{error}</View>}
    {!history && !error && <Text className='muted'>正在读取运行历史…</Text>}
    {history && bucket && <>
      {history.truncated && <Text className='muted'>较早心跳超出查询上限，覆盖范围以图中数据为准。</Text>}
      <View className='history-totals'>{states.map(([key, label, style]) => <View key={key}>
        <View className='history-state'><View className={`history-key ${style}`} /><Text>{label}</Text></View>
        <Text className='history-number'>{duration(history.summary[key])}</Text>
      </View>)}</View>
      <View className='history-timeline'>{history.buckets.map((entry, index) => <View key={entry.from} className={`history-bucket${index === selected ? ' selected' : ''}`}>
        {states.map(([key, , style]) => entry[key] > 0 && <View key={key} className={`history-span ${style}`} style={{ flexGrow: entry[key] }} />)}
      </View>)}</View>
      <View className='history-axis'><Text>{formatTime(history.from)}</Text><Text>{formatTime(history.to)}</Text></View>
      <View id='device-history-selection' className='history-selection'><Text>查看时段</Text>
        <Slider min={0} max={history.buckets.length - 1} value={selected} activeColor='#267762'
          onChange={event => setSelectedAt(history.buckets[event.detail.value].from + 1)} />
        <Text>{formatTime(bucket.from)} – {formatTime(bucket.from + history.step_seconds)}</Text>
        <Text className='muted'>{states.map(([key, label]) => `${label} ${duration(bucket[key])}`).join(' · ')}</Text>
      </View>
      <View className='history-toolbar'>
        <Picker mode='selector' range={metrics.map(metric => metric.title)} value={metricIndex} onChange={event => {
          const next = Number(event.detail.value)
          if (metrics[next]) setMetricIndex(next)
        }}><View className='history-picker'>指标 · {metrics[metricIndex].title}</View></Picker>
        <Text className='history-number'>{reading == null ? '无采样' : `${reading.toFixed(1)}%`}</Text>
      </View>
      <MetricChart buckets={history.buckets} metricIndex={metricIndex} selected={selected} visible={visible} />
      <View className='section-title'><Text>故障与操作</Text></View>
      {history.events.length > 0 ? history.events.map(event => <Button className='secondary history-event' key={event.id} onClick={() => {
        setSelectedAt(event.at)
        void Taro.pageScrollTo({ selector: '#device-history-selection', duration: 0 })
      }}>
        <Text>{formatTime(event.at)}</Text><Text>{eventTitle(event, commands, operationStatus)}</Text>
      </Button>) : <Text className='muted'>此时间范围内暂无记录</Text>}
      {history.more_events && <Text className='muted'>显示最近 {history.events.length} 条，可缩短时间范围查看更多。</Text>}
    </>}
  </View>
}
