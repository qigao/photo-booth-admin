export type LifecycleState = 'legacy' | 'delivered' | 'active' | 'disabled' | string
export type DeviceLifecycle = { id: string; station_id: string; operator_id: string; state: LifecycleState; ownership_started_at: string; revision: number; reason: string; updated_at: string }
export type LifecycleEvent = { id: string; action: string; actor_id: string; reason: string; created_at: string }
export type OwnershipHistory = { id: string; operator_id: string; location: string; started_at: string; ended_at: string | null; actor_id: string; reason: string }
export type LifecycleResponse = { station: Record<string, unknown>; lifecycle: DeviceLifecycle; events: LifecycleEvent[]; ownershipHistory: OwnershipHistory[]; contractNote: string }

function record(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null }
function text(value: unknown): string { return typeof value === 'string' ? value.trim() : '' }
function number(value: unknown): number { return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? Math.floor(value) : 0 }

export function normalizeLifecycleResponse(value: unknown): LifecycleResponse | null {
  if (!record(value) || !record(value.lifecycle)) return null
  const lifecycle = value.lifecycle
  if (!text(lifecycle.station_id) || !text(lifecycle.state)) return null
  const events = Array.isArray(value.events) ? value.events.flatMap(item => record(item) && text(item.id) ? [{ id: text(item.id), action: text(item.action), actor_id: text(item.actor_id), reason: text(item.reason), created_at: text(item.created_at) }] : []) : []
  const ownershipHistory = Array.isArray(value.ownership_history) ? value.ownership_history.flatMap(item => record(item) && text(item.id) ? [{ id: text(item.id), operator_id: text(item.operator_id || item.tenant_id), location: text(item.location), started_at: text(item.started_at), ended_at: text(item.ended_at) || null, actor_id: text(item.actor_id), reason: text(item.reason) }] : []) : []
  return { station: record(value.station) ? value.station : {}, lifecycle: { id: text(lifecycle.id), station_id: text(lifecycle.station_id), operator_id: text(lifecycle.operator_id || lifecycle.tenant_id), state: text(lifecycle.state), ownership_started_at: text(lifecycle.ownership_started_at), revision: number(lifecycle.revision), reason: text(lifecycle.reason), updated_at: text(lifecycle.updated_at) }, events, ownershipHistory, contractNote: text(value.contract_note || value.contractNote) }
}

export function lifecycleStateLabel(state: string): string { return ({ legacy: '历史设备', delivered: '已交付', active: '已激活', disabled: '已停用' } as Record<string, string>)[state] ?? state }
