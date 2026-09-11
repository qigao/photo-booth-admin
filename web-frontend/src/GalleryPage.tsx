import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { normalizeAlbumsResponse, normalizeImagesResponse, resolveMediaUrl, type GalleryAlbum, type GalleryImage } from './gallery'

type GalleryPageProps = { client: ApiClient; apiBaseUrl: string; canRead: boolean }

function imageSize(size?: number): string {
  if (!Number.isFinite(size) || size === undefined) return '大小未知'
  if (size < 1024) return `${size} B`
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
  return `${(size / (1024 * 1024)).toFixed(1)} MB`
}

export function GalleryPage({ client, apiBaseUrl, canRead }: GalleryPageProps) {
  const [albums, setAlbums] = useState<GalleryAlbum[]>([])
  const [images, setImages] = useState<GalleryImage[]>([])
  const [selectedAlbum, setSelectedAlbum] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!canRead) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError('')
    const imagePath = selectedAlbum ? `/api/v1/images?album_id=${encodeURIComponent(selectedAlbum)}` : '/api/v1/images'
    Promise.all([client.get<unknown>('/api/v1/albums'), client.get<unknown>(imagePath)]).then(([albumResponse, imageResponse]) => {
      if (cancelled) return
      setAlbums(normalizeAlbumsResponse(albumResponse))
      setImages(normalizeImagesResponse(imageResponse))
    }).catch(() => {
      if (!cancelled) setError('图片库暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client, selectedAlbum])

  if (!canRead) return <section className="page-panel" aria-labelledby="gallery-title"><div className="section-heading"><div><p className="eyebrow">GALLERY</p><h2 id="gallery-title">图片库</h2></div></div><p className="empty-state">当前角色没有图片查看权限。</p></section>

  return <section className="page-panel" aria-labelledby="gallery-title" aria-busy={loading}>
    <div className="section-heading"><div><p className="eyebrow">GALLERY</p><h2 id="gallery-title">图片库</h2></div><span>{images.length} 张图片</span></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="album-tabs" aria-label="相册筛选">
      <button type="button" className={selectedAlbum ? 'album-tab' : 'album-tab selected'} aria-pressed={!selectedAlbum} onClick={() => setSelectedAlbum('')}>全部</button>
      {albums.map(album => <button type="button" className={selectedAlbum === album.id ? 'album-tab selected' : 'album-tab'} aria-pressed={selectedAlbum === album.id} key={album.id} onClick={() => setSelectedAlbum(album.id)}>{album.name}</button>)}
    </div>
    {loading ? <div className="image-grid" aria-label="正在加载图片">{Array.from({ length: 8 }, (_, index) => <div className="image-card skeleton" key={index} />)}</div>
      : images.length === 0 ? <p className="empty-state">当前筛选没有图片。</p>
        : <div className="image-grid">{images.map(image => <article className="image-card" key={image.id}><img src={resolveMediaUrl(apiBaseUrl, image.thumbnail_url)} alt={image.title || '图片'} loading="lazy" /><div className="image-meta"><strong>{image.title || '未命名图片'}</strong><span>{[image.format?.toUpperCase(), imageSize(image.size)].filter(Boolean).join(' · ')}</span></div></article>)}</div>}
  </section>
}
