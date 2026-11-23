import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { normalizeOperationsResponse, operationKindLabel, type OperationNotification } from './operations'
import { useModalDialog } from './useModalDialog'

const path = '/api/v1/operator/operations/notifications'
const pageSize = 20
const eventLabels: Record<string, string> = {
  'maintenance.fault': '维护故障', 'print.failed': '打印失败', 'print.observed.failed': '打印失败',
  'printer.warning': '打印机警告', 'printer.error': '打印机故障', 'device.ready': '设备就绪',
  'device.offline': '设备离线', 'device.fault': '设备故障',
}
const notificationLabels: Record<string, string> = { opened: '告警触发', escalated: '告警升级', reminder: '重复提醒' }

export function isAlertBarEvent(type?: string): boolean {
  return Boolean(type && Object.hasOwn(eventLabels, type))
}

type DeviceEvent = {
  id: string; tenant_id: string; tenant_name?: string; device_id: string; device_name: string
  location: string; event_type: string; message: string; created_at: string
}
type Feed = 'alerts' | 'events'

function date(value: string): string {
  return value ? new Date(value).toLocaleString() : '时间未知'
}

export function AlertBar({ client, canRead, isPlatformAdmin, refreshVersion, eventKey, onNavigate }: {
  client: ApiClient; canRead: boolean; isPlatformAdmin: boolean; refreshVersion: number; eventKey?: string
  onNavigate: (path: string) => void
}) {
  const [data, setData] = useState(() => normalizeOperationsResponse(null))
  const [events, setEvents] = useState<{ events: DeviceEvent[]; total: number }>({ events: [], total: 0 })
  const [open, setOpen] = useState(false)
  const [feed, setFeed] = useState<Feed>('alerts')
  const [page, setPage] = useState(1)
  const [loadingAlerts, setLoadingAlerts] = useState(false)
  const [loadingEvents, setLoadingEvents] = useState(false)
  const [alertError, setAlertError] = useState('')
  const [eventError, setEventError] = useState('')
  const [seenEventKey, setSeenEventKey] = useState<string>()
  const [reading, setReading] = useState(false)
  const [alertsRevision, setAlertsRevision] = useState(0)
  const alertModal = useModalDialog(open, () => setOpen(false))
  const alertPage = feed === 'alerts' ? page : 1

  useEffect(() => {
    if (!canRead) return
    let active = true
    setLoadingAlerts(true)
    setAlertError('')
    client.get<unknown>(`${path}?notification_page=${alertPage}&notification_page_size=${pageSize}`).then(response => {
      if (active) setData(normalizeOperationsResponse(response))
    }).catch(cause => {
      if (active) setAlertError(cause instanceof Error ? cause.message : '告警暂不可用')
    }).finally(() => { if (active) setLoadingAlerts(false) })
    return () => { active = false }
  }, [canRead, client, alertPage, refreshVersion, alertsRevision])

  useEffect(() => {
    if (!canRead || !open || feed !== 'events') return
    let active = true
    setLoadingEvents(true)
    setEventError('')
    client.get<{ events: DeviceEvent[]; total: number }>(`${path}?feed=events&notification_page=${page}&notification_page_size=${pageSize}`).then(response => {
      if (active) { setEvents(response); setSeenEventKey(eventKey) }
    }).catch(cause => {
      if (active) setEventError(cause instanceof Error ? cause.message : '设备事件暂不可用')
    }).finally(() => { if (active) setLoadingEvents(false) })
    return () => { active = false }
  }, [canRead, client, open, feed, page, refreshVersion, eventKey])

  async function markRead(notification: OperationNotification) {
    if (notification.read_at || reading) return
    setReading(true)
    setAlertError('')
    try {
      await client.post(`${path}/${encodeURIComponent(notification.id)}/read`, {})
      setAlertsRevision(value => value + 1)
    } catch (cause) {
      setAlertError(cause instanceof Error ? cause.message : '通知状态更新失败')
    } finally {
      setReading(false)
    }
  }

  function devicePath(deviceID: string, tenantID: string) {
    const scope = isPlatformAdmin && tenantID ? `?operator_id=${encodeURIComponent(tenantID)}` : ''
    return `/devices/${encodeURIComponent(deviceID)}${scope}`
  }

  if (!canRead) return null
  const loading = feed === 'alerts' ? loadingAlerts : loadingEvents
  const error = feed === 'alerts' ? alertError : eventError
  const total = feed === 'alerts' ? data.notification_total : events.total
  const pageCount = Math.max(1, Math.ceil(total / pageSize))
  const hasNewEvents = Boolean(eventKey && eventKey !== seenEventKey)
  return <div className="alert-bar">
    <ActionButton ref={alertModal.triggerRef} type="button" className="status-dock-button alert-bar-trigger" aria-haspopup="dialog" aria-expanded={open} onClick={() => {
      setPage(1); setFeed('alerts'); setOpen(true); setAlertsRevision(value => value + 1)
    }}>
      <span className="alert-bar-icon" aria-hidden="true">!</span><span>告警</span>
      {data.unread_notifications > 0 && <span className="alert-bar-count" aria-label={`${data.unread_notifications} 条未读告警`}>{data.unread_notifications > 99 ? '99+' : data.unread_notifications}</span>}
      {hasNewEvents && <span className="alert-bar-event-dot"><span className="sr-only">有新的设备事件</span></span>}
    </ActionButton>
    <span className="sr-only" role="status">{[data.unread_notifications > 0 && `${data.unread_notifications} 条未读告警`,
      hasNewEvents && '有新的设备事件'].filter(Boolean).join('，')}</span>
    {open && <div className="dialog-backdrop" onMouseDown={event => { if (event.target === event.currentTarget) setOpen(false) }}>
      <dialog ref={alertModal.dialogRef} className="inline-dialog alert-dialog" aria-labelledby="alert-dialog-title" aria-busy={loading}>
        <div className="dialog-heading"><h2 id="alert-dialog-title">{isPlatformAdmin ? '全平台告警与事件' : '告警与事件'}</h2>
          <ActionButton type="button" className="text-button" autoFocus onClick={() => setOpen(false)} aria-label="关闭告警通知">×</ActionButton></div>
        <div className="workspace-tabs" aria-label="通知类型">
          {(['alerts', 'events'] as const).map(value => <ActionButton key={value} type="button" aria-pressed={feed === value}
            className={feed === value ? 'active' : ''} onClick={() => { if (feed !== value) { setFeed(value); setPage(1) } }}>
            {value === 'alerts' ? '设备告警' : '设备事件'}
          </ActionButton>)}
        </div>
        {error && <p className="inline-error" role="alert">{error}</p>}
        {loading ? <p role="status">正在加载…</p> : !error && total === 0 ? <p className="empty-state">{feed === 'alerts' ? '暂无告警。' : '暂无设备事件。'}</p> : null}
        {!loading && !error && <div className="alert-list">
          {feed === 'alerts' ? data.notifications.map(notification => {
            const alert = notification.alert
            const href = isPlatformAdmin && alert.device_id
              ? devicePath(alert.device_id, notification.tenant_id)
              : `/operations?location_id=${encodeURIComponent(alert.location_id)}`
            const details = [isPlatformAdmin && (notification.tenant_name || notification.tenant_id), alert.location_name,
              operationKindLabel(alert.kind), notificationLabels[notification.kind] ?? notification.kind, date(notification.created_at)].filter(Boolean)
            return <article className={`alert-item${notification.read_at ? ' is-read' : ''}`} key={notification.id}>
              <div><strong>{alert.device_name || alert.device_id || '设备告警'}</strong><span>{details.join(' · ')}</span>{alert.reason && <span>{alert.reason}</span>}</div>
              <div className="detail-actions">
                {(!isPlatformAdmin || alert.device_id) && <a className="text-button" href={href} onClick={event => {
                  if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
                  event.preventDefault(); setOpen(false); onNavigate(href)
                }}>{isPlatformAdmin ? '查看设备' : '查看运维'}</a>}
                {notification.read_at ? <span className="order-status">已读</span> : <ActionButton type="button" className="secondary-button" disabled={reading}
                  onClick={() => void markRead(notification)}>标记已读</ActionButton>}
              </div>
            </article>
          }) : events.events.map(item => {
            const title = eventLabels[item.event_type] ?? item.event_type
            const href = devicePath(item.device_id, item.tenant_id)
            const details = [isPlatformAdmin && (item.tenant_name || item.tenant_id), item.location, title, date(item.created_at)].filter(Boolean)
            return <article className="alert-item" key={item.id}>
              <div><strong>{item.device_name || item.device_id}</strong><span>{details.join(' · ')}</span>{item.message !== item.event_type && <span>{item.message}</span>}</div>
              <a className="text-button" href={href} onClick={event => {
                if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
                event.preventDefault(); setOpen(false); onNavigate(href)
              }}>查看设备</a>
            </article>
          })}
        </div>}
        {pageCount > 1 && <nav className="alert-pagination" aria-label="通知分页">
          <ActionButton type="button" className="secondary-button" disabled={loading || page <= 1} onClick={() => setPage(value => value - 1)}>上一页</ActionButton>
          <span>第 {page} / {pageCount} 页 · 共 {total} 条</span>
          <ActionButton type="button" className="secondary-button" disabled={loading || page >= pageCount} onClick={() => setPage(value => value + 1)}>下一页</ActionButton>
        </nav>}
      </dialog>
    </div>}
  </div>
}
