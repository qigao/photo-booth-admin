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

test('operation notifications enter the bounded realtime stream only for the selected operator', () => {
  const event = normalizeRealtimeEvent({
    id: 'operation.notification:notification-a',
    type: 'operation.notification',
    operatorId: 'operator-a',
    deviceId: 'device-a',
    category: 'operations',
    eventType: 'offline',
    status: 'open',
    message: '设备 A 出现离线告警',
    at: 1_789_470_600_000,
  })

  assert.ok(event)
  const visible = reduceRealtime(initialRealtimeState, event, 'operator-a')
  assert.equal(visible.messages.length, 1)
  assert.equal(visible.messages[0]?.type, 'operation.notification')
  assert.equal(visible.messages[0]?.message, '设备 A 出现离线告警')
  assert.deepEqual(reduceRealtime(initialRealtimeState, event, 'operator-b'), initialRealtimeState)
})

test('normalizes the Go websocket envelope and preserves nested device state', () => {
  const event = normalizeRealtimeEvent({
    type: 'device.runtime',
    payload: {
      operator_id: 'operator-a',
      device_id: 'device-1',
      kind: 'camera',
      seen_at: '2026-09-11T08:00:00.000Z',
      payload: { event_type: 'station.status', status: 'online', message: '设备已上线' },
    },
  })

  assert.deepEqual(event, {
    id: 'device.runtime:device-1:camera:2026-09-11T08:00:00.000Z',
    type: 'device.runtime',
    operatorId: 'operator-a',
    deviceId: 'device-1',
    eventType: 'station.status',
    status: 'online',
    message: '设备已上线',
    at: Date.parse('2026-09-11T08:00:00.000Z'),
  })
  const state = reduceRealtime(initialRealtimeState, event!, 'operator-a')
  assert.equal(state.messages.length, 1)
  assert.equal(state.messages[0]?.deviceId, 'device-1')
  assert.equal(state.messages[0]?.status, 'online')
})

test('reads device state from nested data when the canonical envelope uses data', () => {
  const event = normalizeRealtimeEvent({
    type: 'device.runtime',
    payload: {
      operator_id: 'operator-a', device_id: 'device-1', kind: 'printer/event', seen_at: '2026-09-11T08:01:00.000Z',
      payload: { event_type: 'printer.error', data: { status: 'error', message: '打印机卡纸' } },
    },
  })

  assert.equal(event?.eventType, 'printer.error')
  assert.equal(event?.status, 'error')
  assert.equal(event?.message, '打印机卡纸')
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

test('classifies failed acknowledgements and fault-like device updates as realtime exceptions', async () => {
  const realtimeModule = await import('../src/realtime')
  const isRealtimeException = (realtimeModule as Record<string, unknown>).isRealtimeException
  if (typeof isRealtimeException !== 'function') {
    assert.fail('isRealtimeException is not implemented')
  }

  const classify = isRealtimeException as (message: { type: string; message: string }) => boolean
  assert.equal(classify({ type: 'ack', message: '命令失败：设备离线' }), true)
  assert.equal(classify({ type: 'device.runtime', message: '打印机故障，需要人工处理' }), true)
  assert.equal(classify({ type: 'ack', message: '命令已确认' }), false)
  assert.equal(classify({ type: 'device.runtime', message: '设备状态更新' }), false)
})

test('keeps client-side realtime parsing errors in the bounded exception stream', () => {
  const state = reduceRealtime(initialRealtimeState, {
    id: 'client-error-1', type: 'client.error', message: '实时消息格式无法识别', at: 20,
  })

  assert.equal(state.messages.length, 1)
  assert.equal(state.messages[0]?.type, 'client.error')
})

test('v3 command outcomes retain uncertainty and stable identity in realtime', () => {
 const input = { type: 'device.runtime', payload: { tenant_id: 'tenant-a', device_id: 'station-a', kind: 'trident/event', seen_at: '2026-09-21T00:00:00Z', payload: {version: 3, id: 'result-1', kind: 'result', name: 'print.submit', reply_to: 'command-1', time: 1789950000, data: {status: 'uncertain'}, error: {code: 'uncertain', message: '请核对打印队列'}}}}
 const event = normalizeRealtimeEvent(input)
 assert.ok(event)
 assert.equal(event.eventType, 'print.submit')
 assert.equal(event.status, 'uncertain')
 assert.equal(event.message, '请核对打印队列')
 assert.equal(normalizeRealtimeEvent({...input, payload: {...input.payload, seen_at: '2026-09-21T00:01:00Z'}})?.id, event.id)
})
