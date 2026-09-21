import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeMQTTTraceResponse, type MQTTTrace, type MQTTTraceResponse } from './mqtt'
import { useModalDialog } from './useModalDialog'

type MQTTActivityPageProps = { client: ApiClient; canRead: boolean; title?: string }

const emptyResponse: MQTTTraceResponse = { traces: [], total: 0, page: 1, pageSize: 50 }

export function MQTTActivityPage({ client, canRead, title = 'MQTT activity' }: MQTTActivityPageProps) {
  const [response, setResponse] = useState(emptyResponse)
  const [deviceId, setDeviceId] = useState('')
  const [direction, setDirection] = useState('')
  const [messageKind, setMessageKind] = useState('')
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
    if (deviceId.trim()) query.set('device_id', deviceId.trim())
    if (direction) query.set('direction', direction)
    if (messageKind.trim()) query.set('message_kind', messageKind.trim())
    client.get<unknown>(`/api/v1/mqtt/traces?${query}`).then(payload => {
      if (!cancelled) setResponse(normalizeMQTTTraceResponse(payload))
    }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError && cause.status === 403 ? '当前角色没有 MQTT 活动查看权限。' : 'MQTT 活动暂不可用，请稍后重试。')
    }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [canRead, client, deviceId, direction, messageKind, page, response.pageSize])

  if (!canRead) return <section className="page-panel" aria-labelledby="mqtt-title"><div className="section-heading"><div><p className="eyebrow">DEVICE ↔ SERVER</p><h2 id="mqtt-title">{title}</h2></div></div><p className="empty-state">当前角色没有事件查看权限。</p></section>
  const pageCount = Math.max(1, Math.ceil(response.total / response.pageSize))
  return <section className="page-panel mqtt-page" aria-labelledby="mqtt-title" aria-busy={loading}>
    <header className="page-heading"><div><p className="eyebrow">DEVICE ↔ SERVER</p><h2 id="mqtt-title">{title}</h2><p className="page-description">查看设备消息和支付上下行证据。转发成功不等于设备执行成功。</p></div><span className="connection online">最近 100 条</span></header>
    <div className="mqtt-filters"><label>Device<input className="filter-input" value={deviceId} onChange={event => { setDeviceId(event.target.value); setPage(1) }} placeholder="Device ID" /></label><label>Direction<select className="filter-select" value={direction} onChange={event => { setDirection(event.target.value); setPage(1) }}><option value="">RX + TX</option><option value="inbound">RX · Received</option><option value="outbound">TX · Forwarded</option></select></label><label>Message kind<input className="filter-input" value={messageKind} onChange={event => { setMessageKind(event.target.value); setPage(1) }} placeholder="payment_update" /></label></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="device-table-skeleton skeleton" aria-label="Loading MQTT activity" /> : response.traces.length === 0 ? <p className="empty-state">No MQTT messages match these filters.</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">Recent MQTT activity</caption><thead><tr><th scope="col">Time</th><th scope="col">Direction</th><th scope="col">Device</th><th scope="col">Message</th><th scope="col">Topic</th><th scope="col">Payload</th></tr></thead><tbody>{response.traces.map(trace => <tr key={trace.id}><td>{trace.createdAt ? new Date(trace.createdAt).toLocaleString() : '—'}</td><td><span className={`trace-direction ${trace.direction}`}>{trace.direction === 'inbound' ? 'RX' : 'TX'}</span></td><td>{trace.deviceId}</td><td><strong>{trace.messageKind}</strong><small>{trace.schema}</small></td><td><code>{trace.topic}</code></td><td><ActionButton className="text-button" type="button" onClick={event => { payloadModal.rememberTrigger(event.currentTarget); setSelected(trace) }}>View payload</ActionButton></td></tr>)}</tbody></table></div>}
    <nav className="pagination" aria-label="MQTT activity pages"><ActionButton className="secondary-button" type="button" disabled={loading || page <= 1} onClick={() => setPage(current => current - 1)}>Previous</ActionButton><span>Page {page} / {pageCount}</span><ActionButton className="secondary-button" type="button" disabled={loading || page >= pageCount} onClick={() => setPage(current => current + 1)}>Next</ActionButton></nav>
    {selected && <div className="dialog-backdrop" role="presentation"><dialog ref={payloadModal.dialogRef} className="inline-dialog payload-dialog" aria-modal="true" aria-labelledby="payload-title"><div className="dialog-heading"><h3 id="payload-title">MQTT payload</h3><ActionButton className="text-button" type="button" onClick={() => setSelected(null)} aria-label="Close payload">×</ActionButton></div><p>{selected.messageKind} · {selected.direction === 'inbound' ? 'RX' : 'TX'} · {selected.deviceId}</p><pre>{selected.payload}</pre></dialog></div>}
  </section>
}
