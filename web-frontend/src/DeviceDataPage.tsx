import { ActionButton } from './ActionButton'
import { Pagination } from './PaginationControl'
import { useEffect, useState } from 'react'
import { operatorPath } from './operators'
import { platformAnalyticsPath } from './dealerOverview'
import { ApiError, type ApiClient } from './api'
import { normalizeDeviceDataResponse, type DeviceDataPage } from './devices'
import { StationMaintenanceHistory } from './StationMaintenanceHistory'
import { stationScopeQuery } from './stations'
import { WorkspaceTabPanel, WorkspaceTabs } from './WorkspaceTabs'

type DeviceDataPageProps = { client: ApiClient; deviceId: string; platformOperatorId: string; showReceipts: boolean; onBack: () => void }
type DeviceDataTab = 'operations' | 'mqtt'
const tabs: { id: DeviceDataTab; label: string }[] = [
  { id: 'operations', label: '操作记录' },
  { id: 'mqtt', label: 'MQTT 上报记录' },
]

function formatTime(value: string): string {
  return value ? new Date(value).toLocaleString('zh-CN') : '暂无记录'
}

export function DeviceDataPage({ client, deviceId, platformOperatorId, showReceipts, onBack }: DeviceDataPageProps) {
  const [data, setData] = useState<DeviceDataPage>({ station: null, records: [], total: 0, page: 1, pageSize: 25 })
  const [page, setPage] = useState(1)
  const [revision, setRevision] = useState(0)
  const [eventType, setEventType] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [tab, setTab] = useState<DeviceDataTab>('operations')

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

  return <section className="page-panel device-data-page" aria-labelledby="device-data-title">
    <nav className="device-data-links" aria-label="设备数据导航"><ActionButton className="secondary-button" type="button" onClick={onBack}>← 返回设备</ActionButton><a className="secondary-button" href={operatorPath(`/devices/${encodeURIComponent(deviceId)}/maintenance`, platformOperatorId)}>机器运维</a>{platformOperatorId && <a className="secondary-button" href={platformAnalyticsPath(platformOperatorId, deviceId)}>终端分析</a>}<a className="secondary-button" href={`/devices/${encodeURIComponent(deviceId)}/lifecycle`}>生命周期</a></nav>
    <header className="page-heading"><div><h2 id="device-data-title">设备数据</h2><p className="page-description">{station ? `${station.name} · ${station.serial}` : deviceId}</p></div></header>
    <WorkspaceTabs id="device-data" label="设备记录" tabs={tabs} active={tab} onChange={setTab} />
    <WorkspaceTabPanel id="device-data" tab="operations" label="操作记录" active={tab === 'operations'}>
      {deviceId && <StationMaintenanceHistory client={client} deviceId={deviceId}
        scopeQuery={stationScopeQuery(!!platformOperatorId, platformOperatorId)} showReceipts={showReceipts} />}
    </WorkspaceTabPanel>
    <WorkspaceTabPanel id="device-data" tab="mqtt" label="MQTT 上报记录" active={tab === 'mqtt'}>
      {error && <p className="inline-error" role="alert">{error}</p>}
      <div className="device-filters" role="search"><label htmlFor="device-data-event-type">事件类型</label><input id="device-data-event-type" className="filter-input" value={eventType} onChange={event => { setEventType(event.target.value); setPage(1) }} placeholder="例如 payment.confirmed" /><ActionButton className="secondary-button" type="button" onClick={() => setRevision(value => value + 1)} disabled={loading}>刷新</ActionButton></div>
    {loading ? <div className="device-table-skeleton skeleton" aria-label="正在加载设备数据" /> : data.records.length === 0 ? <p className="empty-state">当前筛选没有设备上报记录。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">设备 MQTT 上报记录</caption><thead><tr><th scope="col">时间</th><th scope="col">事件</th><th scope="col">来源</th><th scope="col">状态</th><th scope="col">Payload</th></tr></thead><tbody>{data.records.map(record => <tr key={record.id}><td><time dateTime={record.createdAt || undefined}>{formatTime(record.createdAt)}</time><small>{record.eventId || record.id}</small></td><th scope="row">{record.eventType || '未命名事件'}<small>{record.category || '未分类'} · {record.kind || 'event'}</small></th><td>{record.source || 'unknown'}<small>{record.schema || 'schema unknown'}</small></td><td><span className={`status-badge ${record.status === 'accepted' ? 'online' : 'attention'}`}>{record.status}</span></td><td><details><summary>查看数据</summary><pre className="device-payload">{JSON.stringify(record.payload, null, 2)}</pre></details></td></tr>)}</tbody></table></div>}
      <Pagination label="设备数据分页" page={page} pageSize={data.pageSize} total={data.total} loading={loading} onPageChange={value => setPage(value)} onPageSizeChange={() => {}} />
    </WorkspaceTabPanel>
  </section>
}

