export type DealerOverviewPeriod = 'day' | 'week' | 'month'
export type DealerOverviewSource = 'channel' | 'simulation' | 'unknown'

export type DealerOverviewFinancial = {
  grossMinor: number
  refundMinor: number
  netMinor: number
  paidOrders: number
  refundedOrders: number
  averageOrderMinor: number | null
  refundRate: number | null
  earningDevices: number
  revenuePerEarningDeviceMinor: number | null
}

export type DealerOverviewDevices = {
  online: number
  offline: number
  blocked: number
  unknown: number
  total: number
  serviceable: number
  known: number
  serviceableRate: number | null
}

export type DealerOverview = {
  updatedAt: string
  period: DealerOverviewPeriod
  currency: 'CNY' | 'USD' | 'EUR'
  source: DealerOverviewSource
  from: string
  to: string
  finance: DealerOverviewFinancial
  devices: DealerOverviewDevices
  trend: Array<{ label: string; grossMinor: number; refundMinor: number }>
  comparisonLevel: 'operator' | 'device'
  comparisons: Array<DealerOverviewFinancial & DealerOverviewDevices & { id: string; name: string }>
  locations: Array<DealerOverviewFinancial & DealerOverviewDevices & { locationId: string; name: string }>
}

export function createDealerOverviewQuery(input: { period: DealerOverviewPeriod; currency: DealerOverview['currency']; operatorId?: string; locationId?: string; deviceId?: string; source?: 'channel' | 'simulation' | '' }): string {
  const query = new URLSearchParams({ period: input.period, currency: input.currency })
  if (input.operatorId?.trim()) query.set('operator_id', input.operatorId.trim())
  if (input.locationId?.trim()) query.set('location_id', input.locationId.trim())
  if (input.deviceId?.trim()) query.set('device_id', input.deviceId.trim())
  if (input.source) query.set('source', input.source)
  return query.toString()
}

export function platformAnalyticsPath(operatorId: string, deviceId = ''): string {
  const query = new URLSearchParams()
  if (operatorId) query.set('operator_id', operatorId)
  if (deviceId) query.set('device_id', deviceId)
  return query.size > 0 ? `/analytics?${query}` : '/analytics'
}

export type DealerOverviewDetailTarget = 'orders' | 'settlements' | 'operations'

export function createDealerOverviewDetailQuery(overview: Pick<DealerOverview, 'from' | 'to' | 'currency' | 'source'>, target: DealerOverviewDetailTarget, input: { operatorId?: string; locationId?: string } = {}): string {
  const query = new URLSearchParams()
  const set = (key: string, value: string | undefined) => { if (value?.trim()) query.set(key, value.trim()) }
  if (target === 'orders') {
    set('tenant_id', input.operatorId)
    set('location_id', input.locationId)
    set('start_at', overview.from)
    set('end_at', overview.to)
    set('currency', overview.currency)
    if (overview.source !== 'unknown') set('source', overview.source)
  } else {
    set('operator_id', input.operatorId)
    set('location_id', input.locationId)
    if (target === 'settlements') {
      set('start_at', overview.from)
      set('end_at', overview.to)
      set('currency', overview.currency)
      if (overview.source !== 'unknown') set('source', overview.source)
    }
  }
  return query.toString()
}

const emptyFinancial = (): DealerOverviewFinancial => ({
  grossMinor: 0, refundMinor: 0, netMinor: 0, paidOrders: 0, refundedOrders: 0,
  averageOrderMinor: null, refundRate: null, earningDevices: 0, revenuePerEarningDeviceMinor: null,
})

const emptyDevices = (): DealerOverviewDevices => ({
  online: 0, offline: 0, blocked: 0, unknown: 0, total: 0, serviceable: 0, known: 0, serviceableRate: null,
})

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function integer(value: unknown, fallback = 0, minimum = 0): number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= minimum ? value : fallback
}

function optionalInteger(value: unknown): number | null {
  return typeof value === 'number' && Number.isSafeInteger(value) ? value : null
}

function ratio(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null
}

function devices(value: unknown): DealerOverviewDevices {
  if (!isRecord(value)) return emptyDevices()
  return {
    online: integer(value.online), offline: integer(value.offline), blocked: integer(value.blocked),
    unknown: integer(value.unknown), total: integer(value.total), serviceable: integer(value.serviceable),
    known: integer(value.known), serviceableRate: ratio(value.serviceable_rate),
  }
}

function financial(value: unknown): DealerOverviewFinancial {
  if (!isRecord(value)) return emptyFinancial()
  return {
    grossMinor: integer(value.gross_minor),
    refundMinor: integer(value.refund_minor),
    netMinor: typeof value.net_minor === 'number' && Number.isSafeInteger(value.net_minor) ? value.net_minor : 0,
    paidOrders: integer(value.paid_orders),
    refundedOrders: integer(value.refunded_orders),
    averageOrderMinor: optionalInteger(value.average_order_minor),
    refundRate: ratio(value.refund_rate),
    earningDevices: integer(value.earning_devices),
    revenuePerEarningDeviceMinor: optionalInteger(value.revenue_per_earning_device_minor),
  }
}

export function normalizeDealerOverview(payload: unknown): DealerOverview {
  const fallback: DealerOverview = {
    updatedAt: '', period: 'day', currency: 'CNY', source: 'unknown', from: '', to: '',
    finance: emptyFinancial(), devices: emptyDevices(), trend: [], comparisonLevel: 'device', comparisons: [], locations: [],
  }
  if (!isRecord(payload)) return fallback
  const period = payload.period === 'week' || payload.period === 'month' ? payload.period : 'day'
  const currency = payload.currency === 'USD' || payload.currency === 'EUR' ? payload.currency : 'CNY'
  const source = payload.source === 'channel' || payload.source === 'simulation' ? payload.source : 'unknown'
  const trend = Array.isArray(payload.trend) ? payload.trend.flatMap(value => {
    if (!isRecord(value) || typeof value.label !== 'string' || !value.label.trim()) return []
    return [{ label: value.label, grossMinor: integer(value.gross_minor), refundMinor: integer(value.refund_minor) }]
  }) : []
  const locations = Array.isArray(payload.locations) ? payload.locations.flatMap(value => {
    if (!isRecord(value) || typeof value.location_id !== 'string' || !value.location_id.trim()) return []
    return [{ locationId: value.location_id, name: typeof value.name === 'string' && value.name.trim() ? value.name : value.location_id, ...financial(value), ...devices(value) }]
  }) : []
  const comparisonLevel = payload.comparison_level === 'operator' ? 'operator' : 'device'
  const comparisons = Array.isArray(payload.comparisons) ? payload.comparisons.flatMap(value => {
    if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim()) return []
    return [{ id: value.id.trim(), name: typeof value.name === 'string' && value.name.trim() ? value.name.trim() : value.id.trim(), ...financial(value), ...devices(value) }]
  }) : []
  return {
    updatedAt: typeof payload.updated_at === 'string' ? payload.updated_at : '',
    period, currency, source,
    from: typeof payload.from === 'string' ? payload.from : '',
    to: typeof payload.to === 'string' ? payload.to : '',
    finance: financial(payload.finance),
    devices: devices(payload.devices),
    trend, comparisonLevel, comparisons, locations,
  }
}

export function hasTrendActivity(overview: Pick<DealerOverview, 'trend'>): boolean {
  return overview.trend.some(point => point.grossMinor !== 0 || point.refundMinor !== 0)
}

export function dealerOverviewPeriodLabel(period: DealerOverviewPeriod): string {
  return ({ day: '今日', week: '本周', month: '本月' } as const)[period]
}

export function dealerOverviewTrendDescription(period: DealerOverviewPeriod): string {
  return ({
    day: '今天按 4 小时时段比较确认收入与退款，共 6 组。',
    week: '本周按天比较确认收入与退款，共 7 组。',
    month: '本月按月内每 7 天区间汇总确认收入与退款，最后一组可能不足 7 天。',
  } as const)[period]
}

export function dealerOverviewSourceLabel(source: DealerOverviewSource): string {
  return ({ channel: '渠道确认', simulation: '后端模拟', unknown: '来源未知' } as const)[source]
}

export function dealerOverviewUpdatedAtLabel(value: string): string {
  const timestamp = Date.parse(value)
  if (!Number.isFinite(timestamp)) return '更新时间未知'
  return `${new Intl.DateTimeFormat('zh-CN', {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit',
    timeZone: 'Asia/Shanghai',
  }).format(new Date(timestamp))}（上海时间）`
}
