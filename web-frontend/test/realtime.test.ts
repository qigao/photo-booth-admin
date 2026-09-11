import assert from 'node:assert/strict'
import { test } from 'node:test'
import { initialRealtimeState, normalizeRealtimeEvent, reduceRealtime } from '../src/realtime'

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

test('normalizes the Go websocket envelope and derives a stable device event id', () => {
  const event = normalizeRealtimeEvent({
    type: 'device.runtime',
    payload: {
      tenant_id: 'tenant-a',
      device_id: 'device-1',
      kind: 'camera',
      seen_at: '2026-09-11T08:00:00.000Z',
      payload: { status: 'online' },
    },
  })

  assert.deepEqual(event, {
    id: 'device.runtime:device-1:camera:2026-09-11T08:00:00.000Z',
    type: 'device.runtime',
    tenantId: 'tenant-a',
    message: 'device-1 camera 状态更新',
    at: Date.parse('2026-09-11T08:00:00.000Z'),
  })
  assert.equal(reduceRealtime(initialRealtimeState, event!, 'tenant-a').messages.length, 1)
})

test('normalizes Go command acknowledgements and rejects malformed wire payloads', () => {
  const event = normalizeRealtimeEvent({ type: 'ack', payload: { id: 'command-1', ok: true } })
  assert.deepEqual(event, { id: 'command-1', type: 'ack', message: '命令已确认', at: 0 })
  assert.equal(normalizeRealtimeEvent({ type: 'device.runtime', payload: { device_id: 'missing-tenant' } }), null)
})
