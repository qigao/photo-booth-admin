import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { parseMQTTV3Envelope } from '../src/mqtt'
import { normalizeRealtimeEvent } from '../src/realtime'

type Fixture = {
  valid: {
    camera_event_topic: string
    trident_event_topic: string
    camera_command_topic: string
    trident_command_topic: string
    camera_event: Record<string, unknown>
    trident_event: Record<string, unknown>
    station_command: Record<string, unknown>
    envelopes: Record<string, unknown>[]
    websocket_events: unknown[]
  }
  invalid_envelopes: Record<string, unknown>[]
  expired: { message: Record<string, unknown> }
  invalid_topics: string[]
  foreign_domain_topic: string
}

const fixture = JSON.parse(readFileSync(new URL('../../docs/architecture/mqtt-fixtures.json', import.meta.url), 'utf8')) as Fixture

test('uses the shared MQTT fixture for canonical topics and envelopes', () => {
  assert.match(fixture.valid.camera_event_topic, /^demo-domain\/service\/station-1\/camera\/event$/)
  assert.match(fixture.valid.trident_event_topic, /^demo-domain\/service\/station-1\/trident\/event$/)
  assert.match(fixture.valid.camera_command_topic, /^demo-domain\/groups\/group-1\/devices\/station-1\/camera\/command$/)
  assert.match(fixture.valid.trident_command_topic, /^demo-domain\/groups\/group-1\/devices\/station-1\/trident\/command$/)
  assert.equal(fixture.valid.camera_event.version, 3)
  assert.equal(fixture.valid.trident_event.kind, 'event')
  assert.equal(fixture.valid.station_command.version, 3)
  assert.equal(fixture.valid.station_command.kind, 'command')
  assert.ok(Number(fixture.valid.station_command.expires_at) > 0)
  assert.ok(Number(fixture.expired.message.expires_at) > 0)
  assert.ok(fixture.invalid_topics.length >= 3)
  assert.notEqual(fixture.foreign_domain_topic.split('/')[0], 'demo-domain')

  for (const envelope of [fixture.valid.camera_event, fixture.valid.trident_event, fixture.valid.station_command, ...fixture.valid.envelopes]) {
    assert.ok(parseMQTTV3Envelope(envelope), JSON.stringify(envelope))
  }
  for (const envelope of fixture.invalid_envelopes) {
    assert.equal(parseMQTTV3Envelope(envelope), null, JSON.stringify(envelope))
  }
})

test('uses the shared websocket fixtures with the SPA realtime normalizer', () => {
  const runtime = normalizeRealtimeEvent(fixture.valid.websocket_events[0])
  const acknowledgement = normalizeRealtimeEvent(fixture.valid.websocket_events[1])

  assert.equal(runtime?.type, 'device.runtime')
  assert.equal(runtime?.operatorId, 'operator-1')
  assert.equal(acknowledgement?.type, 'ack')
  assert.equal(acknowledgement?.id, 'op-1')
  assert.equal(normalizeRealtimeEvent({ type: 'unsupported', payload: {} }), null)
})
