import { useEffect, useRef, useState } from 'react'
import type { ApiClient } from './api'
import { ApiError } from './api'
import { normalizeOperationsResponse, operationKindLabel, type OperationNotification, type OperationsResponse } from './operations'
import { normalizeOperatorsResponse, type Operator } from './operators'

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
  const [operators, setOperators] = useState<Operator[]>([])
  const [operatorId, setOperatorId] = useState('')
  const [page, setPage] = useState(1)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const wasOpenRef = useRef(false)

  useEffect(() => {
    if (wasOpenRef.current && !open) triggerRef.current?.focus()
    wasOpenRef.current = open
  }, [open])

  useEffect(() => {
    if (!canRead || !isPlatformAdmin) return
    let cancelled = false
    client.get<unknown>('/api/v1/operator/distributors').then(response => {
      if (cancelled) return
      const values = normalizeOperatorsResponse(response)
      setOperators(values)
      setOperatorId(current => current && values.some(operator => operator.id === current) ? current : values[0]?.id ?? '')
    }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError ? cause.message : '运营商列表暂不可用，请稍后重试')
    })
    return () => { cancelled = true }
  }, [canRead, client, isPlatformAdmin])

  const load = () => {
    if (!canRead || isPlatformAdmin && !operatorId) {
      setData(emptyData)
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    let cancelled = false
    const query = new URLSearchParams({ notification_page: String(page) })
    if (isPlatformAdmin) query.set('operator_id', operatorId)
    client.get<unknown>(`/api/v1/operator/operations/notifications?${query.toString()}`).then(response => {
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
  }, [canRead, client, isPlatformAdmin, operatorId, page])

  const markRead = async (notification: OperationNotification) => {
    if (notification.read_at) return
    setLoading(true)
    setError('')
    try {
      const query = isPlatformAdmin && operatorId ? `?operator_id=${encodeURIComponent(operatorId)}` : ''
      await client.post(`/api/v1/operator/operations/notifications/${encodeURIComponent(notification.id)}/read${query}`, {})
      await load()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '通知状态更新失败，请稍后重试')
      setLoading(false)
    }
  }

  if (!canRead) return null

  return <div className="alert-bar">
    <button ref={triggerRef} type="button" className="alert-bar-trigger" aria-haspopup="dialog" aria-expanded={open} onClick={() => { setOpen(true); void load() }}>
      <span className="alert-bar-icon" aria-hidden="true">!</span>
      <span>告警提醒</span>
      {data.unread_notifications > 0 && <span className="alert-bar-count" aria-label={`${data.unread_notifications} 条未读通知`}>{data.unread_notifications > 99 ? '99+' : data.unread_notifications}</span>}
    </button>
    {open && <div className="dialog-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget) setOpen(false) }}>
      <dialog className="inline-dialog alert-dialog" open aria-modal="true" aria-labelledby="alert-dialog-title" onKeyDown={event => { if (event.key === 'Escape') setOpen(false) }}>
        <div className="dialog-heading"><div><p className="eyebrow">ALERTS</p><h2 id="alert-dialog-title">告警提醒</h2></div><button type="button" className="text-button" autoFocus onClick={() => setOpen(false)} aria-label="关闭告警提醒">×</button></div>
        {isPlatformAdmin && <label className="alert-scope" htmlFor="alert-operator">运营商<select id="alert-operator" value={operatorId} onChange={event => { setData(emptyData); setError(''); setOperatorId(event.target.value); setPage(1) }} disabled={loading || operators.length === 0}><option value="">选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
        {error && <p className="inline-error" role="alert">{error}</p>}
        {isPlatformAdmin && !operatorId ? <p className="empty-state">请选择运营商后查看告警。</p> : null}
        {(!isPlatformAdmin || operatorId) && (loading && data.notifications.length === 0 ? <p className="empty-state">正在加载通知…</p> : data.notifications.length === 0 ? <p className="empty-state">暂无通知。</p> : <div className="alert-list">{data.notifications.map(notification => { const scope = isPlatformAdmin && operatorId ? `&operator_id=${encodeURIComponent(operatorId)}` : ''; const path = `/operations?location_id=${encodeURIComponent(notification.alert.location_id)}${scope}`; return <article className={`alert-item${notification.read_at ? ' is-read' : ''}`} key={notification.id}><div><strong>{notification.alert.device_name || notification.alert.device_id}</strong><span>{notification.alert.location_name || '未设置位置'} · {operationKindLabel(notification.alert.kind)} · {notification.kind === 'opened' ? '告警打开' : notification.kind === 'escalated' ? '告警升级' : '重复提醒'} · {date(notification.created_at)}</span></div><div className="detail-actions"><a className="text-button" href={path} onClick={event => { event.preventDefault(); setOpen(false); onNavigate(path) }}>查看运维</a>{notification.read_at ? <span className="order-status">已读</span> : <button type="button" className="secondary-button" disabled={loading} onClick={() => void markRead(notification)}>标记已读</button>}</div></article> })}</div>)}
        {data.notification_total > 0 && <nav className="alert-pagination" aria-label="告警通知分页"><button type="button" className="secondary-button" disabled={loading || page <= 1} onClick={() => setPage(value => value - 1)}>较新通知</button><span>第 {page} / {Math.max(1, Math.ceil(data.notification_total / data.notification_page_size))} 页 · 共 {data.notification_total} 条</span><button type="button" className="secondary-button" disabled={loading || page >= Math.max(1, Math.ceil(data.notification_total / data.notification_page_size))} onClick={() => setPage(value => value + 1)}>较早通知</button></nav>}
      </dialog>
    </div>}
  </div>
}
