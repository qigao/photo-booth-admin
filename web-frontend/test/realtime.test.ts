import assert from 'node:assert/strict'
import { test } from 'node:test'
import { initialRealtimeState, reduceRealtime } from '../src/realtime'

test('realtime reducer ignores duplicate events and keeps a bounded message bar', () => {
  const event = { id: 'evt-1', type: 'device.runtime', tenantId: 'tenant-a', message: 'Camera online', at: 10 }
  const once = reduceRealtime(initialRealtimeState, event)
  const twice = reduceRealtime(once, event)
  let current = twice
  for (let index = 0; index < 60; index += 1) {
    current = reduceRealtime(current, {
      id: `evt-${index + 2}`, type: 'device.runtime', tenantId: 'tenant-a', message: `Message ${index}`, at: index + 11,
    })
  }

  assert.equal(twice.messages.length, 1)
  assert.equal(current.messages.length, 50)
  assert.equal(current.messages.at(-1)?.id, 'evt-61')
})

test('realtime reducer drops events for another tenant', () => {
  const state = reduceRealtime(initialRealtimeState, { id: 'evt-1', type: 'device.runtime', tenantId: 'tenant-b', message: 'hidden', at: 10 }, 'tenant-a')
  assert.deepEqual(state, initialRealtimeState)
})
