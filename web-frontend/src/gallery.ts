import { resolveApiUrl } from './api'

export type GalleryImage = {
  id: string
  title?: string
  url: string
  thumbnail_url: string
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

export function resolveMediaUrl(baseUrl: string, mediaUrl: string): string {
  const value = mediaUrl.trim()
  if (!value || /^[a-z][a-z\d+.-]*:/i.test(value)) return value
  return resolveApiUrl(baseUrl, value)
}
