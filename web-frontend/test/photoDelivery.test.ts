import assert from 'node:assert/strict'
import test from 'node:test'
import { normalizePhotoCollections, normalizeCollectionPhotos } from '../src/photoDelivery'

test('collections are upload sessions and do not depend on orders or claims', () => {
 assert.deepEqual(normalizePhotoCollections({ collections: [{ id: 'ord-session-a', device_id: 'booth', photo_count: 2, thumbnail_count: 2, original_count: 1 }], total: 1 }), { total: 1, collections: [{ id: 'ord-session-a', deviceId: 'booth', deviceName: '', location: '', previewUrl: '', createdAt: '', photoCount: 2, thumbnailCount: 2, originalCount: 1 }] })
})
test('thumbnail-only images remain visible before originals arrive', () => {
 const result = normalizeCollectionPhotos({ images: [{ id: 'photo', thumbnail_url: 'https://s3.example/thumb', url: '', original_ready: false }], total: 1 })
 assert.equal(result.images.length, 1)
 assert.equal(result.images[0].originalReady, false)
 assert.equal(result.images[0].thumbnailUrl, 'https://s3.example/thumb')
})
