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
