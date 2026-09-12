export type ServiceWarranty = {
  id: string
  source: string
  start_date: string
  end_date: string
  contact_name: string
  contact_email: string
  contact_phone: string
  notes: string
  revision: number
  reason: string
  created_at: string
}

export type ServiceDevice = {
  device_id: string
  device_name: string
  device_serial: string
  location_id: string
  location_name: string
  model: string
  source: string
  current: boolean
  custody_id: string
  warranty: ServiceWarranty | null
  warranty_status: 'unknown' | 'upcoming' | 'active' | 'expired' | string
  ticket_links: ServiceTicketLink[]
  ticket_candidates: ServiceTicket[]
}

export type ServiceTicket = { id: string; title: string; status: string }
export type ServiceTicketLink = { id: string; ticket_id: string; title: string; status: string; target_kind: string; target_id: string; revision: number; created_at: string }

export type ServiceRequest = {
  id: string
  location_id: string
  device_id?: string
  custody_id: string
  model: string
  source: string
  paper: number
  ribbon: number
  reason: string
  status: 'submitted' | 'confirmed' | 'shipped' | 'received' | 'rejected' | 'cancelled' | string
  revision: number
  created_at: string
  updated_at: string
  history: Array<{ action: string; status: string; reason: string; reference?: string; created_at: string }>
  ticket_links: ServiceTicketLink[]
  ticket_candidates: ServiceTicket[]
}

export type ServiceTicketTarget = { kind: 'device' | 'request'; id: string; source: string; revision: number; custody_id?: string }

export type ServiceLocation = { id: string; name: string }
export type ServiceResponse = { source: string; locations: ServiceLocation[]; devices: ServiceDevice[]; device_total: number; requests: ServiceRequest[]; total: number; warranty_history: ServiceWarranty[] }

export function isServiceHelpPath(path: string): boolean {
  return path.split('?')[0] === '/service/help'
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function text(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function normalizeWarranty(value: unknown): ServiceWarranty | null {
  if (!isRecord(value) || typeof value.id !== 'string' || !value.id.trim()) return null
  return { id: value.id, source: text(value.source), start_date: text(value.start_date), end_date: text(value.end_date), contact_name: text(value.contact_name), contact_email: text(value.contact_email), contact_phone: text(value.contact_phone), notes: text(value.notes), revision: typeof value.revision === 'number' ? value.revision : 0, reason: text(value.reason), created_at: text(value.created_at) }
}

function normalizeDevices(value: unknown): ServiceDevice[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => {
    if (!isRecord(item) || typeof item.device_id !== 'string' || !item.device_id.trim()) return []
    return [{ device_id: item.device_id, device_name: text(item.device_name), device_serial: text(item.device_serial), location_id: text(item.location_id), location_name: text(item.location_name), model: text(item.model), source: text(item.source), current: item.current === true, custody_id: text(item.custody_id), warranty: normalizeWarranty(item.warranty), warranty_status: text(item.warranty_status) || 'unknown', ticket_links: normalizeTicketLinks(item.ticket_links), ticket_candidates: normalizeTicketCandidates(item.ticket_candidates) }]
  })
}

function normalizeTicketCandidates(value: unknown): ServiceTicket[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => isRecord(item) && typeof item.id === 'string' && typeof item.title === 'string' ? [{ id: item.id, title: item.title, status: text(item.status) }] : [])
}

function normalizeTicketLinks(value: unknown): ServiceTicketLink[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => isRecord(item) && typeof item.id === 'string' && typeof item.ticket_id === 'string' ? [{ id: item.id, ticket_id: item.ticket_id, title: text(item.title), status: text(item.status), target_kind: text(item.target_kind), target_id: text(item.target_id), revision: typeof item.revision === 'number' ? item.revision : 0, created_at: text(item.created_at) }] : [])
}

function normalizeRequests(value: unknown): ServiceRequest[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => {
    if (!isRecord(item) || typeof item.id !== 'string' || !item.id.trim() || typeof item.status !== 'string') return []
    const history = Array.isArray(item.history) ? item.history.flatMap(event => isRecord(event) && typeof event.action === 'string' && typeof event.status === 'string' ? [{ action: event.action, status: event.status, reason: text(event.reason), ...(typeof event.reference === 'string' ? { reference: event.reference } : {}), created_at: text(event.created_at) }] : []) : []
    return [{ id: item.id, location_id: text(item.location_id), ...(typeof item.device_id === 'string' ? { device_id: item.device_id } : {}), custody_id: text(item.custody_id), model: text(item.model), source: text(item.source), paper: typeof item.paper === 'number' ? item.paper : 0, ribbon: typeof item.ribbon === 'number' ? item.ribbon : 0, reason: text(item.reason), status: item.status, revision: typeof item.revision === 'number' ? item.revision : 0, created_at: text(item.created_at), updated_at: text(item.updated_at), history, ticket_links: normalizeTicketLinks(item.ticket_links), ticket_candidates: normalizeTicketCandidates(item.ticket_candidates) }]
  })
}

export function normalizeServiceResponse(payload: unknown): ServiceResponse {
  if (!isRecord(payload)) return { source: 'device', locations: [], devices: [], device_total: 0, requests: [], total: 0, warranty_history: [] }
  const locations = Array.isArray(payload.locations) ? payload.locations.flatMap(item => isRecord(item) && typeof item.id === 'string' && typeof item.name === 'string' ? [{ id: item.id, name: item.name }] : []) : []
  const devices = normalizeDevices(payload.devices)
  const requests = normalizeRequests(payload.requests)
  const warrantyHistory = Array.isArray(payload.warranty_history) ? payload.warranty_history.flatMap(item => { const warranty = normalizeWarranty(item); return warranty ? [warranty] : [] }) : []
  return { source: text(payload.source) || 'device', locations, devices, device_total: typeof payload.device_total === 'number' ? payload.device_total : devices.length, requests, total: typeof payload.total === 'number' ? payload.total : requests.length, warranty_history: warrantyHistory }
}

export function createServiceTicketLinkPayload(target: ServiceTicketTarget, ticketId: string, reason: string): Record<string, string | number> {
  return {
    [`${target.kind}_id`]: target.id,
    ticket_id: ticketId.trim(),
    source: target.source,
    expected_revision: target.revision,
    reason: reason.trim(),
    ...(target.custody_id ? { expected_custody_id: target.custody_id } : {}),
  }
}

export function serviceTicketHref(ticketId: string): string {
  return `/operations?ticket=${encodeURIComponent(ticketId.trim())}`
}

export function serviceWarrantyLabel(status: string): string {
  return ({ unknown: '未记录', upcoming: '即将生效', active: '保障中', expired: '已过期' } as Record<string, string>)[status] ?? status
}

export function serviceRequestStatusLabel(status: string): string {
  return ({ submitted: '已提交', confirmed: '已确认', shipped: '已发货', received: '已收货', rejected: '已拒绝', cancelled: '已取消' } as Record<string, string>)[status] ?? status
}
