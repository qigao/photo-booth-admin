import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { ApiError } from './api'
import { normalizeOperationsResponse, operationKindLabel, type OperationNotification, type OperationsResponse } from './operations'

type AlertBarProps = {
  client: ApiClient
  canRead: boolean
  isPlatformAdmin: boolean
  onNavigate: (path: string) => void
}

const emptyData: OperationsResponse = {
  alerts: [], tickets: [], stations: [], assignees: [], settings: [], notifications: [],
  unread_notifications: 0, notification_page: 1, notification_page_size: 100, notification_total: 0,
}

function date(value: string): string {
  return value ? new Date(value).toLocaleString() : '时间未知'
}

export function AlertBar({ client, canRead, isPlatformAdmin, onNavigate }: AlertBarProps) {
  const [data, setData] = useState<OperationsResponse>(emptyData)
  const [open, setOpen] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')

  const load = () => {
    if (!canRead || isPlatformAdmin) return
    setLoading(true)
    setError('')
    let cancelled = false
    client.get<unknown>('/api/v1/operator/operations?notification_page=1').then(response => {
      if (!cancelled) setData(normalizeOperationsResponse(response))
    }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError ? cause.message : '通知暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }

  useEffect(() => {
    const cancel = load()
    return typeof cancel === 'function' ? cancel : undefined
  }, [canRead, client, isPlatformAdmin])

  const markRead = async (notification: OperationNotification) => {
    if (notification.read_at) return
    setLoading(true)
    setError('')
    try {
      await client.post(`/api/v1/operator/operations/notifications/${encodeURIComponent(notification.id)}/read`, {})
      await load()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '通知状态更新失败，请稍后重试')
      setLoading(false)
    }
  }

  if (!canRead || isPlatformAdmin) return null

  return <div className="alert-bar">
    <button type="button" className="alert-bar-trigger" aria-haspopup="dialog" aria-expanded={open} onClick={() => { setOpen(true); void load() }}>
      <span className="alert-bar-icon" aria-hidden="true">!</span>
      <span>告警提醒</span>
      {data.unread_notifications > 0 && <span className="alert-bar-count" aria-label={`${data.unread_notifications} 条未读通知`}>{data.unread_notifications > 99 ? '99+' : data.unread_notifications}</span>}
    </button>
    {open && <div className="dialog-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget) setOpen(false) }}>
      <dialog className="inline-dialog alert-dialog" open aria-labelledby="alert-dialog-title" onKeyDown={event => { if (event.key === 'Escape') setOpen(false) }}>
        <div className="dialog-heading"><div><p className="eyebrow">ALERTS</p><h2 id="alert-dialog-title">告警提醒</h2></div><button type="button" className="text-button" autoFocus onClick={() => setOpen(false)} aria-label="关闭告警提醒">×</button></div>
        {error && <p className="inline-error" role="alert">{error}</p>}
        {loading && data.notifications.length === 0 ? <p className="empty-state">正在加载通知…</p> : data.notifications.length === 0 ? <p className="empty-state">暂无通知。</p> : <div className="alert-list">{data.notifications.map(notification => <article className={`alert-item${notification.read_at ? ' is-read' : ''}`} key={notification.id}><div><strong>{notification.alert.device_name || notification.alert.device_id}</strong><span>{notification.alert.location_name || '未设置位置'} · {operationKindLabel(notification.alert.kind)} · {notification.kind === 'opened' ? '告警打开' : notification.kind === 'escalated' ? '告警升级' : '重复提醒'} · {date(notification.created_at)}</span></div><div className="detail-actions"><a className="text-button" href={`/operations?location_id=${encodeURIComponent(notification.alert.location_id)}`} onClick={event => { event.preventDefault(); setOpen(false); onNavigate(`/operations?location_id=${encodeURIComponent(notification.alert.location_id)}`) }}>查看运维</a>{notification.read_at ? <span className="order-status">已读</span> : <button type="button" className="secondary-button" disabled={loading} onClick={() => void markRead(notification)}>标记已读</button>}</div></article>)}</div>}
        {data.notification_total > data.notification_page_size && <p className="small-note">通知历史共 {data.notification_total} 条；历史分页仍可从后端接口读取。</p>}
      </dialog>
    </div>}
  </div>
}
