import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizePhotoDeliveryResponse, photoDeliveryStateLabel, type PhotoDeliveryCollection, type PhotoDeliveryResponse } from './photoDelivery'

type PhotoDeliveryPageProps = { client: ApiClient; canRead: boolean; canManage: boolean }
const emptyResponse: PhotoDeliveryResponse = { collections: [], total: 0, page: 1, pageSize: 50, contractNote: '' }

function format(value: string): string { return value ? new Date(value).toLocaleString() : '时间未知' }

export function PhotoDeliveryPage({ client, canRead, canManage }: PhotoDeliveryPageProps) {
  const [response, setResponse] = useState(emptyResponse)
  const [search, setSearch] = useState('')
  const [status, setStatus] = useState('all')
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [claimLink, setClaimLink] = useState('')

  const load = () => {
    if (!canRead) { setLoading(false); return }
    setLoading(true); setError('')
    const query = new URLSearchParams({ page: String(page), page_size: String(response.pageSize), status })
    if (search.trim()) query.set('q', search.trim())
    client.get<unknown>(`/api/v1/operator/photo-delivery?${query}`).then(value => setResponse(normalizePhotoDeliveryResponse(value))).catch(cause => setError(cause instanceof ApiError ? cause.message : '照片交付暂不可用，请稍后重试')).finally(() => setLoading(false))
  }

  useEffect(() => { load() }, [canRead, client, page, status])
  const issueClaim = async (collection: PhotoDeliveryCollection) => {
    setError(''); setNotice(''); setClaimLink('')
    try {
      const result = await client.post<{ token: string; expiresAt: string }>('/api/v1/customer/operator/claims', { orderId: collection.orderId })
      setClaimLink(`${window.location.origin}/claim/${encodeURIComponent(result.token)}`)
      setNotice('访问码已生成，仅显示这一次；请立即复制并交给目标客户。')
      load()
    } catch (cause) { setError(cause instanceof ApiError ? cause.message : '访问码生成失败，请稍后重试') }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="photo-delivery-title"><div className="section-heading"><div><p className="eyebrow">PHOTO DELIVERY</p><h2 id="photo-delivery-title">照片交付</h2></div></div><p className="empty-state">当前角色没有照片交付查看权限。</p></section>
  const pageCount = Math.max(1, Math.ceil(response.total / response.pageSize))
  return <section className="page-panel photo-delivery-page" aria-labelledby="photo-delivery-title" aria-busy={loading}>
    <header className="page-heading"><div><p className="eyebrow">PHOTO DELIVERY</p><h2 id="photo-delivery-title">照片交付</h2><p className="page-description">管理客户相册访问码，并查看当前订单可交付照片。</p></div><button type="button" className="secondary-button" onClick={load} disabled={loading}>刷新</button></header>
    {error && <p className="inline-error" role="alert">{error}</p>}{notice && <p className="save-status" role="status">{notice}</p>}
    {claimLink && <label className="claim-link-field">本次访问链接<input value={claimLink} readOnly onFocus={event => event.currentTarget.select()} /></label>}
    <div className="delivery-filters"><label>搜索订单或设备<input value={search} onChange={event => setSearch(event.target.value)} onKeyDown={event => { if (event.key === 'Enter') { setPage(1); load() } }} placeholder="订单号 / 设备 ID" /></label><label>交付状态<select value={status} onChange={event => { setStatus(event.target.value); setPage(1) }}><option value="all">全部集合</option><option value="available">可发放访问码</option><option value="unavailable">订单暂不可用</option></select></label><button type="button" className="secondary-button" onClick={() => { setPage(1); load() }}>应用筛选</button></div>
    <p className="migration-note">{response.contractNote || '当前 Go 合约已迁移客户访问码；保留、挂起和清理策略尚未迁移。'}</p>
    {loading ? <div className="order-card skeleton" aria-label="正在加载照片集合" /> : response.collections.length === 0 ? <p className="empty-state">没有匹配的照片集合。</p> : <div className="delivery-grid">{response.collections.map(collection => <article className="delivery-card" key={collection.orderId}><div className="section-heading"><div><h3>{collection.orderId}</h3><p>{collection.stationName || collection.deviceId || '未关联设备'} · {collection.location || '未设置位置'}</p></div><span className="order-status">{photoDeliveryStateLabel(collection.collectionState)}</span></div><dl className="delivery-facts"><div><dt>订单状态</dt><dd>{collection.orderStatus || '未知'}</dd></div><div><dt>照片</dt><dd>{collection.availablePhotos} / {collection.photoCount} 可用</dd></div><div><dt>收到时间</dt><dd>{format(collection.createdAt)}</dd></div><div><dt>访问码</dt><dd>{collection.claim ? `有效至 ${format(collection.claim.expiresAt)}` : '未发放'}</dd></div></dl>{canManage && collection.collectionState === 'available' && <button type="button" className="secondary-button" onClick={() => void issueClaim(collection)}>生成客户访问码</button>}</article>)}</div>}
    <nav className="pagination" aria-label="照片交付页面"><button className="secondary-button" type="button" disabled={loading || page <= 1} onClick={() => setPage(current => current - 1)}>上一页</button><span>第 {page} / {pageCount} 页</span><button className="secondary-button" type="button" disabled={loading || page >= pageCount} onClick={() => setPage(current => current + 1)}>下一页</button></nav>
  </section>
}
