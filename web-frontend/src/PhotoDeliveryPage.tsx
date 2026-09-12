import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizePhotoDeliveryResponse, normalizePhotoRetentionPolicy, photoDeliveryStateLabel, photoRetentionStateLabel, type PhotoDeliveryCollection, type PhotoDeliveryResponse, type PhotoRetentionPolicy } from './photoDelivery'

type PhotoDeliveryPageProps = { client: ApiClient; canRead: boolean; canManage: boolean }
const emptyResponse: PhotoDeliveryResponse = { collections: [], total: 0, page: 1, pageSize: 50, contractNote: '' }
const emptyPolicy: PhotoRetentionPolicy = { operatorId: '', revision: 0, claimTtlSeconds: 86400, signedTtlSeconds: 60, retentionDays: null, updatedBy: '' }
function format(value: string): string { return value ? new Date(value).toLocaleString() : '时间未知' }

export function PhotoDeliveryPage({ client, canRead, canManage }: PhotoDeliveryPageProps) {
  const [response, setResponse] = useState(emptyResponse); const [policy, setPolicy] = useState(emptyPolicy)
  const [search, setSearch] = useState(''); const [status, setStatus] = useState('all'); const [source, setSource] = useState('all'); const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true); const [error, setError] = useState(''); const [notice, setNotice] = useState(''); const [claimLink, setClaimLink] = useState('')

  const load = () => {
    if (!canRead) { setLoading(false); return }
    setLoading(true); setError('')
    const query = new URLSearchParams({ page: String(page), page_size: String(response.pageSize), status }); if (source !== 'all') query.set('source', source); if (search.trim()) query.set('q', search.trim())
    client.get<unknown>(`/api/v1/operator/photo-delivery?${query}`).then(value => setResponse(normalizePhotoDeliveryResponse(value))).catch(cause => setError(cause instanceof ApiError ? cause.message : '照片交付暂不可用，请稍后重试')).finally(() => setLoading(false))
  }
  const loadPolicy = () => { if (canManage) client.get<unknown>('/api/v1/operator/photo-delivery/policy').then(value => setPolicy(normalizePhotoRetentionPolicy(value))).catch(() => undefined) }
  useEffect(() => { load(); loadPolicy() }, [canRead, client, page, status, source])

  const issueClaim = async (collection: PhotoDeliveryCollection) => {
    setError(''); setNotice(''); setClaimLink('')
    try { const result = await client.post<{ token: string; expiresAt: string }>('/api/v1/customer/operator/claims', { orderId: collection.orderId }); setClaimLink(`${window.location.origin}/claim/${encodeURIComponent(result.token)}`); setNotice('访问码已生成，仅显示这一次；请立即复制并交给目标客户。'); load() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '访问码生成失败，请稍后重试') }
  }
  const updateHold = async (collection: PhotoDeliveryCollection) => {
    const held = !collection.retentionHeld; const reason = held ? window.prompt('请输入挂起原因（必填）', collection.retentionHoldReason || '') : ''
    if (held && !reason?.trim()) return
    try { await client.post(`/api/v1/operator/photo-delivery/${encodeURIComponent(collection.orderId)}/hold`, { held, reason: reason?.trim() || '' }); setNotice(held ? '照片集合已挂起。' : '照片集合已释放。'); load() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '更新挂起状态失败') }
  }
  const cleanup = async (collection: PhotoDeliveryCollection) => {
    if (!window.confirm(`确认清理订单 ${collection.orderId} 的照片？清理后客户访问将立即失效。`)) return
    try { await client.post(`/api/v1/operator/photo-delivery/${encodeURIComponent(collection.orderId)}/cleanup`, { revision: policy.revision, confirm: 'cleanup' }); setNotice('清理任务已提交；存储删除完成后集合会标记为已清理。'); load(); loadPolicy() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '照片清理失败') }
  }
  const savePolicy = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); setError('')
    const form = new FormData(event.currentTarget); const rawDays = String(form.get('retention_days') || '').trim(); const days = rawDays ? Number(rawDays) : null
    try { const saved = await client.put<unknown>('/api/v1/operator/photo-delivery/policy', { revision: policy.revision, claim_ttl_seconds: Number(form.get('claim_ttl_seconds')), signed_ttl_seconds: Number(form.get('signed_ttl_seconds')), retention_days: days }); setPolicy(normalizePhotoRetentionPolicy(saved)); setNotice('照片保留策略已保存。'); load() } catch (cause) { setError(cause instanceof ApiError ? cause.message : '保存照片保留策略失败') }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="photo-delivery-title"><div className="section-heading"><div><p className="eyebrow">PHOTO DELIVERY</p><h2 id="photo-delivery-title">照片交付</h2></div></div><p className="empty-state">当前角色没有照片交付查看权限。</p></section>
  const pageCount = Math.max(1, Math.ceil(response.total / response.pageSize))
  return <section className="page-panel photo-delivery-page" aria-labelledby="photo-delivery-title" aria-busy={loading}>
    <header className="page-heading"><div><p className="eyebrow">PHOTO DELIVERY</p><h2 id="photo-delivery-title">照片交付</h2><p className="page-description">按 legacy admin 的访问码、保留、挂起和清理生命周期管理客户相册。</p></div><button type="button" className="secondary-button" onClick={() => { load(); loadPolicy() }} disabled={loading}>刷新</button></header>
    {error && <p className="inline-error" role="alert">{error}</p>}{notice && <p className="save-status" role="status">{notice}</p>}{claimLink && <label className="claim-link-field">本次访问链接<input value={claimLink} readOnly onFocus={event => event.currentTarget.select()} /></label>}
    {canManage && <form key={policy.revision} className="settings-form photo-retention-policy" onSubmit={savePolicy}><div className="section-heading"><div><p className="eyebrow">RETENTION POLICY · REVISION {policy.revision}</p><h3>照片保留策略</h3></div><span className="muted">清理采用版本校验，避免误删</span></div><div className="form-grid"><label>访问码有效期（秒）<input name="claim_ttl_seconds" type="number" min="60" max="2592000" defaultValue={policy.claimTtlSeconds} /></label><label>签名链接有效期（秒）<input name="signed_ttl_seconds" type="number" min="15" max="900" defaultValue={policy.signedTtlSeconds} /></label><label>保留天数（留空表示永久保留）<input name="retention_days" type="number" min="1" max="3650" defaultValue={policy.retentionDays ?? ''} /></label></div><button type="submit" className="primary-button">保存策略</button></form>}
    <div className="delivery-filters"><label>搜索订单或设备<input value={search} onChange={event => setSearch(event.target.value)} onKeyDown={event => { if (event.key === 'Enter') { setPage(1); load() } }} placeholder="订单号 / 设备 ID" /></label><label>来源<select value={source} onChange={event => { setSource(event.target.value); setPage(1) }}><option value="all">全部来源</option><option value="device">设备</option><option value="simulation">模拟</option></select></label><label>保留状态<select value={status} onChange={event => { setStatus(event.target.value); setPage(1) }}><option value="all">全部集合</option><option value="eligible">已到期，可清理</option><option value="held">人工挂起</option><option value="pending">清理中，可重试</option><option value="retained">保留中</option><option value="deleted">已清理</option><option value="available">可发放访问码</option><option value="unavailable">订单暂不可用</option></select></label><button type="button" className="secondary-button" onClick={() => { setPage(1); load() }}>应用筛选</button></div>
    <p className="migration-note">{response.contractNote || 'Go 后端负责访问码、保留期限、人工挂起和清理墓碑；清理后的客户相册不可访问。'}</p>
    {loading ? <div className="order-card skeleton" aria-label="正在加载照片集合" /> : response.collections.length === 0 ? <p className="empty-state">没有匹配的照片集合。</p> : <div className="delivery-grid">{response.collections.map(collection => <article className="delivery-card" key={collection.orderId}><div className="section-heading"><div><h3>{collection.orderId}</h3><p>{collection.stationName || collection.deviceId || '未关联设备'} · {collection.location || '未设置位置'} · {collection.source === 'simulation' ? '模拟' : '设备'}</p></div><div className="delivery-status-stack"><span className="order-status">{photoRetentionStateLabel(collection.retentionStatus)}</span><span className="muted">{photoDeliveryStateLabel(collection.collectionState)}</span></div></div><dl className="delivery-facts"><div><dt>订单状态</dt><dd>{collection.orderStatus || '未知'}</dd></div><div><dt>照片</dt><dd>{collection.availablePhotos} / {collection.photoCount} 可用</dd></div><div><dt>到期时间</dt><dd>{collection.retentionDueAt ? format(collection.retentionDueAt) : '永久保留'}</dd></div><div><dt>访问码</dt><dd>{collection.claim ? `有效至 ${format(collection.claim.expiresAt)}` : '未发放'}</dd></div></dl>{collection.retentionHoldReason && <p className="muted">挂起原因：{collection.retentionHoldReason}</p>} {canManage && <div className="delivery-actions">{collection.retentionStatus !== 'deleted' && collection.retentionStatus !== 'pending' && <button type="button" className="secondary-button" onClick={() => void updateHold(collection)}>{collection.retentionHeld ? '释放挂起' : '挂起保护'}</button>}{(collection.retentionStatus === 'eligible' || collection.retentionStatus === 'pending') && <button type="button" className="danger-button" onClick={() => void cleanup(collection)}>{collection.retentionStatus === 'pending' ? '重试清理' : '清理照片'}</button>}{collection.collectionState === 'available' && collection.retentionStatus !== 'deleted' && collection.retentionStatus !== 'pending' && <button type="button" className="secondary-button" onClick={() => void issueClaim(collection)}>生成客户访问码</button>}</div>}</article>)}</div>}
    <nav className="pagination" aria-label="照片交付页面"><button className="secondary-button" type="button" disabled={loading || page <= 1} onClick={() => setPage(current => current - 1)}>上一页</button><span>第 {page} / {pageCount} 页</span><button className="secondary-button" type="button" disabled={loading || page >= pageCount} onClick={() => setPage(current => current + 1)}>下一页</button></nav>
  </section>
}
