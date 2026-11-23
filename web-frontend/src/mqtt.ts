export type MQTTTrace = {
  id: string
  deviceId: string
  topic: string
  kind: string
  direction: 'inbound' | 'outbound'
  messageKind: string
  schema: string
  payload: string
  createdAt: string
}

export type MQTTTraceResponse = { traces: MQTTTrace[]; total: number; page: number; pageSize: number }

export type MQTTV3Kind = 'action' | 'command' | 'result' | 'event' | 'telemetry' | 'ack'
export type MQTTV3ResultStatus = 'accepted' | 'succeeded' | 'rejected' | 'failed' | 'uncertain'
export type MQTTV3Envelope = {
  version: 3
  id: string
  kind: MQTTV3Kind
  name?: string
  time: number
  reply_to?: string
  trace_id?: string
  expires_at?: number
  data: Record<string, unknown>
  error?: { code: string; message: string }
}

const maxIdentityBytes = 512
const maxMessageBytes = 1024 * 1024
const envelopeFields = new Set(['version', 'id', 'kind', 'name', 'time', 'reply_to', 'trace_id', 'expires_at', 'data', 'error'])
const kinds = new Set<MQTTV3Kind>(['action', 'command', 'result', 'event', 'telemetry', 'ack'])
const commandNames = new Set([
  'order.create', 'app.start', 'app.stop', 'app.restart', 'app.status', 'os.status', 'os.restart', 'os.shutdown',
  'print.submit', 'print.fulfill', 'print.cancel', 'printer.status', 'printer.start', 'printer.stop', 'printer.restart',
  'printer.spooler.restart', 'pricing.update', 'photo_templates.delete', 'screensaver.list', 'screensaver.delete',
  'background.list', 'background.delete', 'app.update', 'photo_templates.update', 'screensaver.update', 'background.update',
])
const namesByKind: Record<Exclude<MQTTV3Kind, 'ack'>, ReadonlySet<string>> = {
  action: new Set(['photo.capture', 'photo.select', 'photo.deselect', 'checkout.start']),
  command: commandNames,
  result: commandNames,
  event: new Set(['session.started', 'session.timed_out', 'photo.captured', 'order.ready_applied', 'payment.applied', 'payment.failure_applied', 'payment.pending', 'payment.completed', 'payment.failed', 'payment.refunded', 'photo.prepare', 'photo.thumbnail_uploaded', 'photo.original_uploaded', 'print.completed', 'print.failed', 'station.status', 'worker.error', 'command.parse_failed', 'app.started', 'app.stopping', 'camera.event', 'device.status', 'maintenance.fault']),
  telemetry: new Set(['device.heartbeat', 'payment.observed', 'ui.transition']),
}
const canonicalNamePattern = /^[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+$/
const resultStatuses = new Set<MQTTV3ResultStatus>(['accepted', 'succeeded', 'rejected', 'failed', 'uncertain'])
const failureStatuses = new Set<MQTTV3ResultStatus>(['rejected', 'failed', 'uncertain'])

function byteLength(value: string): number {
  return new TextEncoder().encode(value).byteLength
}

function identity(value: unknown): value is string {
  return typeof value === 'string' && /[^ \t\r\n]/.test(value) && byteLength(value) <= maxIdentityBytes
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function requiredDataString(data: Record<string, unknown>, field: string): boolean {
  return identity(data[field])
}

function nonBlankStringArray(value: unknown): value is string[] {
  return Array.isArray(value) && value.every(identity)
}

function validKnownData(envelope: MQTTV3Envelope): boolean {
  if (envelope.kind === 'command' && envelope.name === 'order.create') {
    const photoCount = envelope.data.photo_count
    if (!requiredDataString(envelope.data, 'order_id') || !requiredDataString(envelope.data, 'currency') ||
        typeof envelope.data.amount !== 'number' || !Number.isFinite(envelope.data.amount) || envelope.data.amount <= 0 ||
        typeof photoCount !== 'number' || !Number.isInteger(photoCount) || photoCount <= 0) return false
    if ('photo_ids' in envelope.data &&
        (!nonBlankStringArray(envelope.data.photo_ids) || envelope.data.photo_ids.length !== photoCount)) return false
  }
  if (envelope.kind === 'command' && envelope.name === 'print.submit') {
    if (!requiredDataString(envelope.data, 'order_id') || !nonBlankStringArray(envelope.data.image_ids) || envelope.data.image_ids.length === 0) return false
    if ('target' in envelope.data && !requiredDataString(envelope.data, 'target')) return false
    if ('reprint_of' in envelope.data || 'reason' in envelope.data) {
      if (!requiredDataString(envelope.data, 'reprint_of') || !requiredDataString(envelope.data, 'reason') || envelope.data.reprint_of === envelope.id) return false
    }
  }
  if (envelope.kind === 'command') {
    const { name, data } = envelope
    switch (name) {
      case 'os.status': case 'os.restart': case 'os.shutdown': case 'printer.spooler.restart':
        return Object.keys(data).length === 0
      case 'printer.status': case 'printer.start': case 'printer.stop': case 'printer.restart':
        return requiredDataString(data, 'target')
      case 'print.cancel':
        return requiredDataString(data, 'target') && requiredDataString(data, 'job_id')
      case 'app.update': case 'photo_templates.update': case 'background.update': case 'screensaver.update': {
        const artifact = data.artifact
        return requiredDataString(data, name === 'app.update' ? 'target' : 'resource_id') && requiredDataString(data, 'version') &&
          isObject(artifact) && typeof artifact.url === 'string' && artifact.url.startsWith('https://') &&
          artifact.url.length > 8 && byteLength(artifact.url) <= 8192 && !/[\s#\x00]/.test(artifact.url) &&
          typeof artifact.size_bytes === 'number' && Number.isSafeInteger(artifact.size_bytes) && artifact.size_bytes > 0 &&
          typeof artifact.sha256 === 'string' && /^[0-9a-f]{64}$/.test(artifact.sha256)
      }
    }
  }
  if (envelope.kind === 'event' && envelope.name === 'maintenance.fault') {
    const { data } = envelope
    return ['fault_id', 'component', 'code'].every(field => requiredDataString(data, field)) &&
      (data.severity === 'warning' || data.severity === 'error' || data.severity === 'critical') &&
      (data.state === 'raised' || data.state === 'cleared') &&
      typeof data.observed_at === 'number' && Number.isSafeInteger(data.observed_at) && data.observed_at > 0
  }
  return true
}

export function parseMQTTV3Envelope(input: unknown): MQTTV3Envelope | null {
  let value: unknown = input
  if (typeof input === 'string') {
    if (byteLength(input) > maxMessageBytes) return null
    try { value = JSON.parse(input) } catch { return null }
  }
  if (!isObject(value)) return null
  let serialized: string
  try { serialized = JSON.stringify(value) } catch { return null }
  if (byteLength(serialized) > maxMessageBytes ||
      Object.keys(value).some(field => !envelopeFields.has(field))) return null
  if (value.version !== 3 || !identity(value.id) || !kinds.has(value.kind as MQTTV3Kind) ||
      typeof value.time !== 'number' || !Number.isSafeInteger(value.time) || value.time <= 0 || !isObject(value.data)) return null

  const kind = value.kind as MQTTV3Kind
  if (kind === 'ack') {
    if ('name' in value) return null
  } else if (!identity(value.name) || !canonicalNamePattern.test(value.name) || !namesByKind[kind].has(value.name)) {
    return null
  }
  if (kind === 'result' || kind === 'ack') {
    if (!identity(value.reply_to)) return null
  } else if ('reply_to' in value) return null
  if ('trace_id' in value && !identity(value.trace_id)) return null
  if (kind === 'command' && !('expires_at' in value)) return null
  if ('expires_at' in value &&
      (typeof value.expires_at !== 'number' || !Number.isSafeInteger(value.expires_at) || value.expires_at <= value.time)) return null

  let failure = false
  if (kind === 'result') {
    if (!identity(value.data.status) || !resultStatuses.has(value.data.status as MQTTV3ResultStatus)) return null
    failure = failureStatuses.has(value.data.status as MQTTV3ResultStatus)
  }
  if (failure) {
    if (!isObject(value.error) || Object.keys(value.error).some(field => field !== 'code' && field !== 'message') ||
        !identity(value.error.code) || typeof value.error.message !== 'string' || !/[^ \t\r\n]/.test(value.error.message)) return null
  } else if ('error' in value) return null

  const envelope = value as MQTTV3Envelope
  return validKnownData(envelope) ? envelope : null
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function stringField(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

function displayPayload(value: unknown): string {
  if (typeof value === 'string') return value
  try { return JSON.stringify(value ?? {}, null, 2) } catch { return '{}' }
}

export function normalizeMQTTTraceResponse(payload: unknown): MQTTTraceResponse {
  if (!isRecord(payload)) return { traces: [], total: 0, page: 1, pageSize: 50 }
  const traces = Array.isArray(payload.traces) ? payload.traces.flatMap(value => {
    if (!isRecord(value)) return []
    const id = stringField(value.id)
    const deviceId = stringField(value.device_id || value.deviceId)
    const topic = stringField(value.topic)
    if (!id || !deviceId || !topic) return []
    const direction: MQTTTrace['direction'] = stringField(value.direction) === 'outbound' ? 'outbound' : 'inbound'
    return [{
      id, deviceId, topic, kind: stringField(value.kind) || 'unknown', direction,
      messageKind: stringField(value.message_kind || value.messageKind) || 'unknown', schema: stringField(value.schema) || 'unknown',
      payload: displayPayload(value.payload), createdAt: stringField(value.created_at || value.createdAt),
    }]
  }) : []
  return {
    traces,
    total: typeof payload.total === 'number' && payload.total >= 0 ? payload.total : traces.length,
    page: typeof payload.page === 'number' && payload.page > 0 ? payload.page : 1,
    pageSize: typeof payload.page_size === 'number' && payload.page_size > 0 ? payload.page_size : 50,
  }
}
