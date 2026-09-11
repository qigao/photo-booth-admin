export type AuditLog = {
  id: string
  actorId: string
  actorLabel: string
  action: string
  target: string
  outcome: string
  createdAt: string
}

export type AuditResponse = { logs: AuditLog[]; total: number; page: number; pageSize: number }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function stringField(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

export function normalizeAuditResponse(payload: unknown): AuditResponse {
  if (!isRecord(payload)) return { logs: [], total: 0, page: 1, pageSize: 20 }
  const logs = Array.isArray(payload.logs) ? payload.logs.flatMap(value => {
    if (!isRecord(value)) return []
    const id = stringField(value.id)
    if (!id) return []
    return [{
      id,
      actorId: stringField(value.user_id || value.actor_id),
      actorLabel: stringField(value.user_email || value.user_id || value.actor_id) || 'Unknown actor',
      action: stringField(value.action) || 'unknown',
      target: stringField(value.resource || value.target) || '—',
      outcome: stringField(value.status || value.outcome) || 'unknown',
      createdAt: stringField(value.created_at || value.createdAt),
    }]
  }) : []
  return {
    logs,
    total: typeof payload.total === 'number' && payload.total >= 0 ? payload.total : logs.length,
    page: typeof payload.page === 'number' && payload.page > 0 ? payload.page : 1,
    pageSize: typeof payload.page_size === 'number' && payload.page_size > 0 ? payload.page_size : 20,
  }
}
