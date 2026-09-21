import assert from 'node:assert/strict'
import { test } from 'node:test'
import { galleryPaginationQuery, normalizeAlbumsPage, normalizeAlbumsResponse, normalizeImagesPage, normalizeImagesResponse, resolveMediaUrl } from '../src/gallery'

test('keeps thumbnail and original readiness separate for progressive camera uploads', () => {
  const images = normalizeImagesResponse({ images: [{ id: 'camera-1', url: 'https://s3.example/thumbnail.jpg', thumbnail_url: 'https://s3.example/thumbnail.jpg', original_ready: false }] })
  assert.equal(images[0].original_ready, false)
  assert.equal(images[0].thumbnail_url, 'https://s3.example/thumbnail.jpg')
})

test('normalizes Go gallery responses and keeps only displayable images', () => {
  assert.deepEqual(normalizeImagesResponse({ images: [
    { id: 'image-1', title: null, url: '/api/media/a.jpg', thumbnail_url: '', format: 'jpg', size: 1024 },
    { id: '', url: '/broken' },
  ] }), [{ id: 'image-1', title: undefined, url: '/api/media/a.jpg', thumbnail_url: '/api/media/a.jpg', format: 'jpg', size: 1024 }])
  assert.deepEqual(normalizeAlbumsResponse({ albums: [{ id: 'album-1', name: 'Summer', images: [] }, { id: '', name: 'Invalid' }] }), [{ id: 'album-1', name: 'Summer', images: [] }])
})

test('resolves backend-relative media URLs against the backend origin', () => {
  assert.equal(resolveMediaUrl('https://api.example.test', '/api/media/a.jpg'), 'https://api.example.test/api/media/a.jpg')
  assert.equal(resolveMediaUrl('https://api.example.test', 'https://cdn.example.test/a.jpg'), 'https://cdn.example.test/a.jpg')
})

test('normalizes gallery pagination and keeps album filters in the backend query', () => {
  assert.deepEqual(normalizeImagesPage({ images: [{ id: 'image-1', url: '/one.jpg' }], total: 23, page: 2, page_size: 10, pages: 3 }), { items: [{ id: 'image-1', title: undefined, url: '/one.jpg', thumbnail_url: '/one.jpg' }], total: 23, page: 2, pageSize: 10, pages: 3 })
  assert.deepEqual(normalizeAlbumsPage({ albums: [{ id: 'album-1', name: '一号' }], total: 12, page: 2, page_size: 10, pages: 2 }), { items: [{ id: 'album-1', name: '一号', images: [] }], total: 12, page: 2, pageSize: 10, pages: 2 })
  assert.equal(galleryPaginationQuery({ page: 2, pageSize: 20, albumId: 'album one' }), 'page=2&page_size=20&album_id=album+one')
})
