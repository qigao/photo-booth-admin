import { resolveApiUrl, type ApiClient } from './api'

export type GalleryImage = {
  id: string
  title?: string
  url: string
  thumbnail_url: string
  original_ready?: boolean
  format?: string
  size?: number
  created_at?: string
}

export type GalleryAlbum = {
  id: string
  name: string
  description?: string
  images: GalleryImage[]
}

export type GalleryPage<T> = { items: T[]; total: number; page: number; pageSize: number; pages: number }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

export function normalizeImagesResponse(payload: unknown): GalleryImage[] {
  if (!isRecord(payload) || !Array.isArray(payload.images)) return []
  return payload.images.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim() || typeof value.url !== 'string' || !value.url.trim()) return []
    const title = typeof value.title === 'string' && value.title.trim() ? value.title.trim() : undefined
    const url = value.url.trim()
    return [{
      id: value.id.trim(),
      title,
      url,
      thumbnail_url: typeof value.thumbnail_url === 'string' && value.thumbnail_url.trim() ? value.thumbnail_url.trim() : url,
      ...(typeof value.original_ready === 'boolean' ? { original_ready: value.original_ready } : {}),
      ...(typeof value.format === 'string' ? { format: value.format } : {}),
      ...(typeof value.size === 'number' ? { size: value.size } : {}),
      ...(typeof value.created_at === 'string' ? { created_at: value.created_at } : {}),
    }]
  })
}

export function normalizeAlbumsResponse(payload: unknown): GalleryAlbum[] {
  if (!isRecord(payload) || !Array.isArray(payload.albums)) return []
  return payload.albums.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim() || typeof value.name !== 'string' || !value.name.trim()) return []
    return [{
      id: value.id.trim(),
      name: value.name.trim(),
      ...(typeof value.description === 'string' ? { description: value.description } : {}),
      images: normalizeImagesResponse({ images: Array.isArray(value.images) ? value.images : [] }),
    }]
  })
}

function pageNumber(value: unknown, fallback: number, minimum = 0): number {
  return typeof value === 'number' && Number.isFinite(value) ? Math.max(minimum, Math.trunc(value)) : fallback
}

export function normalizeImagesPage(payload: unknown): GalleryPage<GalleryImage> {
  const items = normalizeImagesResponse(payload)
  const value = isRecord(payload) ? payload : {}
  const total = pageNumber(value.total, items.length)
  const pageSize = pageNumber(value.page_size, 20, 1)
  return { items, total, page: pageNumber(value.page, 1, 1), pageSize, pages: pageNumber(value.pages, total === 0 ? 0 : Math.ceil(total / pageSize)) }
}

export function normalizeAlbumsPage(payload: unknown): GalleryPage<GalleryAlbum> {
  const items = normalizeAlbumsResponse(payload)
  const value = isRecord(payload) ? payload : {}
  const total = pageNumber(value.total, items.length)
  const pageSize = pageNumber(value.page_size, 20, 1)
  return { items, total, page: pageNumber(value.page, 1, 1), pageSize, pages: pageNumber(value.pages, total === 0 ? 0 : Math.ceil(total / pageSize)) }
}

export function galleryPaginationQuery(input: { page: number; pageSize: number; albumId?: string }): string {
  const query = new URLSearchParams({ page: String(Math.max(1, Math.trunc(input.page))), page_size: String(Math.max(1, Math.min(100, Math.trunc(input.pageSize)))) })
  if (input.albumId?.trim()) query.set('album_id', input.albumId.trim())
  return query.toString()
}

export function resolveMediaUrl(baseUrl: string, mediaUrl: string): string {
  const value = mediaUrl.trim()
  if (!value || /^[a-z][a-z\d+.-]*:/i.test(value)) return value
  return resolveApiUrl(baseUrl, value)
}

export async function getGalleryObjectURL(client: ApiClient, imageId: string, kind: 'preview' | 'download', thumbnail = false): Promise<string> {
  const path = `/api/v1/images/${encodeURIComponent(imageId)}/${kind === 'download' ? 'download-url' : 'view-url'}`
  const response = await client.get<{ url: unknown }>(thumbnail && kind === 'preview' ? `${path}?variant=thumbnail` : path)
  if (typeof response.url !== 'string') throw new Error('RustFS 地址不可用')
  const value = response.url.trim()
  let parsed: URL
  try { parsed = new URL(value) } catch { throw new Error('RustFS 地址无效') }
  if (!['http:', 'https:'].includes(parsed.protocol) || parsed.username || parsed.password) throw new Error('RustFS 地址无效')
  return value
}
