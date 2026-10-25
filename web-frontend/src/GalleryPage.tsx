import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { galleryPaginationQuery, getGalleryObjectURL, normalizeAlbumsPage, normalizeImagesPage, resolveMediaUrl, type GalleryAlbum, type GalleryImage, type GalleryPage } from './gallery'
import { Pagination } from './PaginationControl'
import { useModalDialog } from './useModalDialog'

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
  const [busyImageID, setBusyImageID] = useState('')
  const [preview, setPreview] = useState<{ id: string; title: string; url: string; originalReady: boolean } | null>(null)
  const [previewError, setPreviewError] = useState('')
  const [previewActionError, setPreviewActionError] = useState('')
  const previewModal = useModalDialog(Boolean(preview), () => setPreview(null))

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

  const openPreview = async (image: GalleryImage) => {
    setBusyImageID(image.id)
    setError('')
    setPreviewError('')
    setPreviewActionError('')
    try {
      const url = await getGalleryObjectURL(client, image.id, 'preview', image.original_ready === false)
      setPreview({ id: image.id, title: image.title || '未命名图片', url, originalReady: image.original_ready !== false })
    } catch {
      setError('无法获取 RustFS 图片预览地址，请稍后重试')
    } finally {
      setBusyImageID('')
    }
  }

  const downloadOriginal = async (image: Pick<GalleryImage, 'id'>) => {
    setBusyImageID(image.id)
    setError('')
    setPreviewActionError('')
    try {
      const url = await getGalleryObjectURL(client, image.id, 'download')
      const link = document.createElement('a')
      link.href = url
      link.rel = 'noopener noreferrer'
      document.body.appendChild(link)
      link.click()
      link.remove()
    } catch {
      if (preview?.id === image.id) setPreviewActionError('无法获取 RustFS 原图下载地址，请稍后重试')
      else setError('无法获取 RustFS 原图下载地址，请稍后重试')
    } finally {
      setBusyImageID('')
    }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="gallery-title"><div className="section-heading"><div><p className="eyebrow">GALLERY</p><h2 id="gallery-title">图片库</h2></div></div><p className="empty-state">当前角色没有图片查看权限。</p></section>

  return <section className="page-panel" aria-labelledby="gallery-title" aria-busy={loading}>
    <div className="section-heading"><div><p className="eyebrow">GALLERY</p><h2 id="gallery-title">图片库</h2></div><span>共 {images.total} 张图片</span><ActionButton className="secondary-button" type="button" disabled={loading} onClick={() => setRefreshVersion(value => value + 1)}>刷新照片</ActionButton></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <p className="sr-only" role="status">{busyImageID ? '正在获取 RustFS 图片地址' : ''}</p>
    <div className="album-tabs" aria-label="相册筛选">
      <ActionButton type="button" className={selectedAlbum ? 'album-tab' : 'album-tab selected'} aria-pressed={!selectedAlbum} onClick={() => { setSelectedAlbum(''); setImagePage(1) }}>全部</ActionButton>
      {albums.items.map(album => <ActionButton type="button" className={selectedAlbum === album.id ? 'album-tab selected' : 'album-tab'} aria-pressed={selectedAlbum === album.id} key={album.id} onClick={() => { setSelectedAlbum(album.id); setImagePage(1) }}>{album.name}</ActionButton>)}
    </div>
    <Pagination label="相册分页" page={albums.page} pageSize={albums.pageSize} total={albums.total} loading={loading} onPageChange={value => { setAlbumPage(value); setSelectedAlbum(''); setImagePage(1) }} onPageSizeChange={value => { setAlbums(current => ({ ...current, pageSize: value })); setAlbumPage(1); setSelectedAlbum(''); setImagePage(1) }} />
    {loading ? <div className="image-grid" aria-label="正在加载图片">{Array.from({ length: 8 }, (_, index) => <div className="image-card skeleton" key={index} />)}</div>
      : images.items.length === 0 ? <p className="empty-state">当前筛选没有图片。</p>
        : <div className="image-grid">{images.items.map(image => <article className="image-card" key={image.id}><img src={resolveMediaUrl(apiBaseUrl, image.thumbnail_url)} alt={image.title || '图片'} loading="lazy" /><div className="image-meta"><strong>{image.title || '未命名图片'}</strong><span>{[image.format?.toUpperCase(), imageSize(image.size)].filter(Boolean).join(' · ')}</span>{image.original_ready === false && <span>原图上传中</span>}<div className="image-actions"><ActionButton type="button" className="secondary-button" aria-label={`预览${image.title || '未命名图片'}`} disabled={Boolean(busyImageID)} onClick={event => { previewModal.rememberTrigger(event.currentTarget); void openPreview(image) }}>预览</ActionButton><ActionButton type="button" className="secondary-button" aria-label={`下载${image.title || '未命名图片'}原图`} disabled={Boolean(busyImageID) || image.original_ready === false} onClick={() => void downloadOriginal(image)}>下载</ActionButton></div></div></article>)}</div>}
    <Pagination label="图片分页" page={images.page} pageSize={images.pageSize} total={images.total} loading={loading} onPageChange={setImagePage} onPageSizeChange={value => { setImages(current => ({ ...current, pageSize: value })); setImagePage(1) }} />
    {preview && <div className="dialog-backdrop" role="presentation"><dialog ref={previewModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="gallery-preview-title"><div className="dialog-heading"><h3 id="gallery-preview-title">{preview.title}</h3><ActionButton type="button" className="text-button" aria-label="关闭图片预览" onClick={() => setPreview(null)}>×</ActionButton></div>{previewError ? <p className="inline-error" role="alert">{previewError}</p> : <img className="gallery-preview-image" src={preview.url} alt={preview.title} onError={() => setPreviewError('RustFS 图片预览失败，请重新打开后重试')} />}{previewActionError && <p className="inline-error" role="alert">{previewActionError}</p>}<div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => setPreview(null)}>关闭</ActionButton>{preview.originalReady ? <ActionButton type="button" className="primary-button" disabled={Boolean(busyImageID)} onClick={() => void downloadOriginal({ id: preview.id })}>下载原图</ActionButton> : <span>原图上传中</span>}</div></dialog></div>}
  </section>
}
