import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { galleryPaginationQuery, normalizeAlbumsPage, normalizeImagesPage, resolveMediaUrl, type GalleryAlbum, type GalleryImage, type GalleryPage } from './gallery'
import { Pagination } from './PaginationControl'

type GalleryPageProps = { client: ApiClient; apiBaseUrl: string; canRead: boolean }

function imageSize(size?: number): string {
  if (!Number.isFinite(size) || size === undefined) return '大小未知'
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  return `${(size / (1024 * 1024)).toFixed(1)} MB`
}

export function GalleryPage({ client, apiBaseUrl, canRead }: GalleryPageProps) {
  const [albums, setAlbums] = useState<GalleryPage<GalleryAlbum>>({ items: [], total: 0, page: 1, pageSize: 20, pages: 0 })
  const [images, setImages] = useState<GalleryPage<GalleryImage>>({ items: [], total: 0, page: 1, pageSize: 20, pages: 0 })
  const [selectedAlbum, setSelectedAlbum] = useState('')
  const [albumPage, setAlbumPage] = useState(1)
  const [imagePage, setImagePage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [refreshVersion, setRefreshVersion] = useState(0)

  useEffect(() => {
    if (!canRead) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError('')
    const albumQuery = galleryPaginationQuery({ page: albumPage, pageSize: albums.pageSize })
    const imageQuery = galleryPaginationQuery({ page: imagePage, pageSize: images.pageSize, albumId: selectedAlbum })
    Promise.all([client.get<unknown>(`/api/v1/albums?${albumQuery}`), client.get<unknown>(`/api/v1/images?${imageQuery}`)]).then(([albumResponse, imageResponse]) => {
      if (cancelled) return
      setAlbums(normalizeAlbumsPage(albumResponse))
      setImages(normalizeImagesPage(imageResponse))
    }).catch(() => {
      if (!cancelled) setError('图片库暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [albumPage, albums.pageSize, canRead, client, imagePage, images.pageSize, selectedAlbum, refreshVersion])

  if (!canRead) return <section className="page-panel" aria-labelledby="gallery-title"><div className="section-heading"><div><p className="eyebrow">GALLERY</p><h2 id="gallery-title">图片库</h2></div></div><p className="empty-state">当前角色没有图片查看权限。</p></section>

  return <section className="page-panel" aria-labelledby="gallery-title" aria-busy={loading}>
    <div className="section-heading"><div><p className="eyebrow">GALLERY</p><h2 id="gallery-title">图片库</h2></div><span>共 {images.total} 张图片</span><ActionButton className="secondary-button" type="button" disabled={loading} onClick={() => setRefreshVersion(value => value + 1)}>刷新照片</ActionButton></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="album-tabs" aria-label="相册筛选">
      <ActionButton type="button" className={selectedAlbum ? 'album-tab' : 'album-tab selected'} aria-pressed={!selectedAlbum} onClick={() => { setSelectedAlbum(''); setImagePage(1) }}>全部</ActionButton>
      {albums.items.map(album => <ActionButton type="button" className={selectedAlbum === album.id ? 'album-tab selected' : 'album-tab'} aria-pressed={selectedAlbum === album.id} key={album.id} onClick={() => { setSelectedAlbum(album.id); setImagePage(1) }}>{album.name}</ActionButton>)}
    </div>
    <Pagination label="相册分页" page={albums.page} pageSize={albums.pageSize} total={albums.total} loading={loading} onPageChange={value => { setAlbumPage(value); setSelectedAlbum(''); setImagePage(1) }} onPageSizeChange={value => { setAlbums(current => ({ ...current, pageSize: value })); setAlbumPage(1); setSelectedAlbum(''); setImagePage(1) }} />
    {loading ? <div className="image-grid" aria-label="正在加载图片">{Array.from({ length: 8 }, (_, index) => <div className="image-card skeleton" key={index} />)}</div>
      : images.items.length === 0 ? <p className="empty-state">当前筛选没有图片。</p>
        : <div className="image-grid">{images.items.map(image => <article className="image-card" key={image.id}><img src={resolveMediaUrl(apiBaseUrl, image.thumbnail_url)} alt={image.title || '图片'} loading="lazy" /><div className="image-meta"><strong>{image.title || '未命名图片'}</strong><span>{[image.format?.toUpperCase(), imageSize(image.size)].filter(Boolean).join(' · ')}</span>{image.original_ready === false ? <span>原图上传中</span> : <a href={resolveMediaUrl(apiBaseUrl, image.url)} target="_blank" rel="noopener noreferrer">查看原图</a>}</div></article>)}</div>}
    <Pagination label="图片分页" page={images.page} pageSize={images.pageSize} total={images.total} loading={loading} onPageChange={setImagePage} onPageSizeChange={value => { setImages(current => ({ ...current, pageSize: value })); setImagePage(1) }} />
  </section>
}
