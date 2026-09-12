import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeOperationsResponse, operationKindLabel, operationStatusLabel, type OperationAlert, type OperationsResponse } from './operations'

type OperationsPageProps = { client: ApiClient; canRead: boolean; canManage: boolean }

const emptyData: OperationsResponse = { alerts: [], tickets: [], stations: [], assignees: [], settings: [] }

const nextTicketStatuses: Record<string, string[]> = {
  open: ['assigned'], assigned: ['in_progress'], in_progress: ['resolved'], resolved: ['closed', 'open'], closed: ['open'],
}

function date(value: string): string {
  return value ? new Date(value).toLocaleString() : '时间未知'
}

function isSimulation(station: { type?: string }): boolean {
  return station.type === 'simulation'
}

export function OperationsPage({ client, canRead, canManage }: OperationsPageProps) {
  const [data, setData] = useState<OperationsResponse>(emptyData)
  const [location, setLocation] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [deviceId, setDeviceId] = useState('')
  const [source, setSource] = useState<'device' | 'simulation'>('device')
  const [silencing, setSilencing] = useState<OperationAlert | null>(null)
  const [silenceUntil, setSilenceUntil] = useState('')
  const [silenceReason, setSilenceReason] = useState('')
  const [settingsLocation, setSettingsLocation] = useState('')

  const load = () => {
    if (!canRead) { setLoading(false); return }
    setLoading(true)
    setError('')
    const query = location ? `?location_id=${encodeURIComponent(location)}` : ''
    client.get<unknown>(`/api/v1/operator/operations${query}`).then(response => setData(normalizeOperationsResponse(response))).catch(cause => setError(cause instanceof ApiError ? cause.message : '运维数据暂不可用，请稍后重试')).finally(() => setLoading(false))
  }

  useEffect(() => { load() }, [canRead, client, location])

  const locations = useMemo(() => Array.from(new Set(data.stations.map(station => station.location).filter(Boolean))).sort(), [data.stations])
  const availableDevices = data.stations.filter(station => (source === 'simulation') === isSimulation(station))

  const createTicket = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true); setError(''); setNotice('')
    try {
      await client.post('/api/v1/operator/operations/tickets', { device_id: deviceId, title, description, source })
      setTitle(''); setDescription(''); setDeviceId(''); setNotice('工单已创建。'); load()
    } catch (cause) { setError(cause instanceof ApiError ? cause.message : '工单创建失败，请稍后重试') } finally { setSaving(false) }
  }

  const acknowledge = async (alert: OperationAlert) => {
    setSaving(true); setError(''); setNotice('')
    try { await client.patch(`/api/v1/operator/operations/alerts/${encodeURIComponent(alert.id)}/acknowledge`, {}); setNotice('告警已确认。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '告警确认失败，请稍后重试') } finally { setSaving(false) }
  }

  const silence = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!silencing) return
    setSaving(true); setError(''); setNotice('')
    try { await client.patch(`/api/v1/operator/operations/alerts/${encodeURIComponent(silencing.id)}/silence`, { until: new Date(silenceUntil).toISOString(), reason: silenceReason }); setSilencing(null); setSilenceUntil(''); setSilenceReason(''); setNotice('告警已静默。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '告警静默失败，请稍后重试') } finally { setSaving(false) }
  }

  const updateTicket = async (id: string, status: string) => {
    setSaving(true); setError(''); setNotice('')
    try { await client.patch(`/api/v1/operator/operations/tickets/${encodeURIComponent(id)}/status`, { status }); setNotice('工单状态已更新。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '工单状态更新失败，请稍后重试') } finally { setSaving(false) }
  }

  const assignTicket = async (id: string, userId: string) => {
    if (!userId) return
    setSaving(true); setError(''); setNotice('')
    try { await client.patch(`/api/v1/operator/operations/tickets/${encodeURIComponent(id)}/assignee`, { user_id: userId }); setNotice('工单已指派。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '工单指派失败，请稍后重试') } finally { setSaving(false) }
  }

  const selectedSettings = data.settings.find(setting => setting.location_id === settingsLocation)
  const saveSettings = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setSaving(true); setError(''); setNotice('')
    const form = new FormData(event.currentTarget)
    try { await client.put('/api/v1/operator/operations/settings', { location_id: settingsLocation, delay_seconds: Number(form.get('delay_seconds')), recovery_seconds: Number(form.get('recovery_seconds')), escalation_seconds: Number(form.get('escalation_seconds')), reminder_seconds: Number(form.get('reminder_seconds')) }); setNotice('告警时序策略已保存。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '告警时序策略保存失败，请稍后重试') } finally { setSaving(false) }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="operations-title"><div className="section-heading"><div><p className="eyebrow">DEALER OPERATIONS</p><h2 id="operations-title">告警与工单</h2></div></div><p className="empty-state">当前角色没有运维查看权限。</p></section>

  return <section className="page-panel operations-page" aria-labelledby="operations-title" aria-busy={loading || saving}>
    <header className="page-heading"><div><p className="eyebrow">DEALER OPERATIONS</p><h2 id="operations-title">告警与工单</h2><p className="page-description">调查设备故障，并跟踪负责处理的成员。关闭工单不会改变设备硬件状态。</p></div><button type="button" className="secondary-button" onClick={load} disabled={loading}>刷新</button></header>
    {error && <p className="inline-error" role="alert">{error}</p>}{notice && <p className="save-status" role="status">{notice}</p>}
    <div className="operation-toolbar"><label htmlFor="operation-location">位置<select id="operation-location" value={location} onChange={event => setLocation(event.target.value)}><option value="">全部可见位置</option>{locations.map(value => <option value={value} key={value}>{value}</option>)}</select></label></div>
    {loading ? <div className="order-card skeleton" aria-label="正在加载运维数据" /> : <>
      <article className="detail-card"><div className="section-heading"><div><h3>告警</h3><p className="page-description">恢复依赖新鲜的设备观测。</p></div><span>{data.alerts.filter(alert => alert.status !== 'resolved').length} 条未解决</span></div>{data.alerts.length === 0 ? <p className="empty-state">当前范围没有告警。</p> : <div className="operation-list">{data.alerts.map(alert => <div className="operation-row" key={alert.id}><div><strong>{alert.device_name || alert.device_id}</strong><span>{alert.location_name || '未设置位置'} · {operationKindLabel(alert.kind)} · {alert.source === 'simulation' ? '模拟' : '实体'}</span><small>{alert.reason || '暂无原因'} · 更新于 {date(alert.updated_at)}</small></div><div className="detail-actions">{alert.status !== 'resolved' && canManage && <><button type="button" className="secondary-button" disabled={saving} onClick={() => void acknowledge(alert)}>确认</button><button type="button" className="secondary-button" disabled={saving} onClick={() => { setSilencing(alert); setSilenceUntil(''); setSilenceReason('') }}>静默</button></>}</div></div>)}</div>}</article>
      <article className="detail-card"><div className="section-heading"><div><h3>工单</h3><p className="page-description">状态流转遵循 legacy 的 open → assigned → in progress → resolved → closed。</p></div><span>{data.tickets.length} 条</span></div>{data.tickets.length === 0 ? <p className="empty-state">还没有工单。</p> : <div className="operation-list">{data.tickets.map(ticket => <div className="operation-row" key={ticket.id}><div><strong>{ticket.title}</strong><span>{ticket.device_name || ticket.device_id} · {ticket.location_name || '未设置位置'} · {ticket.source === 'simulation' ? '模拟' : '实体'}</span><small>{ticket.description} · 更新于 {date(ticket.updated_at)}</small></div><div className="detail-actions"><span className="order-status">{operationStatusLabel(ticket.status)}</span>{canManage && <select aria-label={`为 ${ticket.title} 指派成员`} value={ticket.assignee_id ?? ''} onChange={event => void assignTicket(ticket.id, event.target.value)} disabled={saving}><option value="">指派成员</option>{data.assignees.map(assignee => <option value={assignee.id} key={assignee.id}>{assignee.username || assignee.id}</option>)}</select>}{canManage && (nextTicketStatuses[ticket.status] ?? []).map(next => <button type="button" className="secondary-button" key={next} disabled={saving} onClick={() => void updateTicket(ticket.id, next)}>{operationStatusLabel(next)}</button>)}</div></div>)}</div>}</article>
      {canManage && <article className="detail-card"><h3>创建工单</h3><form className="compact-form operation-form" onSubmit={createTicket}><label htmlFor="operation-source">来源<select id="operation-source" value={source} onChange={event => { const next = event.target.value as 'device' | 'simulation'; setSource(next); setDeviceId('') }}><option value="device">实体设备</option><option value="simulation">模拟设备</option></select></label><label htmlFor="operation-device">设备<select id="operation-device" value={deviceId} onChange={event => setDeviceId(event.target.value)} required><option value="">选择设备</option>{availableDevices.map(station => <option value={station.id} key={station.id}>{station.name} · {station.location || '未设置位置'}</option>)}</select></label><label htmlFor="operation-title">标题<input id="operation-title" value={title} maxLength={200} onChange={event => setTitle(event.target.value)} required /></label><label htmlFor="operation-description">描述<textarea id="operation-description" rows={4} value={description} maxLength={2000} onChange={event => setDescription(event.target.value)} required /></label><button type="submit" className="primary-button" disabled={saving}>创建工单</button></form></article>}
      {canManage && <article className="detail-card"><div className="section-heading"><div><h3>告警时序策略</h3><p>按位置配置告警延迟、恢复确认、升级和重复提醒，匹配 legacy operations 的 settings。</p></div></div><form className="compact-form operation-form" onSubmit={saveSettings}><label>位置<select value={settingsLocation} onChange={event => setSettingsLocation(event.target.value)} required><option value="">选择位置</option>{locations.map(value => <option value={value} key={value}>{value}</option>)}</select></label><label>首次告警延迟（秒）<input name="delay_seconds" type="number" min="1" max="86400" defaultValue={selectedSettings?.delay_seconds ?? 30} required /></label><label>恢复确认（秒）<input name="recovery_seconds" type="number" min="1" max="86400" defaultValue={selectedSettings?.recovery_seconds ?? 10} required /></label><label>升级延迟（秒）<input name="escalation_seconds" type="number" min="0" max="86400" defaultValue={selectedSettings?.escalation_seconds ?? 900} required /></label><label>重复提醒间隔（秒）<input name="reminder_seconds" type="number" min="60" max="86400" defaultValue={selectedSettings?.reminder_seconds ?? 300} required /></label><button type="submit" className="primary-button" disabled={saving || !settingsLocation}>保存时序策略</button></form></article>}
    </>}
    {silencing && <dialog open className="inline-dialog" aria-labelledby="silence-operation-title"><div className="dialog-heading"><h2 id="silence-operation-title">静默告警</h2><button type="button" className="secondary-button" onClick={() => setSilencing(null)}>取消</button></div><p>{silencing.device_name} · {operationKindLabel(silencing.kind)}</p><form className="compact-form" onSubmit={silence}><label htmlFor="operation-silence-until">静默至<input id="operation-silence-until" type="datetime-local" value={silenceUntil} onChange={event => setSilenceUntil(event.target.value)} required /></label><label htmlFor="operation-silence-reason">原因<textarea id="operation-silence-reason" rows={3} value={silenceReason} onChange={event => setSilenceReason(event.target.value)} required /></label><button type="submit" className="primary-button" disabled={saving}>确认静默</button></form></dialog>}
  </section>
}
