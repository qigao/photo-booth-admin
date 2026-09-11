import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeAlbumsResponse, normalizeImagesResponse, resolveMediaUrl } from '../src/gallery'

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
