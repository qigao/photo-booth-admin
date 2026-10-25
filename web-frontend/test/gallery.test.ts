import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiClient } from '../src/api'
import { galleryPaginationQuery, getGalleryObjectURL, normalizeAlbumsPage, normalizeAlbumsResponse, normalizeImagesPage, normalizeImagesResponse, resolveMediaUrl } from '../src/gallery'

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

test('requests fresh preview and download signatures while file bytes stay on RustFS', async () => {
  const requests: Request[] = []
  const client = new ApiClient({
    baseUrl: 'https://admin.example.test/gateway',
    token: () => 'gallery-token',
    fetcher: async (input, init) => {
      requests.push(new Request(input, init))
      return new Response(JSON.stringify({ url: 'https://files.example.test/gallery/photo.jpg?X-Amz-Signature=abc' }), { status: 200 })
    },
  })

  assert.equal(await getGalleryObjectURL(client, 'photo 1', 'preview', true), 'https://files.example.test/gallery/photo.jpg?X-Amz-Signature=abc')
  assert.equal(await getGalleryObjectURL(client, 'photo 1', 'download'), 'https://files.example.test/gallery/photo.jpg?X-Amz-Signature=abc')
  assert.deepEqual(requests.map(request => new URL(request.url).pathname), [
    '/gateway/v1/images/photo%201/view-url', '/gateway/v1/images/photo%201/download-url',
  ])
  assert.equal(new URL(requests[0].url).search, '?variant=thumbnail')
  assert.equal(requests[0].headers.get('authorization'), 'Bearer gallery-token')
})

test('rejects non-HTTP file addresses before browser navigation', async () => {
  const client = new ApiClient({
    baseUrl: 'https://admin.example.test/gateway',
    fetcher: async () => new Response(JSON.stringify({ url: 'javascript:alert(1)' }), { status: 200 }),
  })
  await assert.rejects(() => getGalleryObjectURL(client, 'photo-1', 'download'), /RustFS 地址无效/)
})
