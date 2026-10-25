import { ActionButton } from './ActionButton'
import { useEffect, useMemo, useState, type ChangeEvent, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeOperationsResponse, operationKindLabel, operationSettingsFormKey, operationStatusLabel, type OperationAlert, type OperationAttachment, type OperationTicketEvent, type OperationsResponse } from './operations'
import { useOperatorScope } from './OperatorScopeContext'
import { useModalDialog } from './useModalDialog'
import { WorkspaceTabPanel, WorkspaceTabs } from './WorkspaceTabs'
import { Pagination } from './PaginationControl'
import { paginationMeta } from './pagination'
import { useLatestRequest } from './useLatestRequest'

type OperationsPageProps = { client: ApiClient; canRead: boolean; canManage: boolean; isPlatformAdmin: boolean; initialTicketId?: string }

const emptyData: OperationsResponse = { alerts: [], tickets: [], stations: [], assignees: [], settings: [], notifications: [], unread_notifications: 0, notification_page: 1, notification_page_size: 100, notification_total: 0 }

type TicketDetail = {
  id: string
  history: OperationTicketEvent[]
  attachments: OperationAttachment[]
  history_pagination?: unknown
  attachment_pagination?: unknown
}

const nextTicketStatuses: Record<string, string[]> = {
  open: ['assigned'], assigned: ['in_progress'], in_progress: ['resolved'], resolved: ['closed', 'open'], closed: ['open'],
}

function date(value: string): string {
  return value ? new Date(value).toLocaleString() : '时间未知'
}

function isSimulation(station: { type?: string }): boolean {
  return station.type === 'simulation'
}

export function OperationsPage({ client, canRead, canManage, isPlatformAdmin, initialTicketId = '' }: OperationsPageProps) {
  const [initialScope] = useState(() => {
    const params = new URLSearchParams(typeof window === 'undefined' ? '' : window.location.search)
    return { locationId: params.get('location_id')?.trim() || '' }
  })
  const [data, setData] = useState<OperationsResponse>(emptyData)
  const { operatorId } = useOperatorScope()
  const [location, setLocation] = useState(initialScope.locationId)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [view, setView] = useState<'tickets' | 'alerts' | 'settings'>('tickets')
  const [pages, setPages] = useState({ tickets: 1, alerts: 1, settings: 1 })
  const [pageSizes, setPageSizes] = useState({ tickets: 20, alerts: 20, settings: 20 })
  const [totals, setTotals] = useState({ tickets: 0, alerts: 0, settings: 0 })
  const [createOpen, setCreateOpen] = useState(false)
  const [title, setTitle] = useState('')
  const [description, setDescription] = useState('')
  const [deviceId, setDeviceId] = useState('')
  const [source, setSource] = useState<'device' | 'simulation'>('device')
  const [silencing, setSilencing] = useState<OperationAlert | null>(null)
  const [silenceUntil, setSilenceUntil] = useState('')
  const [silenceReason, setSilenceReason] = useState('')
  const [settingsLocation, setSettingsLocation] = useState('')
  const [ticketDetail, setTicketDetail] = useState<TicketDetail | null>(null)
  const [ticketDetailPages, setTicketDetailPages] = useState({ history: 1, attachments: 1 })
  const [ticketDetailPageSizes, setTicketDetailPageSizes] = useState({ history: 20, attachments: 20 })
  const [ticketDetailTotals, setTicketDetailTotals] = useState({ history: 0, attachments: 0 })
  const [ticketNote, setTicketNote] = useState('')
  const createModal = useModalDialog(createOpen, () => { if (!saving) setCreateOpen(false) })
  const ticketModal = useModalDialog(Boolean(ticketDetail), () => { if (!saving) setTicketDetail(null) })
  const settingsModal = useModalDialog(Boolean(settingsLocation), () => { if (!saving) setSettingsLocation('') })
  const silenceModal = useModalDialog(Boolean(silencing), () => { if (!saving) setSilencing(null) })
  const startRequest = useLatestRequest()

  const load = () => {
    const isCurrent = startRequest()
    if (!canRead) { if (isCurrent()) setLoading(false); return }
    setLoading(true)
    setError('')
    const params = new URLSearchParams()
    if (isPlatformAdmin && operatorId) params.set('tenant_id', operatorId)
    if (location) params.set('location_id', location)
    params.set('tickets_page', String(pages.tickets)); params.set('tickets_page_size', String(pageSizes.tickets))
    params.set('alerts_page', String(pages.alerts)); params.set('alerts_page_size', String(pageSizes.alerts))
    params.set('stations_page_size', '100'); params.set('assignees_page_size', '100')
    const query = params.toString() ? `?${params.toString()}` : ''
    client.get<unknown>(`/api/v1/operator/operations${query}`).then(response => {
      if (!isCurrent()) return
      const next = normalizeOperationsResponse(response)
      const root = typeof response === 'object' && response !== null ? response as Record<string, unknown> : {}
      const pagination = typeof root.pagination === 'object' && root.pagination !== null ? root.pagination as Record<string, unknown> : {}
      setData(next)
      setTotals({ tickets: paginationMeta(pagination.tickets, next.tickets.length).total, alerts: paginationMeta(pagination.alerts, next.alerts.length).total, settings: Array.from(new Set(next.stations.map(station => station.location).filter(Boolean))).length })
    }).catch(cause => { if (isCurrent()) setError(cause instanceof ApiError ? cause.message : '运维数据暂不可用，请稍后重试') }).finally(() => { if (isCurrent()) setLoading(false) })
  }

  useEffect(() => { load() }, [canRead, client, isPlatformAdmin, location, operatorId, pages, pageSizes, startRequest])

  const locations = useMemo(() => Array.from(new Set(data.stations.map(station => station.location).filter((value): value is string => Boolean(value)))).sort(), [data.stations])
  const visibleSettingsLocations = useMemo(() => locations.slice((pages.settings - 1) * pageSizes.settings, pages.settings * pageSizes.settings), [locations, pageSizes.settings, pages.settings])
  const availableDevices = data.stations.filter(station => (source === 'simulation') === isSimulation(station))

  const createTicket = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true); setError(''); setNotice('')
    try {
      await client.post('/api/v1/operator/operations/tickets', { device_id: deviceId, title, description, source })
      setTitle(''); setDescription(''); setDeviceId(''); setCreateOpen(false); setNotice('工单已创建。'); load()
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

  const openTicket = async (id: string, requestedPages = ticketDetailPages, requestedPageSizes = ticketDetailPageSizes) => {
    setSaving(true); setError('')
    try {
      const params = new URLSearchParams({
        history_page: String(requestedPages.history),
        history_page_size: String(requestedPageSizes.history),
        attachments_page: String(requestedPages.attachments),
        attachments_page_size: String(requestedPageSizes.attachments),
      })
      const next = await client.get<TicketDetail>(`/api/v1/operator/operations/tickets/${encodeURIComponent(id)}?${params.toString()}`)
      setTicketDetail(next)
      setTicketDetailTotals({
        history: paginationMeta(next.history_pagination, next.history.length).total,
        attachments: paginationMeta(next.attachment_pagination, next.attachments.length).total,
      })
    }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '工单详情暂不可用，请稍后重试') } finally { setSaving(false) }
  }

  useEffect(() => {
    if (!canRead || !canManage || !initialTicketId) return
    setTicketDetail(null)
    setTicketDetailPages({ history: 1, attachments: 1 })
    void openTicket(initialTicketId, { history: 1, attachments: 1 })
  }, [canRead, canManage, initialTicketId])

  const addNote = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!ticketDetail || !ticketNote.trim()) return
    setSaving(true); setError(''); setNotice('')
    try { await client.post(`/api/v1/operator/operations/tickets/${encodeURIComponent(ticketDetail.id)}/notes`, { note: ticketNote }); setTicketNote(''); setNotice('工单备注已添加。'); await openTicket(ticketDetail.id); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '工单备注添加失败，请稍后重试'); setSaving(false) }
  }

  const addAttachment = async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    if (!file || !ticketDetail) return
    setSaving(true); setError(''); setNotice('')
    try {
      const digest = await crypto.subtle.digest('SHA-256', await file.arrayBuffer())
      const sha256 = Array.from(new Uint8Array(digest), byte => byte.toString(16).padStart(2, '0')).join('')
      const ticketPath = `/api/v1/operator/operations/tickets/${encodeURIComponent(ticketDetail.id)}/attachments`
      const session = await client.post<{attachment: OperationAttachment; upload_url?: string; content_type?: string}>(ticketPath, {
        name: file.name, mime: file.type, size: file.size, sha256,
      })
      if (session.upload_url) {
        const uploaded = await fetch(session.upload_url, { method: 'PUT', headers: { 'Content-Type': session.content_type || file.type }, body: file })
        if (!uploaded.ok) throw new Error('RustFS upload failed')
        await client.post(`${ticketPath}/${encodeURIComponent(session.attachment.id)}/complete`, {})
      }
      setNotice('工单附件已上传。'); await openTicket(ticketDetail.id); load()
    } catch (cause) { setError(cause instanceof ApiError ? cause.message : '工单附件上传失败，请稍后重试'); setSaving(false) } finally { event.target.value = '' }
  }

  const downloadAttachment = async (attachment: OperationAttachment) => {
    setSaving(true); setError('')
    try {
      const { url } = await client.get<{url: string}>(`/api/v1/operator/operations/attachments/${encodeURIComponent(attachment.id)}`)
      const link = document.createElement('a')
      link.href = url; link.download = attachment.name; document.body.appendChild(link); link.click(); link.remove()
    } catch (cause) { setError(cause instanceof ApiError ? cause.message : '工单附件下载失败，请稍后重试') } finally { setSaving(false) }
  }

  const selectedSettings = data.settings.find(setting => setting.location_id === settingsLocation && (!isPlatformAdmin || !setting.operator_id || setting.operator_id === operatorId))
  const saveSettings = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setSaving(true); setError(''); setNotice('')
    const form = new FormData(event.currentTarget)
    try { await client.put('/api/v1/operator/operations/settings', { ...(isPlatformAdmin ? { tenant_id: operatorId } : {}), location_id: settingsLocation, delay_seconds: Number(form.get('delay_seconds')), recovery_seconds: Number(form.get('recovery_seconds')), escalation_seconds: Number(form.get('escalation_seconds')), reminder_seconds: Number(form.get('reminder_seconds')) }); setNotice('告警时序策略已保存。'); setSettingsLocation(''); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '告警时序策略保存失败，请稍后重试') } finally { setSaving(false) }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="operations-title"><div className="section-heading"><div><p className="eyebrow">DEALER OPERATIONS</p><h2 id="operations-title">告警与工单</h2></div></div><p className="empty-state">当前角色没有运维查看权限。</p></section>

  return <section className="page-panel operations-page" aria-labelledby="operations-title" aria-busy={loading || saving}>
    <header className="page-heading"><div><p className="eyebrow">DEALER OPERATIONS</p><h2 id="operations-title">告警与工单</h2><p className="page-description">调查设备故障，并跟踪负责处理的成员。关闭工单不会改变设备硬件状态。</p></div><div className="page-intro-actions"><ActionButton type="button" className="secondary-button" onClick={load} disabled={loading}>刷新</ActionButton>{canManage && <ActionButton ref={createModal.triggerRef} type="button" className="primary-button" onClick={() => setCreateOpen(true)} disabled={isPlatformAdmin && !operatorId} title={isPlatformAdmin && !operatorId ? '请先在左上角选择一个运营商' : undefined}>创建工单</ActionButton>}</div></header>
    {error && <p className="inline-error" role="alert">{error}</p>}{notice && <p className="save-status" role="status">{notice}</p>}
    <div className="operation-toolbar"><label htmlFor="operation-location">位置<select id="operation-location" value={location} onChange={event => { setLocation(event.target.value) }}><option value="">全部可见位置</option>{locations.map(value => <option value={value} key={value}>{value}</option>)}</select></label></div>
    {loading ? <div className="order-card skeleton" aria-label="正在加载运维数据" /> : <>
      <WorkspaceTabs id="operations" label="运维工作区" active={view} onChange={setView} tabs={[
        { id: 'tickets', label: '工单', count: totals.tickets },
        { id: 'alerts', label: '告警', count: totals.alerts },
        ...(canManage ? [{ id: 'settings' as const, label: '告警策略', count: totals.settings }] : []),
      ]} />
      <WorkspaceTabPanel id="operations" tab="tickets" label="工单" active={view === 'tickets'}><article className="detail-card"><div className="section-heading"><div><h3>工单</h3><p className="page-description">工单依次经过待处理、已分派、处理中、已解决和已关闭。</p></div><span>{data.tickets.length} 条</span></div>{data.tickets.length === 0 ? <p className="empty-state">还没有工单。使用页面顶部的“创建工单”开始处理任务。</p> : <div className="operation-list">{data.tickets.map(ticket => <div className="operation-row" key={ticket.id}><div><strong>{ticket.title}</strong><span>{ticket.device_name || ticket.device_id} · {ticket.location_name || '未设置位置'} · {ticket.source === 'simulation' ? '模拟' : '实体'}</span><small>{ticket.description} · 更新于 {date(ticket.updated_at)}</small></div><div className="detail-actions"><span className="order-status">{operationStatusLabel(ticket.status)}</span><ActionButton type="button" className="secondary-button" disabled={saving} onClick={event => { ticketModal.rememberTrigger(event.currentTarget); setTicketDetailPages({ history: 1, attachments: 1 }); void openTicket(ticket.id, { history: 1, attachments: 1 }) }}>查看工单</ActionButton></div></div>)}</div>}</article></WorkspaceTabPanel>
      <WorkspaceTabPanel id="operations" tab="alerts" label="告警" active={view === 'alerts'}><article className="detail-card"><div className="section-heading"><div><h3>告警</h3><p className="page-description">恢复依赖新鲜的设备观测。</p></div><span>{data.alerts.filter(alert => alert.status !== 'resolved').length} 条未解决</span></div>{data.alerts.length === 0 ? <p className="empty-state">当前范围没有告警。</p> : <div className="operation-list">{data.alerts.map(alert => <div className="operation-row" key={alert.id}><div><strong>{alert.device_name || alert.device_id}</strong><span>{alert.location_name || '未设置位置'} · {operationKindLabel(alert.kind)} · {alert.source === 'simulation' ? '模拟' : '实体'}</span><small>{alert.reason || '暂无原因'} · 更新于 {date(alert.updated_at)}</small></div><div className="detail-actions">{alert.status !== 'resolved' && canManage && <><ActionButton type="button" className="secondary-button" disabled={saving} onClick={() => void acknowledge(alert)}>确认</ActionButton><ActionButton type="button" className="secondary-button" disabled={saving} onClick={event => { silenceModal.rememberTrigger(event.currentTarget); setSilencing(alert); setSilenceUntil(''); setSilenceReason('') }}>静默</ActionButton></>}</div></div>)}</div>}</article></WorkspaceTabPanel>
      {canManage && <WorkspaceTabPanel id="operations" tab="settings" label="告警策略" active={view === 'settings'}><article className="detail-card"><div className="section-heading"><div><h3>告警时序策略</h3><p>按位置查看告警延迟、恢复确认、升级和重复提醒；编辑任务在弹窗内完成。</p></div></div>{locations.length === 0 ? <p className="empty-state">当前范围没有可配置的位置。</p> : <div className="operation-list">{visibleSettingsLocations.map(value => { const setting = data.settings.find(item => item.location_id === value && (!isPlatformAdmin || !item.operator_id || item.operator_id === operatorId)); return <div className="operation-row" key={value}><div><strong>{value}</strong><span>首次延迟 {setting?.delay_seconds ?? 30}s · 恢复 {setting?.recovery_seconds ?? 10}s</span><small>升级 {setting?.escalation_seconds ?? 900}s · 重复提醒 {setting?.reminder_seconds ?? 300}s</small></div><ActionButton type="button" className="secondary-button" onClick={event => { settingsModal.rememberTrigger(event.currentTarget); setSettingsLocation(value) }}>编辑时序</ActionButton></div> })}</div>}</article></WorkspaceTabPanel>}
      <Pagination label={`${view === 'tickets' ? '工单' : view === 'alerts' ? '告警' : '告警策略'}分页`} page={pages[view]} pageSize={pageSizes[view]} total={totals[view]} loading={loading} onPageChange={value => setPages(current => ({ ...current, [view]: value }))} onPageSizeChange={value => { setPages(current => ({ ...current, [view]: 1 })); setPageSizes(current => ({ ...current, [view]: value })) }} />
    </>}
    {createOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={createModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="create-operation-title" aria-busy={saving}><div className="dialog-heading"><h2 id="create-operation-title">创建工单</h2><ActionButton type="button" className="text-button" onClick={() => setCreateOpen(false)} disabled={saving} aria-label="关闭创建工单窗口">×</ActionButton></div><p>选择设备并说明需要处理的问题；创建后可在工单详情中指派成员。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="compact-form operation-form" onSubmit={createTicket}><label htmlFor="operation-source">来源<select id="operation-source" value={source} onChange={event => { const next = event.target.value as 'device' | 'simulation'; setSource(next); setDeviceId('') }}><option value="device">实体设备</option><option value="simulation">模拟设备</option></select></label><label htmlFor="operation-device">设备<select id="operation-device" value={deviceId} onChange={event => setDeviceId(event.target.value)} required><option value="">选择设备</option>{availableDevices.map(station => <option value={station.id} key={station.id}>{station.name} · {station.location || '未设置位置'}</option>)}</select></label><label htmlFor="operation-title">标题<input id="operation-title" value={title} maxLength={200} onChange={event => setTitle(event.target.value)} required /></label><label htmlFor="operation-description">描述<textarea id="operation-description" rows={4} value={description} maxLength={2000} onChange={event => setDescription(event.target.value)} required /></label><div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => setCreateOpen(false)} disabled={saving}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={saving}>{saving ? '创建中…' : '创建工单'}</ActionButton></div></form></dialog></div>}
    {ticketDetail && <div className="dialog-backdrop" role="presentation"><dialog ref={ticketModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="operation-ticket-detail-title" aria-busy={saving}><div className="dialog-heading"><h2 id="operation-ticket-detail-title">工单详情</h2><ActionButton type="button" className="text-button" onClick={() => setTicketDetail(null)} disabled={saving} aria-label="关闭工单详情">×</ActionButton></div>{error && <p className="inline-error" role="alert">{error}</p>}{(() => { const ticket = data.tickets.find(item => item.id === ticketDetail.id); return ticket ? <><p><strong>{ticket.title}</strong> · {ticket.device_name || ticket.device_id} · {operationStatusLabel(ticket.status)}</p><p>{ticket.description}</p>{canManage && <div className="dialog-task-grid"><label>指派成员<select aria-label={`为 ${ticket.title} 指派成员`} value={ticket.assignee_id ?? ''} onChange={event => void assignTicket(ticket.id, event.target.value)} disabled={saving}><option value="">指派成员</option>{data.assignees.map(assignee => <option value={assignee.id} key={assignee.id}>{assignee.username || assignee.id}</option>)}</select></label><div><span className="field-label">更新状态</span><div className="button-row">{(nextTicketStatuses[ticket.status] ?? []).map(next => <ActionButton type="button" className="secondary-button" key={next} disabled={saving} onClick={() => void updateTicket(ticket.id, next)}>{operationStatusLabel(next)}</ActionButton>)}</div></div></div>}</> : null })()}<form className="compact-form operation-form" onSubmit={addNote}><label htmlFor="operation-ticket-note">新增备注<textarea id="operation-ticket-note" rows={3} value={ticketNote} onChange={event => setTicketNote(event.target.value)} maxLength={2000} required /></label><ActionButton type="submit" className="primary-button" disabled={saving}>添加备注</ActionButton></form><label htmlFor="operation-ticket-attachment">上传附件（PNG/JPEG/PDF，单个不超过 2 MiB）<input id="operation-ticket-attachment" type="file" accept="image/png,image/jpeg,application/pdf" onChange={event => void addAttachment(event)} disabled={saving} /></label><h3>处理历史</h3>{ticketDetail.history.length === 0 ? <p className="empty-state">暂无处理历史。</p> : <div className="operation-list">{ticketDetail.history.map(event => <div className="operation-row" key={event.id}><div><strong>{event.action}</strong><small>{event.reason || '无原因'} · {date(event.created_at)}</small></div></div>)}</div>}<Pagination label="工单处理历史分页" page={ticketDetailPages.history} pageSize={ticketDetailPageSizes.history} total={ticketDetailTotals.history} loading={saving} onPageChange={value => { const next = { ...ticketDetailPages, history: value }; setTicketDetailPages(next); void openTicket(ticketDetail.id, next) }} onPageSizeChange={value => { const nextPages = { ...ticketDetailPages, history: 1 }; const nextSizes = { ...ticketDetailPageSizes, history: value }; setTicketDetailPages(nextPages); setTicketDetailPageSizes(nextSizes); void openTicket(ticketDetail.id, nextPages, nextSizes) }} /><h3>附件</h3>{ticketDetail.attachments.length === 0 ? <p className="empty-state">暂无附件。</p> : <div className="operation-list">{ticketDetail.attachments.map(attachment => <div className="operation-row" key={attachment.id}><div><strong>{attachment.name}</strong><small>{attachment.mime} · {Math.ceil(attachment.size / 1024)} KiB · {date(attachment.created_at)}</small></div><ActionButton type="button" className="secondary-button" onClick={() => void downloadAttachment(attachment)} disabled={saving}>下载</ActionButton></div>)}</div>}<Pagination label="工单附件分页" page={ticketDetailPages.attachments} pageSize={ticketDetailPageSizes.attachments} total={ticketDetailTotals.attachments} loading={saving} onPageChange={value => { const next = { ...ticketDetailPages, attachments: value }; setTicketDetailPages(next); void openTicket(ticketDetail.id, next) }} onPageSizeChange={value => { const nextPages = { ...ticketDetailPages, attachments: 1 }; const nextSizes = { ...ticketDetailPageSizes, attachments: value }; setTicketDetailPages(nextPages); setTicketDetailPageSizes(nextSizes); void openTicket(ticketDetail.id, nextPages, nextSizes) }} /></dialog></div>}
    {settingsLocation && <div className="dialog-backdrop" role="presentation"><dialog ref={settingsModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="operation-settings-title" aria-busy={saving}><div className="dialog-heading"><h2 id="operation-settings-title">编辑告警时序</h2><ActionButton type="button" className="text-button" onClick={() => setSettingsLocation('')} disabled={saving} aria-label="关闭告警时序设置">×</ActionButton></div><p>{settingsLocation}。所有时间均以秒为单位。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form key={operationSettingsFormKey(settingsLocation)} className="compact-form operation-form" onSubmit={saveSettings}><label>首次告警延迟<input name="delay_seconds" type="number" min="1" max="86400" defaultValue={selectedSettings?.delay_seconds ?? 30} required /></label><label>恢复确认<input name="recovery_seconds" type="number" min="1" max="86400" defaultValue={selectedSettings?.recovery_seconds ?? 10} required /></label><label>升级延迟<input name="escalation_seconds" type="number" min="0" max="86400" defaultValue={selectedSettings?.escalation_seconds ?? 900} required /></label><label>重复提醒间隔<input name="reminder_seconds" type="number" min="60" max="86400" defaultValue={selectedSettings?.reminder_seconds ?? 300} required /></label><div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => setSettingsLocation('')} disabled={saving}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={saving}>保存时序策略</ActionButton></div></form></dialog></div>}
    {silencing && <div className="dialog-backdrop" role="presentation"><dialog ref={silenceModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="silence-operation-title" aria-busy={saving}><div className="dialog-heading"><h2 id="silence-operation-title">静默告警</h2><ActionButton type="button" className="text-button" onClick={() => setSilencing(null)} disabled={saving} aria-label="关闭静默告警窗口">×</ActionButton></div><p>{silencing.device_name} · {operationKindLabel(silencing.kind)}</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="compact-form" onSubmit={silence}><label htmlFor="operation-silence-until">静默至<input id="operation-silence-until" type="datetime-local" value={silenceUntil} onChange={event => setSilenceUntil(event.target.value)} required /></label><label htmlFor="operation-silence-reason">原因<textarea id="operation-silence-reason" rows={3} value={silenceReason} onChange={event => setSilenceReason(event.target.value)} required /></label><div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => setSilencing(null)} disabled={saving}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={saving}>确认静默</ActionButton></div></form></dialog></div>}
  </section>
}
