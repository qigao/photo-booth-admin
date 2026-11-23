import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import { operatorPath } from './operators'
import { platformAnalyticsPath } from './dealerOverview'
import { ApiError, type ApiClient } from './api'
import { normalizeDeviceDataResponse, type DeviceDataPage } from './devices'

type DeviceDataPageProps = { client: ApiClient; deviceId: string; platformOperatorId: string; onBack: () => void }

function formatTime(value: string): string {
  return value ? new Date(value).toLocaleString('zh-CN') : '暂无记录'
}

export function DeviceDataPage({ client, deviceId, platformOperatorId, onBack }: DeviceDataPageProps) {
  const [data, setData] = useState<DeviceDataPage>({ station: null, records: [], total: 0, page: 1, pageSize: 25 })
  const [page, setPage] = useState(1)
  const [revision, setRevision] = useState(0)
  const [eventType, setEventType] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    setLoading(true)
    setError('')
    const query = new URLSearchParams({ page: String(page), page_size: '25' })
    if (platformOperatorId) query.set('tenant_id', platformOperatorId)
    if (eventType.trim()) query.set('event_type', eventType.trim())
    client.get<unknown>(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}/data?${query}`).then(response => {
      if (active) setData(normalizeDeviceDataResponse(response))
    }).catch(cause => {
      if (!active) return
      setError(cause instanceof ApiError && cause.status === 404 ? '设备不存在或已移除。' : '设备数据暂不可用，请稍后重试。')
    }).finally(() => { if (active) setLoading(false) })
    return () => { active = false }
  }, [client, deviceId, platformOperatorId, page, eventType, revision])

  const totalPages = Math.max(1, Math.ceil(data.total / data.pageSize))
  const station = data.station

  return <section className="page-panel device-data-page" aria-labelledby="device-data-title" aria-busy={loading}>
    <nav className="device-data-links" aria-label="设备数据导航"><ActionButton className="secondary-button" type="button" onClick={onBack}>← 返回设备</ActionButton><a className="secondary-button" href={operatorPath(`/devices/${encodeURIComponent(deviceId)}`, platformOperatorId)}>设备概览</a>{platformOperatorId && <a className="secondary-button" href={platformAnalyticsPath(platformOperatorId, deviceId)}>终端分析</a>}<a className="secondary-button" href={`/devices/${encodeURIComponent(deviceId)}/lifecycle`}>生命周期</a></nav>
    <header className="page-heading"><div><p className="eyebrow">DEVICE DATA</p><h2 id="device-data-title">设备数据</h2><p className="page-description">{station ? `${station.name} · ${station.serial}` : deviceId} 的 MQTT 上报历史；经营汇总仍在 Overview / Analytics。</p></div><span>{data.total} 条记录</span></header>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="device-filters" role="search"><label htmlFor="device-data-event-type">事件类型</label><input id="device-data-event-type" className="filter-input" value={eventType} onChange={event => { setEventType(event.target.value); setPage(1) }} placeholder="例如 payment.confirmed" /><ActionButton className="secondary-button" type="button" onClick={() => setRevision(value => value + 1)} disabled={loading}>刷新</ActionButton></div>
    {loading ? <div className="device-table-skeleton skeleton" aria-label="正在加载设备数据" /> : data.records.length === 0 ? <p className="empty-state">当前筛选没有设备上报记录。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">设备 MQTT 上报记录</caption><thead><tr><th scope="col">时间</th><th scope="col">事件</th><th scope="col">来源</th><th scope="col">状态</th><th scope="col">Payload</th></tr></thead><tbody>{data.records.map(record => <tr key={record.id}><td><time dateTime={record.createdAt || undefined}>{formatTime(record.createdAt)}</time><small>{record.eventId || record.id}</small></td><th scope="row">{record.eventType || '未命名事件'}<small>{record.category || '未分类'} · {record.kind || 'event'}</small></th><td>{record.source || 'unknown'}<small>{record.schema || 'schema unknown'}</small></td><td><span className={`status-badge ${record.status === 'accepted' ? 'online' : 'attention'}`}>{record.status}</span></td><td><details><summary>查看数据</summary><pre className="device-payload">{JSON.stringify(record.payload, null, 2)}</pre></details></td></tr>)}</tbody></table></div>}
    <nav className="pagination" aria-label="设备数据分页"><ActionButton className="secondary-button" type="button" disabled={loading || page <= 1} onClick={() => setPage(value => value - 1)}>上一页</ActionButton><span>第 {page} / {totalPages} 页</span><ActionButton className="secondary-button" type="button" disabled={loading || page >= totalPages} onClick={() => setPage(value => value + 1)}>下一页</ActionButton></nav>
  </section>
}

