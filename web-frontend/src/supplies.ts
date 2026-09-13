export type SupplyProfile = {
  id: string
  operator_id: string
  model: string
  source: 'device' | 'simulation'
  paper_capacity: number
  ribbon_capacity: number
  paper_per_copy: number
  ribbon_per_copy: number
  low_threshold_percent: number
  revision: number
}

export type SupplyInventory = {
  id: string
  operator_id: string
  location_id: string
  model: string
  source: 'device' | 'simulation'
  paper: number
  ribbon: number
  revision: number
  reason: string
  updated_at: string
}

export type SupplyDevice = {
  operator_id: string
  device_id: string
  device_name: string
  device_serial: string
  location_id: string
  location_name: string
  model: string
  source: 'device' | 'simulation'
  profile: SupplyProfile | null
  load_id: string
  load_revision: number
  paper_remaining: number | null
  ribbon_remaining: number | null
  available_copies: number | null
  availableCopies: number | null
  observed_at: string | null
  provenance: string
  confidence: string
  low: boolean
}

export type SupplyHistory = {
  id: string
  operator_id: string
  location_id: string
  device_id: string
  model: string
  source: 'device' | 'simulation'
  action: string
  actor_id: string
  reason: string
  before: unknown
  after: unknown
  created_at: string
}

export type SupplyPageMeta = { total: number; page: number; page_size: number; pages: number }
export type SupplySummary = { total: number; low: number; uncertain: number; unknown: number }

export type SuppliesResponse = {
  source: 'device' | 'simulation'
  locations: Array<{ id: string; name: string }>
  devices: SupplyDevice[]
  inventory: SupplyInventory[]
  profiles: SupplyProfile[]
  history: SupplyHistory[]
  models: string[]
  summary: SupplySummary
  workspace: Record<'devices' | 'stock' | 'history' | 'models', SupplyPageMeta>
  view: 'devices' | 'stock' | 'history' | 'models'
  page: number
  page_size: number
  contractNote: string
}

function record(value: unknown): value is Record<string, unknown> { return typeof value === 'object' && value !== null }
function text(value: unknown): string { return typeof value === 'string' ? value.trim() : '' }
function whole(value: unknown): number { return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? Math.floor(value) : 0 }
function nullableWhole(value: unknown): number | null { return value === null || value === undefined ? null : whole(value) }
function source(value: unknown): 'device' | 'simulation' { return value === 'simulation' ? 'simulation' : 'device' }

function normalizeProfile(value: unknown): SupplyProfile | null {
  if (!record(value) || !text(value.model)) return null
  return { id: text(value.id), operator_id: text(value.operator_id || value.tenant_id), model: text(value.model), source: source(value.source), paper_capacity: whole(value.paper_capacity), ribbon_capacity: whole(value.ribbon_capacity), paper_per_copy: whole(value.paper_per_copy), ribbon_per_copy: whole(value.ribbon_per_copy), low_threshold_percent: whole(value.low_threshold_percent), revision: whole(value.revision) }
}

function normalizeInventory(value: unknown): SupplyInventory | null {
  if (!record(value) || !text(value.location_id) || !text(value.model)) return null
  return { id: text(value.id), operator_id: text(value.operator_id || value.tenant_id), location_id: text(value.location_id), model: text(value.model), source: source(value.source), paper: whole(value.paper), ribbon: whole(value.ribbon), revision: whole(value.revision), reason: text(value.reason), updated_at: text(value.updated_at) }
}

function normalizeDevice(value: unknown): SupplyDevice | null {
  if (!record(value) || !text(value.device_id)) return null
  const availableCopies = nullableWhole(value.available_copies ?? value.availableCopies)
  return { operator_id: text(value.operator_id || value.tenant_id), device_id: text(value.device_id), device_name: text(value.device_name), device_serial: text(value.device_serial), location_id: text(value.location_id), location_name: text(value.location_name), model: text(value.model), source: source(value.source), profile: normalizeProfile(value.profile), load_id: text(value.load_id), load_revision: whole(value.load_revision), paper_remaining: nullableWhole(value.paper_remaining), ribbon_remaining: nullableWhole(value.ribbon_remaining), available_copies: availableCopies, availableCopies, observed_at: text(value.observed_at) || null, provenance: text(value.provenance) || 'unknown', confidence: text(value.confidence) || 'unknown', low: value.low === true }
}

function normalizeHistory(value: unknown): SupplyHistory | null {
  if (!record(value) || !text(value.id) || !text(value.model)) return null
  return { id: text(value.id), operator_id: text(value.operator_id || value.tenant_id), location_id: text(value.location_id), device_id: text(value.device_id), model: text(value.model), source: source(value.source), action: text(value.action), actor_id: text(value.actor_id), reason: text(value.reason), before: value.before, after: value.after, created_at: text(value.created_at) }
}

export function normalizeSuppliesResponse(payload: unknown): SuppliesResponse {
  const emptyMeta = (page = 1, pageSize = 25): SupplyPageMeta => ({ total: 0, page, page_size: pageSize, pages: 0 })
  const empty = { source: 'device' as const, locations: [], devices: [], inventory: [], profiles: [], history: [], models: [], summary: { total: 0, low: 0, uncertain: 0, unknown: 0 }, workspace: { devices: emptyMeta(), stock: emptyMeta(), history: emptyMeta(), models: emptyMeta() }, view: 'devices' as const, page: 1, page_size: 25, contractNote: '' }
  if (!record(payload)) return empty
  const locations = Array.isArray(payload.locations) ? payload.locations.flatMap(value => record(value) && text(value.id) ? [{ id: text(value.id), name: text(value.name) || text(value.id) }] : []) : []
  const devices = Array.isArray(payload.devices) ? payload.devices.flatMap(value => { const item = normalizeDevice(value); return item ? [item] : [] }) : []
  const inventory = Array.isArray(payload.inventory) ? payload.inventory.flatMap(value => { const item = normalizeInventory(value); return item ? [item] : [] }) : []
  const profiles = Array.isArray(payload.profiles) ? payload.profiles.flatMap(value => { const item = normalizeProfile(value); return item ? [item] : [] }) : []
  const history = Array.isArray(payload.history) ? payload.history.flatMap(value => { const item = normalizeHistory(value); return item ? [item] : [] }) : []
  const page = whole(payload.page) || 1
  const pageSize = whole(payload.page_size) || 25
  const readMeta = (key: string): SupplyPageMeta => {
    const value = record(payload.workspace) && record(payload.workspace[key]) ? payload.workspace[key] : null
    return { total: whole(value?.total), page: whole(value?.page) || page, page_size: whole(value?.page_size) || pageSize, pages: whole(value?.pages) }
  }
  const summaryValue = record(payload.summary) ? payload.summary : {}
  const view = payload.view === 'stock' || payload.view === 'history' || payload.view === 'models' ? payload.view : 'devices'
  const models = Array.isArray(payload.models) ? payload.models.flatMap(value => typeof value === 'string' && value.trim() ? [value.trim()] : []) : []
  return { source: source(payload.source), locations, devices, inventory, profiles, history, models, summary: { total: whole(summaryValue.total), low: whole(summaryValue.low), uncertain: whole(summaryValue.uncertain), unknown: whole(summaryValue.unknown) }, workspace: { devices: readMeta('devices'), stock: readMeta('stock'), history: readMeta('history'), models: readMeta('models') }, view, page, page_size: pageSize, contractNote: text(payload.contract_note || payload.contractNote) }
}

export function suppliesConfidenceLabel(value: string): string {
  return ({ counted: '已计数', uncertain: '需要复核', unknown: '未知', manual: '人工记录' } as Record<string, string>)[value] ?? value
}

export function suppliesStatusLabel(device: SupplyDevice): string {
  if (device.confidence === 'uncertain') return '需要复核'
  if (device.low) return '库存偏低'
  if (device.available_copies === null || device.confidence === 'unknown') return '未知'
  return '阈值内'
}
