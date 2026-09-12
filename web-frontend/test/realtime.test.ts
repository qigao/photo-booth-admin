import assert from 'node:assert/strict'
import { test } from 'node:test'
import { initialRealtimeState, normalizeRealtimeEvent, reduceRealtime } from '../src/realtime'

test('realtime reducer ignores duplicate events and keeps a bounded message bar', () => {
  const event = { id: 'evt-1', type: 'device.runtime', operatorId: 'operator-a', message: 'Camera online', at: 10 }
  const once = reduceRealtime(initialRealtimeState, event)
  const twice = reduceRealtime(once, event)
  let current = twice
  for (let index = 0; index < 60; index += 1) {
    current = reduceRealtime(current, {
      id: `evt-${index + 2}`, type: 'device.runtime', operatorId: 'operator-a', message: `Message ${index}`, at: index + 11,
    })
  }

  assert.equal(twice.messages.length, 1)
  assert.equal(current.messages.length, 50)
  assert.equal(current.messages.at(-1)?.id, 'evt-61')
})

test('realtime reducer drops events for another operator', () => {
  const state = reduceRealtime(initialRealtimeState, { id: 'evt-1', type: 'device.runtime', operatorId: 'operator-b', message: 'hidden', at: 10 }, 'operator-a')
  assert.deepEqual(state, initialRealtimeState)
})

test('normalizes the Go websocket envelope and derives a stable device event id', () => {
  const event = normalizeRealtimeEvent({
    type: 'device.runtime',
    payload: {
      operator_id: 'operator-a',
      device_id: 'device-1',
      kind: 'camera',
      seen_at: '2026-09-11T08:00:00.000Z',
      payload: { status: 'online' },
    },
  })

  assert.deepEqual(event, {
    id: 'device.runtime:device-1:camera:2026-09-11T08:00:00.000Z',
    type: 'device.runtime',
    operatorId: 'operator-a',
    message: 'device-1 camera 状态更新',
    at: Date.parse('2026-09-11T08:00:00.000Z'),
  })
  assert.equal(reduceRealtime(initialRealtimeState, event!, 'operator-a').messages.length, 1)
})

test('normalizes Go command acknowledgements and rejects malformed wire payloads', () => {
  const event = normalizeRealtimeEvent({ type: 'ack', payload: { id: 'command-1', ok: true } })
  assert.deepEqual(event, { id: 'command-1', type: 'ack', message: '命令已确认', at: 0 })
  assert.equal(normalizeRealtimeEvent({ type: 'device.runtime', payload: { device_id: 'missing-operator' } }), null)
})

test('normalizes legacy tenant scope fields as an operator compatibility alias', () => {
  const event = normalizeRealtimeEvent({ type: 'ack', payload: { id: 'command-legacy', ok: true, tenant_id: 'operator-a' } })
  assert.equal(event?.operatorId, 'operator-a')
})

test('browser realtime uses the auth cookie when no bearer token is stored', async () => {
  const realtimeModule = await import('../src/realtime')
  const browserRealtimeUrl = (realtimeModule as Record<string, unknown>).browserRealtimeUrl
  if (typeof browserRealtimeUrl !== 'function') {
    assert.fail('browserRealtimeUrl is not implemented')
  }

  const makeUrl = browserRealtimeUrl as (baseUrl: string, token?: string | null) => string
  assert.equal(makeUrl('wss://admin.example.test/gateway', null), 'wss://admin.example.test/gateway/v1/ws')
  assert.equal(makeUrl('wss://admin.example.test/gateway', 'session-token'), 'wss://admin.example.test/gateway/v1/ws?token=session-token')
})
