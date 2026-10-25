import { resolveApiUrl } from './api'
import { parseMQTTV3Envelope } from './mqtt'

export type RealtimeEvent = {
  id: string
  type: string
  operatorId?: string
  deviceId?: string
  category?: string
  eventType?: string
  status?: string
  message?: string
  at?: number
  payload?: unknown
}

export type RealtimeMessage = Required<Pick<RealtimeEvent, 'id' | 'type'>> & {
  operatorId?: string
  deviceId?: string
  category?: string
  eventType?: string
  status?: string
  message: string
  at: number
}

export type RealtimeState = {
  messages: RealtimeMessage[]
  seen: string[]
}

export const initialRealtimeState: RealtimeState = { messages: [], seen: [] }

const exceptionPattern = /(?:失败|异常|错误|故障|离线|超时|不可用|failed|error|fault|offline|timeout|unavailable)/i

export function isRealtimeException(message: Pick<RealtimeMessage, 'type' | 'message'>): boolean {
  return exceptionPattern.test(message.message)
}

export function browserRealtimeUrl(baseUrl: string, token?: string | null): string {
  const endpoint = resolveApiUrl(baseUrl, '/api/v1/ws')
  const value = token?.trim()
  return value ? `${endpoint}?token=${encodeURIComponent(value)}` : endpoint
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function stringField(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() ? value.trim() : undefined
}

function firstString(...values: unknown[]): string | undefined {
  for (const value of values) {
    const result = stringField(value)
    if (result) return result
  }
  return undefined
}

export function normalizeRealtimeEvent(input: unknown): RealtimeEvent | null {
  if (!isRecord(input)) return null
  const type = stringField(input.type)
  if (!type) return null

  const directId = stringField(input.id)
  if (directId) {
    const operatorId = stringField(input.operatorId) ?? stringField(input.tenantId)
    const deviceId = stringField(input.deviceId) ?? stringField(input.device_id)
    const category = stringField(input.category)
    const eventType = stringField(input.eventType) ?? stringField(input.event_type)
    const status = stringField(input.status)
    return {
      id: directId,
      type,
      ...(operatorId ? { operatorId } : {}),
      ...(deviceId ? { deviceId } : {}),
      ...(category ? { category } : {}),
      ...(eventType ? { eventType } : {}),
      ...(status ? { status } : {}),
      message: stringField(input.message),
      at: typeof input.at === 'number' ? input.at : undefined,
    }
  }

  if (!isRecord(input.payload)) return null
  if (type === 'ack') {
    const id = stringField(input.payload.id)
    if (!id || typeof input.payload.ok !== 'boolean') return null
    const operatorId = stringField(input.payload.operator_id) ?? stringField(input.payload.tenant_id)
    return {
      id,
      type,
      ...(operatorId ? { operatorId } : {}),
      message: input.payload.ok ? '命令已确认' : `命令失败${stringField(input.payload.error) ? `：${stringField(input.payload.error)}` : ''}`,
      at: typeof input.payload.at === 'number' ? input.payload.at : 0,
    }
  }

  if (type !== 'device.runtime') return null
  const operatorId = stringField(input.payload.operator_id) ?? stringField(input.payload.tenant_id)
  const deviceId = stringField(input.payload.device_id)
  const kind = stringField(input.payload.kind)
  const seenAt = stringField(input.payload.seen_at)
  if (!operatorId || !deviceId || !kind || !seenAt) return null
  const runtimePayload = isRecord(input.payload.payload) ? input.payload.payload : {}
  const v3Envelope = runtimePayload.version === 3 ? parseMQTTV3Envelope(runtimePayload) : null
  if (runtimePayload.version === 3 && !v3Envelope) return null
  const runtimeData = v3Envelope?.data ?? (isRecord(runtimePayload.data) ? runtimePayload.data : {})
  const nestedPayload = isRecord(runtimePayload.payload) ? runtimePayload.payload : {}
  const category = firstString(runtimePayload.category, runtimeData.category, nestedPayload.category)
  const eventType = firstString(v3Envelope?.name, runtimePayload.event_type, runtimePayload.eventType, runtimeData.event_type, runtimeData.eventType, nestedPayload.event_type, nestedPayload.eventType)
  const status = firstString(runtimePayload.status, runtimeData.device_status, runtimeData.status, nestedPayload.status)
  const runtimeError = v3Envelope?.error ?? (isRecord(runtimePayload.error) ? runtimePayload.error : {})
  const message = firstString(input.payload.message, runtimeError.message, runtimePayload.message, runtimeData.message, nestedPayload.message)
  const parsedAt = Date.parse(seenAt)
  return {
    id: `device.runtime:${deviceId}:${v3Envelope?.id ?? `${kind}:${seenAt}`}`,
    type,
    operatorId,
    deviceId,
    ...(category ? { category } : {}),
    ...(eventType ? { eventType } : {}),
    ...(status ? { status } : {}),
    message: message ?? `${deviceId} ${eventType ?? kind}${status ? `：${status}` : ''} 状态更新`,
    at: Number.isNaN(parsedAt) ? 0 : parsedAt,
  }
}

export function reduceRealtime(state: RealtimeState, event: RealtimeEvent, operatorId?: string): RealtimeState {
  if (!event.id || state.seen.includes(event.id)) return state
  if (operatorId && event.operatorId && event.operatorId !== operatorId) return state
  if (event.type !== 'device.runtime' && event.type !== 'operation.notification' && event.type !== 'ack' && event.type !== 'client.error') return state

  const message: RealtimeMessage = {
    id: event.id,
    type: event.type,
    operatorId: event.operatorId,
    deviceId: event.deviceId,
    category: event.category,
    eventType: event.eventType,
    status: event.status,
    message: event.message ?? (event.type === 'ack' ? 'Command acknowledgement received' : 'Device status updated'),
    at: event.at ?? Date.now(),
  }
  return {
    messages: [...state.messages, message].slice(-50),
    seen: [...state.seen, event.id].slice(-200),
  }
}
