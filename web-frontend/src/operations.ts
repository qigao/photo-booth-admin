import type { Station } from './stations'

export type OperationAlert = {
  id: string
  location_id: string
  location_name: string
  device_id: string
  device_name: string
  kind: string
  source: string
  status: 'open' | 'acknowledged' | 'resolved' | string
  reason?: string
  acknowledged_by?: string
  silence_until?: string
  created_at: string
  updated_at: string
}

export type OperationTicket = {
  id: string
  location_id: string
  location_name: string
  device_id: string
  device_name: string
  source: string
  title: string
  description: string
  alert_id?: string
  status: 'open' | 'assigned' | 'in_progress' | 'resolved' | 'closed' | string
  assignee_id?: string
  created_at: string
  updated_at: string
}

export type OperationTicketEvent = { id: string; actor_id: string; action: string; reason?: string; created_at: string }
export type OperationAttachment = { id: string; name: string; mime: string; size: number; created_at: string }
export type OperationNotification = { id: string; tenant_id: string; tenant_name: string; location_id: string; alert_id: string; kind: 'opened' | 'escalated' | 'reminder' | string; created_at: string; read_at?: string; alert: OperationAlert }

export type OperationAssignee = { id: string; username: string; role: string }
export type OperationSetting = { operator_id: string; location_id: string; delay_seconds: number; recovery_seconds: number; escalation_seconds: number; reminder_seconds: number }

export type OperationsResponse = {
  alerts: OperationAlert[]
  tickets: OperationTicket[]
  stations: Station[]
  assignees: OperationAssignee[]
  settings: OperationSetting[]
  notifications: OperationNotification[]
  unread_notifications: number
  notification_page: number
  notification_page_size: number
  notification_total: number
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function text(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function normalizeAlerts(value: unknown): OperationAlert[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => {
    if (!isRecord(item) || typeof item.id !== 'string' || !item.id.trim() || typeof item.status !== 'string') return []
    return [{
      id: item.id.trim(), location_id: text(item.location_id), location_name: text(item.location_name), device_id: text(item.device_id), device_name: text(item.device_name),
      kind: text(item.kind), source: text(item.source), status: item.status, ...(typeof item.reason === 'string' ? { reason: item.reason } : {}),
      ...(typeof item.acknowledged_by === 'string' ? { acknowledged_by: item.acknowledged_by } : {}), ...(typeof item.silence_until === 'string' ? { silence_until: item.silence_until } : {}),
      created_at: text(item.created_at), updated_at: text(item.updated_at),
    }]
  })
}

function normalizeTickets(value: unknown): OperationTicket[] {
  if (!Array.isArray(value)) return []
  return value.flatMap(item => {
    if (!isRecord(item) || typeof item.id !== 'string' || !item.id.trim() || typeof item.status !== 'string' || typeof item.title !== 'string') return []
    return [{
      id: item.id.trim(), location_id: text(item.location_id), location_name: text(item.location_name), device_id: text(item.device_id), device_name: text(item.device_name), source: text(item.source),
      title: item.title, description: text(item.description), ...(typeof item.alert_id === 'string' ? { alert_id: item.alert_id } : {}), status: item.status,
      ...(typeof item.assignee_id === 'string' ? { assignee_id: item.assignee_id } : {}), created_at: text(item.created_at), updated_at: text(item.updated_at),
    }]
  })
}

export function normalizeOperationsResponse(payload: unknown): OperationsResponse {
  if (!isRecord(payload)) return { alerts: [], tickets: [], stations: [], assignees: [], settings: [], notifications: [], unread_notifications: 0, notification_page: 1, notification_page_size: 100, notification_total: 0 }
  const stations = Array.isArray(payload.stations) ? payload.stations.flatMap(item => {
    if (!isRecord(item) || typeof item.id !== 'string' || typeof item.name !== 'string') return []
    return [{ id: item.id, name: item.name, serial: text(item.serial), operator_id: text(item.operator_id || item.tenant_id), type: text(item.type), location: text(item.location), status: text(item.status), ...(typeof item.last_seen === 'string' ? { last_seen: item.last_seen } : {}) }]
  }) : []
  const assignees = Array.isArray(payload.assignees) ? payload.assignees.flatMap(item => {
    if (!isRecord(item) || typeof item.id !== 'string' || typeof item.username !== 'string') return []
    return [{ id: item.id, username: item.username, role: text(item.role) }]
  }) : []
  const settings = Array.isArray(payload.settings) ? payload.settings.flatMap(item => {
    if (!isRecord(item) || typeof item.location_id !== 'string' || !item.location_id.trim()) return []
    const integer = (value: unknown, fallback: number) => typeof value === 'number' && Number.isInteger(value) && value >= 0 ? value : fallback
    return [{ operator_id: text(item.operator_id || item.tenant_id), location_id: item.location_id.trim(), delay_seconds: integer(item.delay_seconds, 30), recovery_seconds: integer(item.recovery_seconds, 10), escalation_seconds: integer(item.escalation_seconds, 900), reminder_seconds: integer(item.reminder_seconds, 300) }]
  }) : []
  const notifications = Array.isArray(payload.notifications) ? payload.notifications.flatMap(item => {
    if (!isRecord(item) || typeof item.id !== 'string' || typeof item.alert_id !== 'string' || typeof item.kind !== 'string' || !isRecord(item.alert)) return []
    const alert = normalizeAlerts([item.alert])[0]
    if (!alert) return []
    return [{ id: item.id.trim(), tenant_id: text(item.tenant_id), tenant_name: text(item.tenant_name), location_id: text(item.location_id), alert_id: item.alert_id, kind: item.kind, created_at: text(item.created_at), ...(typeof item.read_at === 'string' ? { read_at: item.read_at } : {}), alert }]
  }) : []
  const unread = typeof payload.unread_notifications === 'number' && Number.isInteger(payload.unread_notifications) && payload.unread_notifications >= 0 ? payload.unread_notifications : 0
  const page = typeof payload.notification_page === 'number' && Number.isInteger(payload.notification_page) && payload.notification_page >= 1 ? payload.notification_page : 1
  const pageSize = typeof payload.notification_page_size === 'number' && Number.isInteger(payload.notification_page_size) && payload.notification_page_size >= 1 ? payload.notification_page_size : 100
  const total = typeof payload.notification_total === 'number' && Number.isInteger(payload.notification_total) && payload.notification_total >= 0 ? payload.notification_total : notifications.length
  return { alerts: normalizeAlerts(payload.alerts), tickets: normalizeTickets(payload.tickets), stations, assignees, settings, notifications, unread_notifications: unread, notification_page: page, notification_page_size: pageSize, notification_total: total }
}

export function operationStatusLabel(status: string): string {
  return ({ open: '待处理', acknowledged: '已确认', assigned: '已指派', in_progress: '处理中', resolved: '已解决', closed: '已关闭' } as Record<string, string>)[status] ?? '未知状态'
}

export function operationSettingsFormKey(locationId: string): string {
  return locationId || 'no-location'
}

export function operationKindLabel(kind: string): string {
  return ({ offline: '设备离线', printer: '打印机', camera: '相机', paper: '纸张', upload: '上传' } as Record<string, string>)[kind] ?? (kind || '未知故障')
}
