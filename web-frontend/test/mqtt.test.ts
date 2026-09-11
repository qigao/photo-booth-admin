import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeMQTTTraceResponse } from '../src/mqtt'

test('normalizes legacy MQTT activity from the Go trace endpoint', () => {
  const result = normalizeMQTTTraceResponse({
    traces: [{ id: 'trace-1', device_id: 'booth-1', topic: 'booth/groups/g/devices/booth-1/camera/event', kind: 'camera.event', direction: 'inbound', message_kind: 'payment.request', schema: 'picimpact.payment.v1', payload: { orderId: 'order-1' }, created_at: '2026-09-11T01:02:03Z' }],
    total: 12, page: 2, page_size: 50,
  })

  assert.equal(result.total, 12)
  assert.equal(result.page, 2)
  assert.deepEqual(result.traces[0], {
    id: 'trace-1', deviceId: 'booth-1', topic: 'booth/groups/g/devices/booth-1/camera/event', kind: 'camera.event',
    direction: 'inbound', messageKind: 'payment.request', schema: 'picimpact.payment.v1', payload: '{\n  "orderId": "order-1"\n}', createdAt: '2026-09-11T01:02:03Z',
  })
})
