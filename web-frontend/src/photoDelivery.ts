export type PhotoCollection = { id: string; deviceId: string; deviceName: string; location: string; previewUrl: string; createdAt: string; photoCount: number; thumbnailCount: number; originalCount: number }
export type CollectionPhoto = { id: string; title: string; thumbnailUrl: string; url: string; originalReady: boolean }
const record = (value: unknown): Record<string, unknown> => typeof value === 'object' && value !== null ? value as Record<string, unknown> : {}
const text = (value: unknown): string => typeof value === 'string' ? value : ''
const count = (value: unknown): number => typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : 0
export function normalizePhotoCollections(payload: unknown): { collections: PhotoCollection[]; total: number } {
 const root = record(payload)
 return { total: count(root.total), collections: (Array.isArray(root.collections) ? root.collections : []).flatMap(value => {
  const item = record(value); const id = text(item.id)
  return id ? [{ id, deviceId: text(item.device_id), deviceName: text(item.device_name), location: text(item.location), previewUrl: text(item.preview_url), createdAt: text(item.created_at), photoCount: count(item.photo_count), thumbnailCount: count(item.thumbnail_count), originalCount: count(item.original_count) }] : []
 }) }
}
export function normalizeCollectionPhotos(payload: unknown): { images: CollectionPhoto[]; total: number } {
 const root = record(payload)
 return { total: count(root.total), images: (Array.isArray(root.images) ? root.images : []).flatMap(value => {
  const item = record(value); const id = text(item.id)
  return id ? [{ id, title: text(item.title), thumbnailUrl: text(item.thumbnail_url), url: text(item.url), originalReady: item.original_ready === true }] : []
 }) }
}
