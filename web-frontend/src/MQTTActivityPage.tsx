import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeMQTTTraceResponse, type MQTTTrace, type MQTTTraceResponse } from './mqtt'
import { useModalDialog } from './useModalDialog'

type MQTTActivityPageProps = { client: ApiClient; canRead: boolean; title?: string; analysis?: boolean }

const emptyResponse: MQTTTraceResponse = { traces: [], total: 0, page: 1, pageSize: 50 }

export function MQTTActivityPage({ client, canRead, title = '消息记录', analysis = false }: MQTTActivityPageProps) {
  const [response, setResponse] = useState(emptyResponse)
  const [deviceId, setDeviceId] = useState('')
  const [direction, setDirection] = useState('')
  const [messageKind, setMessageKind] = useState('')
  const [from, setFrom] = useState('')
  const [to, setTo] = useState('')
  const [applied, setApplied] = useState({ deviceId: '', direction: '', messageKind: '', from: '', to: '' })
  const [page, setPage] = useState(1)
  const [selected, setSelected] = useState<MQTTTrace | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const payloadModal = useModalDialog(Boolean(selected), () => setSelected(null))

  useEffect(() => {
    if (!canRead) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError('')
    const query = new URLSearchParams({ page: String(page), page_size: String(response.pageSize) })
    if (applied.deviceId.trim()) query.set('device_id', applied.deviceId.trim())
    if (applied.direction) query.set('direction', applied.direction)
    if (applied.messageKind.trim()) query.set('message_kind', applied.messageKind.trim())
    if (applied.from) query.set('from', new Date(applied.from).toISOString())
    if (applied.to) query.set('to', new Date(applied.to).toISOString())
    client.get<unknown>(`/api/v1/mqtt/traces?${query}`).then(payload => {
      if (!cancelled) setResponse(normalizeMQTTTraceResponse(payload))
    }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError && cause.status === 403 ? '当前角色没有 MQTT 活动查看权限。' : 'MQTT 活动暂不可用，请稍后重试。')
    }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [canRead, client, applied, page, response.pageSize])

  const inbound = response.traces.filter(trace => trace.direction === 'inbound').length
  const deviceCount = new Set(response.traces.map(trace => trace.deviceId)).size
  const kinds = new Map<string, number>()
  for (const trace of response.traces) kinds.set(trace.messageKind, (kinds.get(trace.messageKind) ?? 0) + 1)
  const pageCount = Math.max(1, Math.ceil(response.total / response.pageSize))
  return <section className="page-panel mqtt-page" aria-labelledby="mqtt-title" aria-busy={loading}>
    <header className="page-heading"><div><p className="eyebrow">DEVICE ↔ SERVER</p><h2 id="mqtt-title">{title}</h2><p className="page-description">查看设备消息和支付上下行证据。转发成功不等于设备执行成功。</p></div>{canRead && <span className="record-count">共 {response.total} 条</span>}</header>
    {!canRead && <p className="inline-info">消息记录和事件分析目前仅对运营商管理员开放，请使用对应运营商管理员账号查询。</p>}
    <form onSubmit={event => { event.preventDefault(); if (from && to && new Date(from) > new Date(to)) { setError('开始时间不能晚于结束时间。'); return }; setError(''); setSelected(null); setPage(1); setApplied({ deviceId, direction, messageKind, from, to }) }}>
      <fieldset className="mqtt-query-fields" disabled={!canRead || loading}>
        <legend className="sr-only">查询条件</legend>
        <label>开始时间<input type="datetime-local" value={from} onChange={event => setFrom(event.target.value)} /></label>
        <label>结束时间<input type="datetime-local" value={to} onChange={event => setTo(event.target.value)} /></label>
        <label>设备<input value={deviceId} onChange={event => setDeviceId(event.target.value)} placeholder="设备 ID" /></label>
        <label>方向<select value={direction} onChange={event => setDirection(event.target.value)}><option value="">全部方向</option><option value="inbound">设备上行</option><option value="outbound">服务下行</option></select></label>
        <label>消息类型<input value={messageKind} onChange={event => setMessageKind(event.target.value)} placeholder="消息类型" /></label>
        <div className="button-row"><ActionButton className="primary-button" type="submit">查询</ActionButton><ActionButton className="secondary-button" type="button" onClick={() => { setDeviceId(''); setDirection(''); setMessageKind(''); setFrom(''); setTo(''); setSelected(null); setPage(1); setApplied({ deviceId: '', direction: '', messageKind: '', from: '', to: '' }) }}>重置</ActionButton></div>
      </fieldset>
    </form>
    {canRead && !loading && !error && <section className="analytics-chart-stack" aria-label={analysis ? '事件分析图表' : '消息记录图表'}>
      <p className="muted">查询匹配 {response.total} 条；图表统计当前第 {page} 页的 {response.traces.length} 条消息，涉及 {deviceCount} 台设备。</p>
      <MessageDistribution title="上下行分布" points={[['设备上行', inbound], ['服务下行', response.traces.length - inbound]]} />
      <MessageDistribution title="消息类型分布" points={Array.from(kinds).sort((a, b) => b[1] - a[1])} />
    </section>}
    {error && <p className="inline-error" role="alert">{error}</p>}
    {canRead && (loading ? <div className="device-table-skeleton skeleton" aria-label="正在加载消息记录" /> : response.traces.length === 0 ? <p className="empty-state">没有符合当前筛选条件的消息。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">消息记录</caption><thead><tr><th scope="col">时间</th><th scope="col">方向</th><th scope="col">设备</th><th scope="col">消息</th><th scope="col">主题</th><th scope="col">内容</th></tr></thead><tbody>{response.traces.map(trace => <tr key={trace.id}><td>{trace.createdAt ? new Date(trace.createdAt).toLocaleString() : '—'}</td><td><span className={`trace-direction ${trace.direction}`}>{trace.direction === 'inbound' ? 'RX' : 'TX'}</span></td><td>{trace.deviceId}</td><td><strong>{trace.messageKind}</strong><small>{trace.schema}</small></td><td><code>{trace.topic}</code></td><td><ActionButton className="text-button" type="button" onClick={event => { payloadModal.rememberTrigger(event.currentTarget); setSelected(trace) }}>查看</ActionButton></td></tr>)}</tbody></table></div>)}
    <nav className="pagination" aria-label="消息记录分页"><ActionButton className="secondary-button" type="button" disabled={!canRead || loading || page <= 1} onClick={() => setPage(current => current - 1)}>上一页</ActionButton><span>第 {page} / {pageCount} 页</span><ActionButton className="secondary-button" type="button" disabled={!canRead || loading || page >= pageCount} onClick={() => setPage(current => current + 1)}>下一页</ActionButton></nav>
    {selected && <div className="dialog-backdrop" role="presentation"><dialog ref={payloadModal.dialogRef} className="inline-dialog payload-dialog" aria-modal="true" aria-labelledby="payload-title"><div className="dialog-heading"><h3 id="payload-title">消息内容</h3><ActionButton className="text-button" type="button" onClick={() => setSelected(null)} aria-label="关闭消息内容">×</ActionButton></div><p>{selected.messageKind} · {selected.direction === 'inbound' ? 'RX' : 'TX'} · {selected.deviceId}</p><pre>{selected.payload}</pre></dialog></div>}
  </section>
}

function MessageDistribution({ title, points }: { title: string; points: Array<[string, number]> }) {
  const maximum = Math.max(1, ...points.map(([, count]) => count))
  return <article className="detail-card"><h3>{title}</h3>{points.every(([, count]) => count === 0) ? <p className="empty-state">当前页暂无消息。</p> : <ul className="message-distribution">{points.map(([label, count]) => <li key={label}><span className="message-distribution-label">{label}</span><span className="message-distribution-track" aria-hidden="true"><span style={{ width: `${count / maximum * 100}%` }} /></span><strong>{count} 条</strong></li>)}</ul>}</article>
}
