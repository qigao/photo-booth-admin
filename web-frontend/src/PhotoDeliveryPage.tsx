import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizePhotoDeliveryResponse, normalizePhotoRetentionPolicy, photoDeliveryStateLabel, photoRetentionStateLabel, type PhotoDeliveryCollection, type PhotoDeliveryResponse, type PhotoRetentionPolicy } from './photoDelivery'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { useModalDialog } from './useModalDialog'

type PhotoDeliveryPageProps = { client: ApiClient; canRead: boolean; canManage: boolean; isPlatformAdmin: boolean }
const emptyResponse: PhotoDeliveryResponse = { collections: [], total: 0, page: 1, pageSize: 50, contractNote: '' }
const emptyPolicy: PhotoRetentionPolicy = { operatorId: '', revision: 0, claimTtlSeconds: 86400, signedTtlSeconds: 60, retentionDays: null, updatedBy: '' }
function format(value: string): string { return value ? new Date(value).toLocaleString() : '时间未知' }

export function PhotoDeliveryPage({ client, canRead, canManage, isPlatformAdmin }: PhotoDeliveryPageProps) {
  const [response, setResponse] = useState(emptyResponse); const [policy, setPolicy] = useState(emptyPolicy)
  const initialOperatorId = typeof window === 'undefined' ? '' : new URLSearchParams(window.location.search).get('operator_id')?.trim() ?? ''
  const [operators, setOperators] = useState<Operator[]>([]); const [operatorId, setOperatorId] = useState(initialOperatorId); const [operatorLoading, setOperatorLoading] = useState(isPlatformAdmin && canRead)
  const [search, setSearch] = useState(''); const [status, setStatus] = useState('all'); const [source, setSource] = useState('all'); const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true); const [error, setError] = useState(''); const [notice, setNotice] = useState(''); const [claimLink, setClaimLink] = useState('')
  const [holdTarget, setHoldTarget] = useState<PhotoDeliveryCollection | null>(null); const [holdReason, setHoldReason] = useState(''); const [cleanupTarget, setCleanupTarget] = useState<PhotoDeliveryCollection | null>(null); const [policyOpen, setPolicyOpen] = useState(false); const [saving, setSaving] = useState(false)
  const holdModal = useModalDialog(Boolean(holdTarget), () => { if (!saving) setHoldTarget(null) })
  const cleanupModal = useModalDialog(Boolean(cleanupTarget), () => { if (!saving) setCleanupTarget(null) })
  const policyModal = useModalDialog(policyOpen, () => { if (!saving) setPolicyOpen(false) })

  useEffect(() => {
    if (!canRead || !isPlatformAdmin) { setOperatorLoading(false); return }
    let cancelled = false
    setOperatorLoading(true)
    client.get<unknown>('/api/v1/operator/distributors').then(value => {
      if (cancelled) return
      const values = normalizeOperatorsResponse(value)
      setOperators(values)
      setOperatorId(current => current && values.some(item => item.id === current) ? current : '')
    }).catch(cause => { if (!cancelled) setError(cause instanceof ApiError ? cause.message : '运营商列表暂不可用，请稍后重试') }).finally(() => { if (!cancelled) setOperatorLoading(false) })
    return () => { cancelled = true }
  }, [canRead, client, isPlatformAdmin])

  const scopeQuery = isPlatformAdmin && operatorId ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''

  const load = () => {
    if (!canRead || isPlatformAdmin && !operatorId) { setLoading(false); return }
    setLoading(true); setError('')
    const query = new URLSearchParams({ page: String(page), page_size: String(response.pageSize), status }); if (source !== 'all') query.set('source', source); if (search.trim()) query.set('q', search.trim())
    if (isPlatformAdmin) query.set('tenant_id', operatorId)
    client.get<unknown>(`/api/v1/operator/photo-delivery?${query}`).then(value => setResponse(normalizePhotoDeliveryResponse(value))).catch(cause => setError(cause instanceof ApiError ? cause.message : '照片交付暂不可用，请稍后重试')).finally(() => setLoading(false))
  }
  const loadPolicy = () => { if (canManage && (!isPlatformAdmin || operatorId)) client.get<unknown>(`/api/v1/operator/photo-delivery/policy${scopeQuery}`).then(value => setPolicy(normalizePhotoRetentionPolicy(value))).catch(() => undefined) }
  useEffect(() => { load(); loadPolicy() }, [canRead, canManage, client, isPlatformAdmin, operatorId, page, status, source])

  const issueClaim = async (collection: PhotoDeliveryCollection) => {
    setError(''); setNotice(''); setClaimLink('')
    try { const result = await client.post<{ token: string; expiresAt: string }>('/api/v1/customer/operator/claims', { orderId: collection.orderId }); setClaimLink(`${window.location.origin}/claim/${encodeURIComponent(result.token)}`); setNotice('访问码已生成，仅显示这一次；请立即复制并交给目标客户。'); load() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '访问码生成失败，请稍后重试') }
  }
  const openHold = (collection: PhotoDeliveryCollection) => { setHoldReason(collection.retentionHoldReason || ''); setHoldTarget(collection) }
  const updateHold = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!holdTarget) return
    const held = !holdTarget.retentionHeld
    if (held && !holdReason.trim()) { setError('挂起必须填写原因'); return }
    setSaving(true); setError('')
    try { await client.post(`/api/v1/operator/photo-delivery/${encodeURIComponent(holdTarget.orderId)}/hold${scopeQuery}`, { held, reason: held ? holdReason.trim() : '' }); setNotice(held ? '照片集合已挂起。' : '照片集合已释放。'); setHoldTarget(null); setHoldReason(''); load() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '更新挂起状态失败') } finally { setSaving(false) }
  }
  const cleanup = async () => {
    if (!cleanupTarget) return
    setSaving(true); setError('')
    try { await client.post(`/api/v1/operator/photo-delivery/${encodeURIComponent(cleanupTarget.orderId)}/cleanup${scopeQuery}`, { revision: policy.revision, confirm: 'cleanup' }); setNotice('清理任务已提交；存储删除完成后集合会标记为已清理。'); setCleanupTarget(null); load(); loadPolicy() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '照片清理失败') } finally { setSaving(false) }
  }
  const savePolicy = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setError('')
    const form = new FormData(event.currentTarget); const rawDays = String(form.get('retention_days') || '').trim(); const days = rawDays ? Number(rawDays) : null
    setSaving(true)
    try { const saved = await client.put<unknown>(`/api/v1/operator/photo-delivery/policy${scopeQuery}`, { revision: policy.revision, claim_ttl_seconds: Number(form.get('claim_ttl_seconds')), signed_ttl_seconds: Number(form.get('signed_ttl_seconds')), retention_days: days }); setPolicy(normalizePhotoRetentionPolicy(saved)); setNotice('照片保留策略已保存。'); setPolicyOpen(false); load() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '保存照片保留策略失败') } finally { setSaving(false) }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="photo-delivery-title"><div className="section-heading"><div><p className="eyebrow">PHOTO DELIVERY</p><h2 id="photo-delivery-title">照片交付</h2></div></div><p className="empty-state">当前角色没有照片交付查看权限。</p></section>
  const pageCount = Math.max(1, Math.ceil(response.total / response.pageSize))
  return <section className="page-panel photo-delivery-page" aria-labelledby="photo-delivery-title" aria-busy={loading || operatorLoading || saving}>
    <header className="page-heading"><div><p className="eyebrow">PHOTO DELIVERY</p><h2 id="photo-delivery-title">照片交付</h2><p className="page-description">列表用于查找照片集合；策略编辑、挂起和清理在独立任务窗口中完成。</p></div><div className="page-heading-actions">{canManage && <button ref={policyModal.triggerRef} type="button" className="secondary-button" onClick={() => { setError(''); setPolicyOpen(true) }}>编辑保留策略</button>}<button type="button" className="secondary-button" onClick={() => { load(); loadPolicy() }} disabled={loading}>刷新</button></div></header>
    {error && <p className="inline-error" role="alert">{error}</p>}{notice && <p className="save-status" role="status">{notice}</p>}{claimLink && <label className="claim-link-field">本次访问链接<input value={claimLink} readOnly onFocus={event => event.currentTarget.select()} /></label>}
    {isPlatformAdmin && <label className="configuration-scope" htmlFor="photo-delivery-operator">查看运营商数据<select id="photo-delivery-operator" value={operatorId} onChange={event => { setOperatorId(event.target.value); setPage(1); setResponse(emptyResponse); setPolicy(emptyPolicy); setHoldTarget(null); setCleanupTarget(null) }} disabled={operatorLoading} required><option value="">请选择数据范围</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
    {isPlatformAdmin && !operatorId ? <p className="empty-state">请选择一个运营商数据范围；这不会切换平台管理员的登录身份。</p> : <>
    {canManage && <div className="policy-summary" aria-label="当前照片保留策略"><div><span>保留期限</span><strong>{policy.retentionDays === null ? '永久保留' : `${policy.retentionDays} 天`}</strong></div><div><span>访问码</span><strong>{policy.claimTtlSeconds} 秒</strong></div><div><span>策略版本</span><strong>Revision {policy.revision}</strong></div></div>}
    <div className="delivery-filters"><label>搜索订单或设备<input value={search} onChange={event => setSearch(event.target.value)} onKeyDown={event => { if (event.key === 'Enter') { setPage(1); load() } }} placeholder="订单号 / 设备 ID" /></label><label>来源<select value={source} onChange={event => { setSource(event.target.value); setPage(1) }}><option value="all">全部来源</option><option value="device">设备</option><option value="simulation">模拟</option></select></label><label>保留状态<select value={status} onChange={event => { setStatus(event.target.value); setPage(1) }}><option value="all">全部集合</option><option value="eligible">已到期，可清理</option><option value="held">人工挂起</option><option value="pending">清理中，可重试</option><option value="retained">保留中</option><option value="deleted">已清理</option><option value="available">可发放访问码</option><option value="unavailable">订单暂不可用</option></select></label><button type="button" className="secondary-button" onClick={() => { setPage(1); load() }}>应用筛选</button></div>
    <p className="migration-note">{response.contractNote || 'Go 后端负责访问码、保留期限、人工挂起和清理墓碑；清理后的客户相册不可访问。'}</p>
    {loading ? <div className="order-card skeleton" aria-label="正在加载照片集合" /> : response.collections.length === 0 ? <p className="empty-state">没有匹配的照片集合。</p> : <div className="delivery-grid">{response.collections.map(collection => <article className="delivery-card" key={collection.orderId}><div className="section-heading"><div><h3>{collection.orderId}</h3><p>{collection.stationName || collection.deviceId || '未关联设备'} · {collection.location || '未设置位置'} · {collection.source === 'simulation' ? '模拟' : '设备'}</p></div><div className="delivery-status-stack"><span className="order-status">{photoRetentionStateLabel(collection.retentionStatus)}</span><span className="muted">{photoDeliveryStateLabel(collection.collectionState)}</span></div></div><dl className="delivery-facts"><div><dt>订单状态</dt><dd>{collection.orderStatus || '未知'}</dd></div><div><dt>照片</dt><dd>{collection.availablePhotos} / {collection.photoCount} 可用</dd></div><div><dt>到期时间</dt><dd>{collection.retentionDueAt ? format(collection.retentionDueAt) : '永久保留'}</dd></div><div><dt>访问码</dt><dd>{collection.claim ? `有效至 ${format(collection.claim.expiresAt)}` : '未发放'}</dd></div></dl>{collection.retentionHoldReason && <p className="muted">挂起原因：{collection.retentionHoldReason}</p>} {canManage && <div className="delivery-actions">{collection.retentionStatus !== 'deleted' && collection.retentionStatus !== 'pending' && <button type="button" className="secondary-button" onClick={event => { holdModal.rememberTrigger(event.currentTarget); openHold(collection) }}>{collection.retentionHeld ? '释放挂起' : '挂起保护'}</button>}{(collection.retentionStatus === 'eligible' || collection.retentionStatus === 'pending') && <button type="button" className="danger-button" onClick={event => { cleanupModal.rememberTrigger(event.currentTarget); setCleanupTarget(collection) }}>{collection.retentionStatus === 'pending' ? '重试清理' : '清理照片'}</button>}{collection.collectionState === 'available' && collection.retentionStatus !== 'deleted' && collection.retentionStatus !== 'pending' && <button type="button" className="secondary-button" onClick={() => void issueClaim(collection)}>生成客户访问码</button>}</div>}</article>)}</div>}
    <nav className="pagination" aria-label="照片交付页面"><button className="secondary-button" type="button" disabled={loading || page <= 1} onClick={() => setPage(current => current - 1)}>上一页</button><span>第 {page} / {pageCount} 页</span><button className="secondary-button" type="button" disabled={loading || page >= pageCount} onClick={() => setPage(current => current + 1)}>下一页</button></nav>
    </>}
    {holdTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={holdModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="photo-hold-title" aria-busy={saving}><div className="dialog-heading"><h3 id="photo-hold-title">{holdTarget.retentionHeld ? '释放照片集合挂起' : '挂起照片集合'}</h3><button type="button" className="text-button" onClick={() => setHoldTarget(null)} disabled={saving} aria-label="关闭挂起窗口">×</button></div><p>订单 {holdTarget.orderId}。{holdTarget.retentionHeld ? '释放后，保留策略可以继续处理该集合。' : '挂起会阻止自动清理，直到运营人员明确释放。'}</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="operation-form" onSubmit={updateHold}>{!holdTarget.retentionHeld && <label>挂起原因<textarea value={holdReason} onChange={event => setHoldReason(event.target.value)} maxLength={500} required autoFocus /></label>}<div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setHoldTarget(null)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>{saving ? '保存中…' : holdTarget.retentionHeld ? '确认释放' : '确认挂起'}</button></div></form></dialog></div>}
    {cleanupTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={cleanupModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="photo-cleanup-title" aria-busy={saving}><div className="dialog-heading"><h3 id="photo-cleanup-title">确认清理照片</h3><button type="button" className="text-button" onClick={() => setCleanupTarget(null)} disabled={saving} aria-label="关闭清理窗口">×</button></div><p>确认清理订单 {cleanupTarget.orderId} 的照片？清理完成后客户访问将立即失效，且存储删除不可撤回。</p>{error && <p className="inline-error" role="alert">{error}</p>}<div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setCleanupTarget(null)} disabled={saving}>取消</button><button type="button" className="danger-button" onClick={() => void cleanup()} disabled={saving}>{saving ? '提交中…' : '确认清理'}</button></div></dialog></div>}
    {policyOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={policyModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="photo-policy-title" aria-busy={saving}><div className="dialog-heading"><div><p className="eyebrow">REVISION {policy.revision}</p><h3 id="photo-policy-title">照片保留策略</h3></div><button type="button" className="text-button" onClick={() => setPolicyOpen(false)} disabled={saving} aria-label="关闭照片保留策略">×</button></div><p>策略会影响后续访问码与清理判断；清理仍采用版本校验以避免误删。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form key={policy.revision} className="settings-form compact-form policy-form" onSubmit={savePolicy}><label>访问码有效期（秒）<input name="claim_ttl_seconds" type="number" min="60" max="2592000" defaultValue={policy.claimTtlSeconds} required autoFocus /></label><label>签名链接有效期（秒）<input name="signed_ttl_seconds" type="number" min="15" max="900" defaultValue={policy.signedTtlSeconds} required /></label><label>保留天数（留空表示永久保留）<input name="retention_days" type="number" min="1" max="3650" defaultValue={policy.retentionDays ?? ''} /></label><div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setPolicyOpen(false)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>{saving ? '保存中…' : '保存策略'}</button></div></form></dialog></div>}
  </section>
}
