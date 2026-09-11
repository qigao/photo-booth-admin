export type RealtimeEvent = {
  id: string
  type: string
  tenantId?: string
  message?: string
  at?: number
  payload?: unknown
}

export type RealtimeMessage = Required<Pick<RealtimeEvent, 'id' | 'type'>> & {
  tenantId?: string
  message: string
  at: number
}

export type RealtimeState = {
  messages: RealtimeMessage[]
  seen: string[]
}

export const initialRealtimeState: RealtimeState = { messages: [], seen: [] }

export function reduceRealtime(state: RealtimeState, event: RealtimeEvent, tenantId?: string): RealtimeState {
  if (!event.id || state.seen.includes(event.id)) return state
  if (tenantId && event.tenantId && event.tenantId !== tenantId) return state
  if (event.type !== 'device.runtime' && event.type !== 'ack') return state

  const message: RealtimeMessage = {
    id: event.id,
    type: event.type,
    tenantId: event.tenantId,
    message: event.message ?? (event.type === 'ack' ? 'Command acknowledgement received' : 'Device status updated'),
    at: event.at ?? Date.now(),
  }
  return {
    messages: [...state.messages, message].slice(-50),
    seen: [...state.seen, event.id].slice(-200),
  }
}
