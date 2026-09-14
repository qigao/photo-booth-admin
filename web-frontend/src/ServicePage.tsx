import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { createServiceTicketLinkPayload, isServiceHelpPath, normalizeServiceResponse, serviceRequestStatusLabel, serviceTicketHref, serviceWarrantyLabel, type ServiceDevice, type ServiceRequest, type ServiceResponse } from './service'
import { useOperatorScope } from './OperatorScopeContext'
import { useModalDialog } from './useModalDialog'
import { WorkspaceTabPanel, WorkspaceTabs } from './WorkspaceTabs'
import { Pagination } from './PaginationControl'
import { paginationMeta } from './pagination'

type ServicePageProps = { client: ApiClient; canRead: boolean; canManage: boolean; isPlatformAdmin: boolean; onOpenTicket: (ticketId: string, operatorId?: string) => void }
const emptyData: ServiceResponse = { source: 'device', locations: [], devices: [], device_total: 0, requests: [], total: 0, warranty_history: [] }
const requestActions: Record<string, string[]> = { submitted: ['confirm', 'reject', 'cancel'], confirmed: ['ship', 'cancel'], shipped: ['receive', 'cancel'] }
const actionLabels: Record<string, string> = { confirm: '确认申请', reject: '拒绝', cancel: '取消', ship: '标记发货', receive: '确认收货' }

function date(value: string): string { return value ? new Date(value).toLocaleString() : '时间未知' }

export function ServicePage({ client, canRead, canManage, isPlatformAdmin, onOpenTicket }: ServicePageProps) {
  const helpPath = isServiceHelpPath(window.location.pathname + window.location.search)
  const helpSource = new URLSearchParams(window.location.search).get('source') === 'simulation' ? 'simulation' : 'device'
  const [data, setData] = useState<ServiceResponse>(emptyData)
  const { operatorId } = useOperatorScope()
  const [source, setSource] = useState<'device' | 'simulation'>('device')
  const [location, setLocation] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [view, setView] = useState<'requests' | 'devices'>('requests')
  const [pages, setPages] = useState({ requests: 1, devices: 1 })
  const [pageSizes, setPageSizes] = useState({ requests: 20, devices: 20 })
  const [detailPages, setDetailPages] = useState({ requests: 1, warranty: 1 })
  const [detailPageSizes, setDetailPageSizes] = useState({ requests: 20, warranty: 20 })
  const [detailTotals, setDetailTotals] = useState({ requests: 0, warranty: 0 })
  const [requestOpen, setRequestOpen] = useState(false)
  const [warrantyDevice, setWarrantyDevice] = useState<ServiceDevice | null>(null)
  const [warranty, setWarranty] = useState({ startDate: '', endDate: '', contactName: '', contactEmail: '', contactPhone: '', notes: '', reason: '' })
  const [request, setRequest] = useState({ deviceId: '', locationId: '', model: '', paper: '0', ribbon: '0', reason: '' })
  const [detailDevice, setDetailDevice] = useState<ServiceDevice | null>(null)
  const [detailData, setDetailData] = useState<ServiceResponse | null>(null)
  const [linkTicketId, setLinkTicketId] = useState('')
  const [linkReason, setLinkReason] = useState('')
  const [requestLinkTarget, setRequestLinkTarget] = useState<ServiceRequest | null>(null)
  const [requestLinkTicketId, setRequestLinkTicketId] = useState('')
  const [requestLinkReason, setRequestLinkReason] = useState('')
  const [transitionTarget, setTransitionTarget] = useState<ServiceRequest | null>(null)
  const [transitionAction, setTransitionAction] = useState('')
  const [transitionReason, setTransitionReason] = useState('')
  const [transitionReference, setTransitionReference] = useState('')
  const requestModal = useModalDialog(requestOpen, () => { if (!saving) setRequestOpen(false) })
  const warrantyModal = useModalDialog(Boolean(warrantyDevice), () => { if (!saving) setWarrantyDevice(null) })
  const detailModal = useModalDialog(Boolean(detailDevice && detailData), () => { if (!saving) { setDetailDevice(null); setDetailData(null) } })
  const requestLinkModal = useModalDialog(Boolean(requestLinkTarget), () => { if (!saving) setRequestLinkTarget(null) })
  const transitionModal = useModalDialog(Boolean(transitionTarget), () => { if (!saving) setTransitionTarget(null) })

  const scopeQuery = isPlatformAdmin && operatorId ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''
  const withScope = (path: string): string => `${path}${scopeQuery}`
  const operatorLinkSuffix = isPlatformAdmin && operatorId ? `&operator_id=${encodeURIComponent(operatorId)}` : ''

  const load = () => {
    if (!canRead || helpPath) { setLoading(false); return }
    setLoading(true); setError('')
    const params = new URLSearchParams({ source })
    if (location) params.set('location_id', location)
    if (isPlatformAdmin && operatorId) params.set('tenant_id', operatorId)
    params.set('requests_page', String(pages.requests)); params.set('requests_page_size', String(pageSizes.requests))
    params.set('devices_page', String(pages.devices)); params.set('devices_page_size', String(pageSizes.devices))
    client.get<unknown>(`/api/v1/operator/service?${params}`).then(response => setData(normalizeServiceResponse(response))).catch(cause => setError(cause instanceof ApiError ? cause.message : '服务记录暂不可用，请稍后重试')).finally(() => setLoading(false))
  }

  useEffect(() => { load() }, [canRead, client, helpPath, isPlatformAdmin, location, operatorId, source, pages, pageSizes])
  const locations = useMemo(() => data.locations.slice().sort((a, b) => a.name.localeCompare(b.name)), [data.locations])
  const openWarranty = (device: ServiceDevice) => {
    setWarrantyDevice(device)
    setWarranty({ startDate: device.warranty?.start_date ?? '', endDate: device.warranty?.end_date ?? '', contactName: device.warranty?.contact_name ?? '', contactEmail: device.warranty?.contact_email ?? '', contactPhone: device.warranty?.contact_phone ?? '', notes: device.warranty?.notes ?? '', reason: '' })
  }

  const openDetail = async (device: ServiceDevice, requestedPages = detailPages, requestedPageSizes = detailPageSizes) => {
    setSaving(true); setError('')
    try { setDetailDevice(device); const params = new URLSearchParams({ source, requests_page: String(requestedPages.requests), requests_page_size: String(requestedPageSizes.requests), warranty_page: String(requestedPages.warranty), warranty_page_size: String(requestedPageSizes.warranty) }); if (isPlatformAdmin) params.set('tenant_id', operatorId); const response = await client.get<unknown>(`/api/v1/operator/service/devices/${encodeURIComponent(device.device_id)}?${params}`); const next = normalizeServiceResponse(response); const root = typeof response === 'object' && response !== null ? response as Record<string, unknown> : {}; const pagination = typeof root.pagination === 'object' && root.pagination !== null ? root.pagination as Record<string, unknown> : {}; setDetailData(next); setDetailTotals({ requests: paginationMeta(pagination.requests, next.requests.length).total, warranty: paginationMeta(pagination.warranty, next.warranty_history.length).total }) }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '服务详情暂不可用，请稍后重试') } finally { setSaving(false) }
  }

  const linkTicket = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const device = detailData?.devices[0]
    if (!device || !linkTicketId || !linkReason.trim()) return
    setSaving(true); setError(''); setNotice('')
    try { await client.post(withScope('/api/v1/operator/service/tickets'), createServiceTicketLinkPayload({ kind: 'device', id: device.device_id, source, revision: device.warranty?.revision ?? 0, custody_id: device.custody_id }, linkTicketId, linkReason)); setLinkTicketId(''); setLinkReason(''); setNotice('维修工单已关联。'); await openDetail(device); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '维修工单关联失败，请稍后重试') } finally { setSaving(false) }
  }

  const openRequestLink = (item: ServiceRequest) => {
    setRequestLinkTarget(item); setRequestLinkTicketId(''); setRequestLinkReason('')
  }

  const linkRequestTicket = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!requestLinkTarget || !requestLinkTicketId || !requestLinkReason.trim()) return
    setSaving(true); setError(''); setNotice('')
    try { await client.post(withScope('/api/v1/operator/service/tickets'), createServiceTicketLinkPayload({ kind: 'request', id: requestLinkTarget.id, source: requestLinkTarget.source, revision: requestLinkTarget.revision, custody_id: requestLinkTarget.custody_id }, requestLinkTicketId, requestLinkReason)); setRequestLinkTarget(null); setNotice('维修工单已关联。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '维修工单关联失败，请稍后重试') } finally { setSaving(false) }
  }

  const saveWarranty = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!warrantyDevice) return
    setSaving(true); setError(''); setNotice('')
    try { await client.post(withScope('/api/v1/operator/service/warranties'), { device_id: warrantyDevice.device_id, source, start_date: warranty.startDate, end_date: warranty.endDate, contact_name: warranty.contactName, contact_email: warranty.contactEmail, contact_phone: warranty.contactPhone, notes: warranty.notes, reason: warranty.reason, expected_custody_id: warrantyDevice.custody_id, expected_revision: warrantyDevice.warranty?.revision ?? 0 }); setWarrantyDevice(null); setNotice('保修记录已保存为新 revision。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '保修记录保存失败，请稍后重试') } finally { setSaving(false) }
  }

  const createRequest = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setSaving(true); setError(''); setNotice('')
    const selected = data.devices.find(device => device.device_id === request.deviceId)
    try { await client.post(withScope('/api/v1/operator/service/requests'), { device_id: request.deviceId, location_id: selected?.location_id ?? (request.locationId || location), model: selected?.model || request.model, source, paper: Number(request.paper), ribbon: Number(request.ribbon), reason: request.reason, ...(selected?.custody_id ? { expected_custody_id: selected.custody_id } : {}) }); setRequest({ deviceId: '', locationId: '', model: '', paper: '0', ribbon: '0', reason: '' }); setRequestOpen(false); setNotice('补给申请已提交。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '补给申请创建失败，请稍后重试') } finally { setSaving(false) }
  }

  const openTransition = (item: ServiceRequest, action: string) => {
    setTransitionTarget(item); setTransitionAction(action); setTransitionReason(''); setTransitionReference('')
  }

  const transitionRequest = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!transitionTarget || !transitionAction || !transitionReason.trim()) return
    const id = transitionTarget.id; const action = transitionAction; const reason = transitionReason.trim(); const reference = transitionReference.trim()
    setSaving(true); setError(''); setNotice('')
    try { await client.patch(withScope(`/api/v1/operator/service/requests/${encodeURIComponent(id)}/status`), { action, reason, reference }); setTransitionTarget(null); setTransitionAction(''); setNotice('补给申请状态已更新。'); load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '补给申请状态更新失败，请稍后重试') } finally { setSaving(false) }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="service-title"><div className="section-heading"><div><p className="eyebrow">SERVICE CENTER</p><h2 id="service-title">服务中心</h2></div></div><p className="empty-state">当前角色没有服务中心查看权限。</p></section>

  if (helpPath) return <section className="page-panel service-help" aria-labelledby="service-help-title">
    <header className="page-heading"><div><p className="eyebrow">DEALER SERVICE</p><h2 id="service-help-title">服务中心使用说明</h2><p className="page-description">记录服务信息和补给历史，但不改变维修工单状态机。</p></div></header>
    <p><a className="secondary-button" href={`/service?source=${helpSource}${operatorLinkSuffix}`}>返回服务记录</a></p>
    <article className="detail-card"><h3>保修与联系人</h3><p>打开设备并选择“更新保修记录”，填写包含首尾日期的 UTC 日历、服务联系人和本次修改原因。没有保修记录时显示为未知；日期来自运营团队，不代表厂商验证。</p><p>每次更新都会保留之前的 revision，并保存设备和位置身份。设备转移后，接收方不会看到原运营商的私有联系人信息。</p></article>
    <article className="detail-card"><h3>创建补给申请</h3><ol><li>选择收货位置和设备型号；从设备服务记录开始时，会同时绑定设备和当前 custody。</li><li>分别填写纸张张数和色带打印次数，至少一个数量大于零。它们是库存单位，不是包或卷。</li><li>填写申请原因并提交。来源、型号、数量和收货位置会固定在申请上；设备移动不会改写原申请位置。</li></ol><p>服务中心只记录团队操作，不会自动下供应商订单、扣款或联系外部人员。</p></article>
    <article className="detail-card"><h3>确认、发货与收货</h3><ol><li>已提交：确认、拒绝或取消。</li><li>已确认：记录发货及物流/运单参考号，或取消。</li><li>已发货：使用收货参考号确认完整收货；库存只在原申请位置入账一次。</li></ol><p><strong>不支持部分收货。</strong>数量不符或货物损坏时保持“已发货”，并关联已有运维工单处理差异。</p><p>已收货、已拒绝和已取消是终态；已收货申请不能取消。</p></article>
    <article className="detail-card"><h3>关联维修工单</h3><p>设备详情和补给申请都可以选择已有的匹配工单。关联只记录服务目标、revision 和 custody，不会复制第二套维修状态；打开原工单即可查看或修改其状态、备注和历史。</p><p>候选工单必须匹配运营商、来源、位置、设备和当前 custody。设备转移后，不能仅凭相同设备 ID 关联旧 custody 的工单。</p></article>
    <article className="detail-card"><h3>权限与安全重试</h3><p>读取需要对应位置的服务权限，修改需要服务管理权限；工单关联还需要工单访问权限。每次提交都会重新检查权限、revision 和 custody，过期 revision 会被拒绝。</p><p>如果同一条记录已被其他人修改，请刷新服务页后再提交。</p></article>
  </section>

  return <section className="page-panel service-page" aria-labelledby="service-title" aria-busy={loading || saving}>
    <header className="page-heading"><div><p className="eyebrow">SERVICE CENTER</p><h2 id="service-title">服务中心</h2><p className="page-description">记录设备保修、服务联系人和耗材补给申请。</p></div><div className="page-intro-actions"><a className="secondary-button" href={`/service/help?source=${source}${operatorLinkSuffix}`}>服务说明</a><button type="button" className="secondary-button" onClick={load} disabled={loading}>刷新</button>{canManage && <button ref={requestModal.triggerRef} type="button" className="primary-button" onClick={() => setRequestOpen(true)} disabled={isPlatformAdmin && !operatorId} title={isPlatformAdmin && !operatorId ? '请先在左上角选择一个运营商' : undefined}>新建补给申请</button>}</div></header>
    {error && <p className="inline-error" role="alert">{error}</p>}{notice && <p className="save-status" role="status">{notice}</p>}
    <div className="service-toolbar"><label htmlFor="service-source">记录来源<select id="service-source" value={source} onChange={event => { setSource(event.target.value as 'device' | 'simulation'); setLocation('') }}><option value="device">实体设备</option><option value="simulation">模拟设备</option></select></label><label htmlFor="service-location">位置<select id="service-location" value={location} onChange={event => setLocation(event.target.value)}><option value="">全部可见位置</option>{locations.map(item => <option value={item.id} key={item.id}>{item.name}</option>)}</select></label></div>
    {loading ? <div className="order-card skeleton" aria-label="正在加载服务记录" /> : <>
      <WorkspaceTabs id="service" label="服务工作区" active={view} onChange={setView} tabs={[{ id: 'requests', label: '补给申请', count: data.total }, { id: 'devices', label: '设备服务', count: data.device_total }]} />
      <WorkspaceTabPanel id="service" tab="requests" label="补给申请" active={view === 'requests'}><article className="detail-card"><div className="section-heading"><div><h3>补给申请</h3><p className="page-description">数量是纸张张数和色带打印次数；这里只记录申请，不直接下单或扣款。</p></div><span>{data.total} 条</span></div>{data.requests.length === 0 ? <p className="empty-state">当前范围没有补给申请。使用页面顶部的“新建补给申请”开始。</p> : <div className="service-request-list">{data.requests.map(item => <article className="service-request-card" key={item.id}><div><h4>{item.model}</h4><p>{item.device_id || '位置库存'} · 纸张 {item.paper} · 色带 {item.ribbon}</p><p>{item.reason} · {date(item.created_at)}</p>{item.ticket_links.length > 0 && <div className="ticket-link-list" aria-label="已关联维修工单">{item.ticket_links.map(link => <a className="text-button" href={serviceTicketHref(link.ticket_id)} key={link.id} aria-label={`打开原工单：${link.title}`} onClick={event => { event.preventDefault(); onOpenTicket(link.ticket_id, isPlatformAdmin ? operatorId : undefined) }}>工单：{link.title} · {link.status} · Revision {link.revision}（打开原工单）</a>)}</div>}</div><div className="detail-actions"><span className="order-status">{serviceRequestStatusLabel(item.status)}</span>{canManage && item.ticket_candidates.length > 0 && <button type="button" className="secondary-button" disabled={saving} onClick={event => { requestLinkModal.rememberTrigger(event.currentTarget); openRequestLink(item) }}>关联维修工单</button>}{canManage && (requestActions[item.status] ?? []).map(action => <button type="button" className="secondary-button" key={action} disabled={saving} onClick={event => { transitionModal.rememberTrigger(event.currentTarget); openTransition(item, action) }}>{actionLabels[action]}</button>)}</div></article>)}</div>}</article></WorkspaceTabPanel>
      <WorkspaceTabPanel id="service" tab="devices" label="设备服务" active={view === 'devices'}><article className="detail-card"><div className="section-heading"><div><h3>设备保修和联系人</h3><p className="page-description">日期使用 UTC 日历；保修记录不会自动向厂商验证。</p></div><span>{data.device_total} 台</span></div>{data.devices.length === 0 ? <p className="empty-state">当前筛选没有设备服务记录。</p> : <div className="service-grid">{data.devices.map(device => <article className="service-card" key={device.device_id}><h3>{device.device_name || device.device_id}</h3><p>{device.location_name || '未设置位置'} · {device.model || '设备'} · {device.device_serial || '无序列号'}</p><p><span className="role-badge">{device.current ? '当前托管' : '历史托管'}</span> <span className="order-status">{serviceWarrantyLabel(device.warranty_status)}</span></p>{device.warranty ? <dl className="service-facts"><div><dt>保修日期</dt><dd>{device.warranty.start_date} – {device.warranty.end_date}</dd></div><div><dt>联系人</dt><dd>{device.warranty.contact_name || '未记录'}</dd></div><div><dt>电话</dt><dd>{device.warranty.contact_phone || '未记录'}</dd></div><div><dt>Revision</dt><dd>{device.warranty.revision} · {date(device.warranty.created_at)}</dd></div></dl> : <p className="empty-state">尚未记录保修日期或服务联系人。</p>}<div className="detail-actions"><button type="button" className="secondary-button" onClick={event => { const firstPages = { requests: 1, warranty: 1 }; detailModal.rememberTrigger(event.currentTarget); setDetailPages(firstPages); void openDetail(device, firstPages) }}>查看服务历史</button>{canManage && device.current && <button type="button" className="secondary-button" onClick={event => { warrantyModal.rememberTrigger(event.currentTarget); openWarranty(device) }}>更新保修记录</button>}</div></article>)}</div>}</article></WorkspaceTabPanel>
      <Pagination label={`${view === 'requests' ? '补给申请' : '设备服务'}分页`} page={pages[view]} pageSize={pageSizes[view]} total={view === 'requests' ? data.total : data.device_total} loading={loading} onPageChange={value => setPages(current => ({ ...current, [view]: value }))} onPageSizeChange={value => { setPages(current => ({ ...current, [view]: 1 })); setPageSizes(current => ({ ...current, [view]: value })) }} />
    {requestOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={requestModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="service-request-title" aria-busy={saving}><div className="dialog-heading"><h2 id="service-request-title">新建补给申请</h2><button type="button" className="text-button" onClick={() => setRequestOpen(false)} disabled={saving} aria-label="关闭补给申请窗口">×</button></div><p>记录纸张和色带需求；这里只创建申请，不会自动下单或扣款。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="compact-form service-form" onSubmit={createRequest}><label htmlFor="service-request-device">关联设备<select id="service-request-device" value={request.deviceId} onChange={event => setRequest(current => ({ ...current, deviceId: event.target.value }))}><option value="">位置库存申请</option>{data.devices.filter(device => device.current).map(device => <option value={device.device_id} key={device.device_id}>{device.device_name} · {device.location_name}</option>)}</select></label><label htmlFor="service-request-location">补给位置<select id="service-request-location" value={request.locationId || location} onChange={event => setRequest(current => ({ ...current, locationId: event.target.value }))} required={!request.deviceId}><option value="">请选择位置</option>{locations.map(item => <option value={item.id} key={item.id}>{item.name}</option>)}</select></label><label htmlFor="service-request-model">设备型号 / 机型<input id="service-request-model" value={request.model} onChange={event => setRequest(current => ({ ...current, model: event.target.value }))} required={!request.deviceId} /></label><div className="service-quantity-grid"><label htmlFor="service-request-paper">纸张数量<input id="service-request-paper" type="number" min="0" step="1" value={request.paper} onChange={event => setRequest(current => ({ ...current, paper: event.target.value }))} /></label><label htmlFor="service-request-ribbon">色带打印次数<input id="service-request-ribbon" type="number" min="0" step="1" value={request.ribbon} onChange={event => setRequest(current => ({ ...current, ribbon: event.target.value }))} /></label></div><label htmlFor="service-request-reason">申请原因<textarea id="service-request-reason" rows={3} value={request.reason} onChange={event => setRequest(current => ({ ...current, reason: event.target.value }))} required /></label><div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setRequestOpen(false)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>{saving ? '提交中…' : '提交申请'}</button></div></form></dialog></div>}
    {requestLinkTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={requestLinkModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="service-request-ticket-title" aria-busy={saving}><div className="dialog-heading"><h2 id="service-request-ticket-title">关联补给申请工单</h2><button type="button" className="text-button" onClick={() => setRequestLinkTarget(null)} disabled={saving} aria-label="关闭关联工单窗口">×</button></div><p>{requestLinkTarget.model} · Revision {requestLinkTarget.revision}</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="compact-form service-form" onSubmit={linkRequestTicket}><label htmlFor="service-request-ticket-link">选择已有工单<select id="service-request-ticket-link" value={requestLinkTicketId} onChange={event => setRequestLinkTicketId(event.target.value)} required><option value="">请选择工单</option>{requestLinkTarget.ticket_candidates.map(item => <option value={item.id} key={item.id}>{item.title} · {item.status}</option>)}</select></label><label htmlFor="service-request-ticket-link-reason">关联原因<textarea id="service-request-ticket-link-reason" rows={2} value={requestLinkReason} onChange={event => setRequestLinkReason(event.target.value)} maxLength={1000} required /></label><div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setRequestLinkTarget(null)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>关联工单</button></div></form></dialog></div>}
    {transitionTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={transitionModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="service-transition-title" aria-busy={saving}><div className="dialog-heading"><h2 id="service-transition-title">{actionLabels[transitionAction] || '更新申请状态'}</h2><button type="button" className="text-button" onClick={() => setTransitionTarget(null)} disabled={saving} aria-label="关闭状态更新窗口">×</button></div><p>{transitionTarget.model} · {serviceRequestStatusLabel(transitionTarget.status)}</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="compact-form service-form" onSubmit={transitionRequest}><label htmlFor="service-transition-reason">原因 / 证据<textarea id="service-transition-reason" rows={3} value={transitionReason} onChange={event => setTransitionReason(event.target.value)} maxLength={1000} required autoFocus /></label>{(transitionAction === 'ship' || transitionAction === 'receive') && <label htmlFor="service-transition-reference">物流或收货参考号<input id="service-transition-reference" value={transitionReference} onChange={event => setTransitionReference(event.target.value)} maxLength={255} /></label>}<div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setTransitionTarget(null)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>{saving ? '提交中…' : '确认更新'}</button></div></form></dialog></div>}
    {detailDevice && detailData && <div className="dialog-backdrop" role="presentation"><dialog ref={detailModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="service-detail-title" aria-busy={saving}><div className="dialog-heading"><h2 id="service-detail-title">服务详情</h2><button type="button" className="text-button" onClick={() => { setDetailDevice(null); setDetailData(null) }} disabled={saving} aria-label="关闭服务详情">×</button></div>{error && <p className="inline-error" role="alert">{error}</p>}<p>{detailDevice.device_name} · {detailDevice.device_serial || '无序列号'} · {detailDevice.location_name || '未设置位置'}</p><h3>关联维修工单</h3>{detailData.devices[0]?.ticket_links.length ? <div className="operation-list">{detailData.devices[0].ticket_links.map(item => <div className="operation-row" key={item.id}><div><strong>{item.title}</strong><small>{item.status} · {date(item.created_at)}</small></div><a className="text-button" href={serviceTicketHref(item.ticket_id)} aria-label={`打开原工单：${item.title}`} onClick={event => { event.preventDefault(); onOpenTicket(item.ticket_id, isPlatformAdmin ? operatorId : undefined) }}>打开原工单</a></div>)}</div> : <p className="empty-state">没有关联维修工单。</p>}{canManage && detailData.devices[0]?.ticket_candidates.length ? <form className="compact-form service-form" onSubmit={linkTicket}><label htmlFor="service-ticket-link">选择已有工单<select id="service-ticket-link" value={linkTicketId} onChange={event => setLinkTicketId(event.target.value)} required><option value="">请选择工单</option>{detailData.devices[0].ticket_candidates.map(item => <option value={item.id} key={item.id}>{item.title} · {item.status}</option>)}</select></label><label htmlFor="service-ticket-link-reason">关联原因<textarea id="service-ticket-link-reason" rows={2} value={linkReason} onChange={event => setLinkReason(event.target.value)} maxLength={1000} required /></label><button type="submit" className="primary-button" disabled={saving}>关联工单</button></form> : canManage && <p className="empty-state">当前来源和设备范围没有可关联工单。</p>}<h3>保修历史</h3>{detailData.warranty_history.length === 0 ? <p className="empty-state">没有保修 revision。</p> : <div className="operation-list">{detailData.warranty_history.map(item => <div className="operation-row" key={item.id}><div><strong>{item.start_date} – {item.end_date}</strong><small>Revision {item.revision} · {item.reason || '无原因'} · {date(item.created_at)}</small></div></div>)}</div>}<Pagination label="保修历史分页" page={detailPages.warranty} pageSize={detailPageSizes.warranty} total={detailTotals.warranty} loading={saving} onPageChange={value => { const next = { ...detailPages, warranty: value }; setDetailPages(next); void openDetail(detailDevice, next) }} onPageSizeChange={value => { const nextPages = { ...detailPages, warranty: 1 }; const nextSizes = { ...detailPageSizes, warranty: value }; setDetailPages(nextPages); setDetailPageSizes(nextSizes); void openDetail(detailDevice, nextPages, nextSizes) }} /><h3>补给申请历史</h3>{detailData.requests.length === 0 ? <p className="empty-state">没有补给申请。</p> : <div className="service-request-list">{detailData.requests.map(item => <article className="service-request-card" key={item.id}><div><strong>{serviceRequestStatusLabel(item.status)}</strong><p>{item.reason} · {date(item.updated_at)}</p><small>{item.history.map(event => `${event.action}: ${event.reason}`).join(' / ')}</small></div></article>)}</div>}<Pagination label="补给申请历史分页" page={detailPages.requests} pageSize={detailPageSizes.requests} total={detailTotals.requests} loading={saving} onPageChange={value => { const next = { ...detailPages, requests: value }; setDetailPages(next); void openDetail(detailDevice, next) }} onPageSizeChange={value => { const nextPages = { ...detailPages, requests: 1 }; const nextSizes = { ...detailPageSizes, requests: value }; setDetailPages(nextPages); setDetailPageSizes(nextSizes); void openDetail(detailDevice, nextPages, nextSizes) }} /></dialog></div>}
    {warrantyDevice && <div className="dialog-backdrop" role="presentation"><dialog ref={warrantyModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="service-warranty-title" aria-busy={saving}><div className="dialog-heading"><h2 id="service-warranty-title">更新保修记录</h2><button type="button" className="text-button" onClick={() => setWarrantyDevice(null)} disabled={saving} aria-label="关闭保修记录窗口">×</button></div><p>{warrantyDevice.device_name} · 第 {(warrantyDevice.warranty?.revision ?? 0) + 1} 个 revision</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="compact-form service-form" onSubmit={saveWarranty}><label htmlFor="service-warranty-start">开始日期<input id="service-warranty-start" type="date" value={warranty.startDate} onChange={event => setWarranty(current => ({ ...current, startDate: event.target.value }))} required /></label><label htmlFor="service-warranty-end">结束日期<input id="service-warranty-end" type="date" value={warranty.endDate} onChange={event => setWarranty(current => ({ ...current, endDate: event.target.value }))} required /></label><label htmlFor="service-contact-name">联系人<input id="service-contact-name" value={warranty.contactName} onChange={event => setWarranty(current => ({ ...current, contactName: event.target.value }))} /></label><label htmlFor="service-contact-email">服务邮箱<input id="service-contact-email" type="email" value={warranty.contactEmail} onChange={event => setWarranty(current => ({ ...current, contactEmail: event.target.value }))} /></label><label htmlFor="service-contact-phone">联系电话<input id="service-contact-phone" type="tel" value={warranty.contactPhone} onChange={event => setWarranty(current => ({ ...current, contactPhone: event.target.value }))} /></label><label htmlFor="service-warranty-notes">备注<textarea id="service-warranty-notes" rows={3} value={warranty.notes} onChange={event => setWarranty(current => ({ ...current, notes: event.target.value }))} /></label><label htmlFor="service-warranty-reason">本次 revision 原因<textarea id="service-warranty-reason" rows={3} value={warranty.reason} onChange={event => setWarranty(current => ({ ...current, reason: event.target.value }))} required /></label><div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setWarrantyDevice(null)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>保存 revision</button></div></form></dialog></div>}
    </>}
  </section>
}
