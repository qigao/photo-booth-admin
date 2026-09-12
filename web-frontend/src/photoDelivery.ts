export type PhotoDeliveryClaim = { id: string; expiresAt: string; createdAt: string }
export type PhotoRetentionStatus = 'eligible' | 'held' | 'pending' | 'retained' | 'deleted' | 'unknown'
export type PhotoDeliveryCollection = {
  orderId: string; orderStatus: string; collectionState: 'available' | 'unavailable' | 'unknown'; source: 'device' | 'simulation' | 'unknown'; retentionStatus: PhotoRetentionStatus; retentionDueAt: string; retentionHeld: boolean; retentionHoldReason: string; deviceId: string; stationName: string; stationSerial: string; location: string; createdAt: string; updatedAt: string; photoCount: number; availablePhotos: number; claim: PhotoDeliveryClaim | null
}
export type PhotoDeliveryResponse = { collections: PhotoDeliveryCollection[]; total: number; page: number; pageSize: number; contractNote: string }
export type PhotoRetentionPolicy = { operatorId: string; revision: number; claimTtlSeconds: number; signedTtlSeconds: number; retentionDays: number | null; updatedBy: string }

function record(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null }
function string(value: unknown): string { return typeof value === 'string' ? value.trim() : '' }
function nonNegative(value: unknown): number { return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : 0 }
function normalizeClaim(value: unknown): PhotoDeliveryClaim | null { if (!record(value)) return null; const id = string(value.id); if (!id) return null; return { id, expiresAt: string(value.expires_at || value.expiresAt), createdAt: string(value.created_at || value.createdAt) } }
function normalizeRetentionStatus(value: unknown): PhotoRetentionStatus { const status = string(value); return ['eligible', 'held', 'pending', 'retained', 'deleted'].includes(status) ? status as PhotoRetentionStatus : 'unknown' }

function normalizeCollection(value: unknown): PhotoDeliveryCollection | null {
  if (!record(value)) return null
  const orderId = string(value.order_id || value.orderId); if (!orderId) return null
  const station = record(value.station) ? value.station : {}
  const rawState = string(value.collection_state || value.collectionState)
  const collectionState: PhotoDeliveryCollection['collectionState'] = rawState === 'available' || rawState === 'unavailable' ? rawState : 'unknown'
  const rawSource = string(value.source); const source: PhotoDeliveryCollection['source'] = rawSource === 'device' || rawSource === 'simulation' ? rawSource : 'unknown'
  return { orderId, orderStatus: string(value.order_status || value.orderStatus), collectionState, source, retentionStatus: normalizeRetentionStatus(value.retention_status || value.retentionStatus), retentionDueAt: string(value.retention_due_at || value.retentionDueAt), retentionHeld: value.retention_held === true || value.retentionHeld === true, retentionHoldReason: string(value.retention_hold_reason || value.retentionHoldReason), deviceId: string(value.device_id || value.deviceId), stationName: string(station.name), stationSerial: string(station.serial), location: string(station.location), createdAt: string(value.created_at || value.createdAt), updatedAt: string(value.updated_at || value.updatedAt), photoCount: nonNegative(value.photo_count || value.photoCount), availablePhotos: nonNegative(value.available_photos || value.availablePhotos), claim: normalizeClaim(value.claim) }
}

export function normalizePhotoRetentionPolicy(payload: unknown): PhotoRetentionPolicy {
  const value = record(payload) && record(payload.policy) ? payload.policy : record(payload) ? payload : {}
  return { operatorId: string(value.operator_id || value.tenant_id || value.operatorId || value.tenantId), revision: nonNegative(value.revision), claimTtlSeconds: nonNegative(value.claim_ttl_seconds || value.claimTtlSeconds) || 86400, signedTtlSeconds: nonNegative(value.signed_ttl_seconds || value.signedTtlSeconds) || 60, retentionDays: value.retention_days === null || value.retentionDays === null ? null : nonNegative(value.retention_days || value.retentionDays) || null, updatedBy: string(value.updated_by || value.updatedBy) }
}
export function normalizePhotoDeliveryResponse(payload: unknown): PhotoDeliveryResponse { if (!record(payload)) return { collections: [], total: 0, page: 1, pageSize: 50, contractNote: '' }; const collections = Array.isArray(payload.collections) ? payload.collections.flatMap(value => { const item = normalizeCollection(value); return item ? [item] : [] }) : []; return { collections, total: typeof payload.total === 'number' && payload.total >= 0 ? payload.total : collections.length, page: typeof payload.page === 'number' && payload.page > 0 ? payload.page : 1, pageSize: typeof payload.page_size === 'number' && payload.page_size > 0 ? payload.page_size : 50, contractNote: string(payload.contract_note || payload.contractNote) } }
export function photoDeliveryStateLabel(state: string): string { if (state === 'available') return '可发放访问码'; if (state === 'unavailable') return '订单暂不可用'; return '状态未知' }
export function photoRetentionStateLabel(state: string): string { if (state === 'eligible') return '已到期，可清理'; if (state === 'held') return '人工挂起'; if (state === 'pending') return '清理中，可重试'; if (state === 'retained') return '保留中'; if (state === 'deleted') return '已清理'; return '状态未知' }
