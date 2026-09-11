export type AnalyticsPoint = { name: string; value: number }
export type UploadTrend = { month: string; count: number }
export type RecentActivity = { action: string; status: string; created_at: string }
export type AnalyticsReport = { trends: UploadTrend[]; formats: AnalyticsPoint[]; income: AnalyticsPoint[]; recentActivity: RecentActivity[] }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function points(value: unknown): AnalyticsPoint[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => {
    if (!isRecord(item) || typeof item.name !== 'string' || !item.name.trim() || typeof item.value !== 'number' || !Number.isFinite(item.value) || item.value < 0) return []
    return [{ name: item.name.trim(), value: item.value }]
  })
}

export function normalizeAnalyticsResponse(payload: unknown): AnalyticsReport {
  if (!isRecord(payload)) return { trends: [], formats: [], income: [], recentActivity: [] }
  const trends = Array.isArray(payload.trends) ? payload.trends.flatMap(item => {
    if (!isRecord(item) || typeof item.month !== 'string' || !item.month.trim() || typeof item.count !== 'number' || !Number.isFinite(item.count) || item.count < 0) return []
    return [{ month: item.month.trim(), count: item.count }]
  }) : []
  const recentActivity = Array.isArray(payload.recent_activity) ? payload.recent_activity.flatMap(item => {
    if (!isRecord(item) || typeof item.action !== 'string' || !item.action.trim() || typeof item.status !== 'string' || !item.status.trim()) return []
    return [{ action: item.action.trim(), status: item.status.trim(), created_at: typeof item.created_at === 'string' ? item.created_at : '' }]
  }) : []
  return { trends, formats: points(payload.formats), income: points(payload.income_distribution), recentActivity }
}
