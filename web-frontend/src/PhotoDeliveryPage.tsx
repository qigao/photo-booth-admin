import { useEffect, useState } from 'react'
import { ActionButton } from './ActionButton'
import type { ApiClient } from './api'
import { normalizePhotoCollections, normalizeCollectionPhotos } from './photoDelivery'
import { useOperatorScope } from './OperatorScopeContext'
import { Pagination } from './PaginationControl'

type Props = { client: ApiClient; canRead: boolean; isPlatformAdmin: boolean }
export function PhotoDeliveryPage({ client, canRead, isPlatformAdmin }: Props) {
 const { operatorId } = useOperatorScope()
 const [response, setResponse] = useState<ReturnType<typeof normalizePhotoCollections>>({ collections: [], total: 0 })
 const [photos, setPhotos] = useState<ReturnType<typeof normalizeCollectionPhotos>>({ images: [], total: 0 })
 const [selected, setSelected] = useState('')
 const [search, setSearch] = useState(''), [location, setLocation] = useState(''), [from, setFrom] = useState(''), [to, setTo] = useState('')
 const [filters, setFilters] = useState({ search: '', location: '', from: '', to: '' })
 const [page, setPage] = useState(1), [photoPage, setPhotoPage] = useState(1), [pageSize, setPageSize] = useState(10)
 const [refresh, setRefresh] = useState(0), [loading, setLoading] = useState(true), [error, setError] = useState('')
 useEffect(() => {
  if (!canRead || (isPlatformAdmin && !operatorId)) { setLoading(false); return }
  let cancelled = false
  setLoading(true); setError('')
  const query = new URLSearchParams({ page: String(selected ? photoPage : page), page_size: String(pageSize) })
  if (isPlatformAdmin && operatorId) query.set('tenant_id', operatorId)
  if (!selected) { if (filters.search) query.set('name', filters.search); if (filters.location) query.set('location', filters.location); if (filters.from) query.set('from', filters.from); if (filters.to) query.set('to', filters.to) }
  const path = selected ? `/api/v1/operator/photo-collections/${encodeURIComponent(selected)}/images` : '/api/v1/operator/photo-collections'
  client.get<unknown>(`${path}?${query}`).then(value => { if (!cancelled) { if (selected) setPhotos(normalizeCollectionPhotos(value)); else setResponse(normalizePhotoCollections(value)) } }).catch(cause => { if (!cancelled) setError(cause instanceof Error ? cause.message : '订单照片加载失败') }).finally(() => { if (!cancelled) setLoading(false) })
  return () => { cancelled = true }
 }, [client, canRead, isPlatformAdmin, operatorId, selected, filters, page, photoPage, pageSize, refresh])
 if (isPlatformAdmin && !operatorId) return <section className="page-panel"><h2>订单照片</h2><p>请先在左侧选择一个运营商。</p></section>
 if (!canRead) return <p>当前角色没有照片查看权限。</p>
 return <section className="page-panel" aria-busy={loading}><header className="page-heading"><div><h2>订单照片</h2><p className="page-description">每个集合为一位用户本次拍照的照片，默认展示最新 10 个集合。</p></div><div className="button-row">{selected && <ActionButton type="button" className="secondary-button" onClick={() => setSelected('')}>返回</ActionButton>}<ActionButton type="button" className="secondary-button" disabled={loading} onClick={() => setRefresh(value => value + 1)}>刷新</ActionButton></div></header>
 {!selected && <form className="mqtt-query-fields photo-collection-query" onSubmit={event => { event.preventDefault(); if (from && to && from >= to) { setError('开始时间必须早于结束时间'); return }; setPage(1); setFilters({ search: search.trim(), location: location.trim(), from: from ? new Date(from).toISOString() : '', to: to ? new Date(to).toISOString() : '' }) }}><label>机器名称<input className="filter-input" value={search} onChange={event => setSearch(event.target.value)} placeholder="搜索机器名称" /></label><label>机器位置<input className="filter-input" value={location} onChange={event => setLocation(event.target.value)} placeholder="搜索机器位置" /></label><label>开始时间<input className="filter-input" type="datetime-local" value={from} onChange={event => setFrom(event.target.value)} /></label><label>结束时间<input className="filter-input" type="datetime-local" value={to} onChange={event => setTo(event.target.value)} /></label><ActionButton className="primary-button" type="submit" disabled={loading}>查询</ActionButton></form>}
 {error && <p role="alert" className="inline-error">{error}</p>}
 {loading ? <p role="status">正在加载照片…</p> : error ? null : selected ? <><h3>{selected}</h3>{photos.images.length === 0 ? <p className="empty-state">此集合尚无已上传照片。</p> : <div className="image-grid">{photos.images.map(photo => <article className="image-card" key={photo.id}>{photo.thumbnailUrl ? <img src={photo.thumbnailUrl} alt={photo.title || '照片缩略图'} loading="lazy" /> : <p>缩略图上传中</p>}<div className="image-meta"><strong>{photo.title || photo.id}</strong>{photo.originalReady && photo.url ? <a href={photo.url} target="_blank" rel="noopener noreferrer">查看原图</a> : <span>原图上传中</span>}</div></article>)}</div>}</> : response.collections.length === 0 ? <p className="empty-state">当前运营商尚无订单照片。</p> : <div className="delivery-grid">{response.collections.map(collection => <article className="delivery-card" key={collection.id}><h3>{collection.id}</h3>{collection.previewUrl && <img className="collection-preview" src={collection.previewUrl} alt="本次拍照预览" loading="lazy" />}<p>{collection.deviceName || collection.deviceId} · {collection.location || "未设置位置"}</p><p>{new Date(collection.createdAt).toLocaleString()}</p><dl className="delivery-facts"><div><dt>照片总数</dt><dd>{collection.photoCount}</dd></div><div><dt>缩略图已上传</dt><dd>{collection.thumbnailCount}</dd></div><div><dt>原图已上传</dt><dd>{collection.originalCount}</dd></div></dl><ActionButton type="button" className="secondary-button" onClick={() => { setPhotos({ images: [], total: 0 }); setPhotoPage(1); setSelected(collection.id) }}>查看</ActionButton></article>)}</div>}
 <Pagination label={selected ? '集合照片分页' : '订单照片分页'} page={selected ? photoPage : page} pageSize={pageSize} total={selected ? photos.total : response.total} loading={loading} onPageChange={selected ? setPhotoPage : setPage} onPageSizeChange={value => { setPageSize(value); setPage(1); setPhotoPage(1) }} />
 </section>
}
