import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { ApiError } from './api'
import { normalizeOrderDetail, normalizeOrdersResponse, orderStatus, type OrdersResponse, type PrintOrder, type PrintOrderDetail } from './orders'

type OrdersPageProps = { client: ApiClient; canRead: boolean; canManage: boolean; orderId?: string; onOpen: (orderId: string) => void; onBack: () => void }

const statuses = [
  { value: '', label: '全部状态' },
  { value: 'created', label: '待处理' },
  { value: 'processing', label: '处理中' },
  { value: 'printed', label: '已打印' },
  { value: 'shipped', label: '已发货' },
  { value: 'delivered', label: '已送达' },
  { value: 'cancelled', label: '已取消' },
]

function orderAmount(order: PrintOrder): string {
  return new Intl.NumberFormat('zh-CN', { style: 'currency', currency: 'CNY' }).format(order.total_amount)
}

const nextStatuses: Record<string, string[]> = {
  created: ['paid', 'received', 'cancelled'], paid: ['received', 'cancelled'], received: ['processing', 'created', 'cancelled'],
  processing: ['printed', 'received', 'cancelled'], printed: ['shipped', 'processing', 'cancelled'], shipped: ['delivered', 'cancelled'], delivered: [], cancelled: [],
}

function detailItemLabel(item: unknown, index: number): string {
  if (typeof item !== 'object' || item === null) return `项目 ${index + 1}`
  const value = item as Record<string, unknown>
  const image = typeof value.image === 'object' && value.image !== null ? value.image as Record<string, unknown> : null
  const title = image && typeof image.title === 'string' ? image.title : typeof value.image_id === 'string' ? value.image_id : ''
  const quantity = typeof value.quantity === 'number' ? ` × ${value.quantity}` : ''
  const size = typeof value.size === 'string' && value.size ? ` · ${value.size}` : ''
  return `${title || `项目 ${index + 1}`}${quantity}${size}`
}

function formatDate(value: string): string {
  return value ? new Date(value).toLocaleString() : '时间未知'
}

export function OrdersPage({ client, canRead, canManage, orderId, onOpen, onBack }: OrdersPageProps) {
  const [orders, setOrders] = useState<OrdersResponse>({ total: 0, page: 1, pageSize: 20, orders: [] })
  const [status, setStatus] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [detail, setDetail] = useState<PrintOrderDetail | null>(null)
  const [detailLoading, setDetailLoading] = useState(false)
  const [detailError, setDetailError] = useState('')
  const [updating, setUpdating] = useState(false)

  useEffect(() => {
    if (!canRead) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError('')
    const query = new URLSearchParams({ page: String(orders.page), page_size: String(orders.pageSize) })
    if (status) query.set('status', status)
    client.get<unknown>(`/api/v1/orders?${query}`).then(response => {
      if (!cancelled) setOrders(normalizeOrdersResponse(response))
    }).catch(() => {
      if (!cancelled) setError('订单列表暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client, orders.page, orders.pageSize, status])

  useEffect(() => {
    if (!canRead || !orderId) {
      setDetail(null)
      setDetailError('')
      return
    }
    let cancelled = false
    setDetailLoading(true)
    setDetailError('')
    client.get<unknown>(`/api/v1/orders/${encodeURIComponent(orderId)}`).then(response => {
      if (cancelled) return
      const next = normalizeOrderDetail(response)
      if (!next) throw new Error('订单详情格式无法识别')
      setDetail(next)
    }).catch(cause => {
      if (!cancelled) setDetailError(cause instanceof ApiError ? cause.message : '订单详情暂不可用，请稍后重试')
    }).finally(() => { if (!cancelled) setDetailLoading(false) })
    return () => { cancelled = true }
  }, [canRead, client, orderId])

  const updateOrderStatus = async (next: string) => {
    if (!detail) return
    setUpdating(true)
    setDetailError('')
    try {
      const response = await client.put<unknown>(`/api/v1/orders/${encodeURIComponent(detail.id)}/status`, { status: next })
      const updated = normalizeOrderDetail(response)
      if (!updated) throw new Error('订单状态响应格式无法识别')
      setDetail(updated)
      setOrders(current => ({ ...current, orders: current.orders.map(order => order.id === updated.id ? { ...order, status: updated.status } : order) }))
    } catch (cause) {
      setDetailError(cause instanceof ApiError ? cause.message : '订单状态更新失败，请稍后重试')
    } finally {
      setUpdating(false)
    }
  }

  const pageCount = Math.max(1, Math.ceil(orders.total / orders.pageSize))

  if (!canRead) return <section className="page-panel" aria-labelledby="orders-title"><div className="section-heading"><div><p className="eyebrow">ORDERS</p><h2 id="orders-title">订单</h2></div></div><p className="empty-state">当前角色没有订单查看权限。</p></section>

  if (orderId) return <section className="page-panel order-detail-page" aria-labelledby="order-detail-title" aria-busy={detailLoading || updating}>
    <div className="section-heading"><div><p className="eyebrow">ORDER DETAIL</p><h2 id="order-detail-title">订单详情</h2></div><button type="button" className="secondary-button" onClick={onBack}>返回订单</button></div>
    {detailError && <p className="inline-error" role="alert">{detailError}</p>}
    {detailLoading ? <div className="order-card skeleton" aria-label="正在加载订单详情" /> : !detail ? <p className="empty-state">找不到该订单。</p> : <>
      <div className="order-detail-header"><div><h3>{detail.id}</h3><time dateTime={detail.created_at}>{formatDate(detail.created_at)}</time></div><span className="order-status">{orderStatus(detail)}</span></div>
      <div className="detail-grid"><article className="detail-card"><h3>订单信息</h3><dl><div><dt>金额</dt><dd>{orderAmount(detail)}</dd></div><div><dt>收货地址</dt><dd>{detail.shipping_address || '未提供'}</dd></div><div><dt>客户</dt><dd>{detail.user?.username || '未记录'}</dd></div><div><dt>打印门店</dt><dd>{detail.store?.username || '未分配'}</dd></div></dl></article>
        <article className="detail-card"><h3>支付</h3>{detail.payment ? <dl><div><dt>渠道</dt><dd>{detail.payment.provider || '未知'}</dd></div><div><dt>状态</dt><dd>{detail.payment.status}</dd></div><div><dt>金额</dt><dd>{detail.payment.amount} {detail.payment.currency}</dd></div><div><dt>外部流水</dt><dd>{detail.payment.external_id || '未提供'}</dd></div></dl> : <p className="empty-state">暂无支付记录。</p>}</article></div>
      <article className="detail-card"><h3>打印项目</h3>{detail.items.length === 0 ? <p className="empty-state">暂无打印项目。</p> : <ul className="detail-list">{detail.items.map((item, index) => <li key={typeof item === 'object' && item !== null && 'id' in item ? String((item as Record<string, unknown>).id) : index}>{detailItemLabel(item, index)}</li>)}</ul>}</article>
      <article className="detail-card"><h3>履约状态</h3>{detail.print_fulfillments.length === 0 ? <p className="empty-state">暂无履约记录。</p> : <ul className="detail-list">{detail.print_fulfillments.map(fulfillment => <li key={fulfillment.id}><span>{fulfillment.status}</span><small>{fulfillment.target_device_id || '设备未分配'}{fulfillment.last_error ? ` · ${fulfillment.last_error}` : ''}</small></li>)}</ul>}</article>
      {canManage && <div className="detail-actions"><span>推进状态</span>{(nextStatuses[detail.status] ?? []).map(next => <button type="button" className="secondary-button" key={next} disabled={updating} onClick={() => void updateOrderStatus(next)}>{orderStatus({ status: next })}</button>)}</div>}
    </>}
  </section>

  return <section className="page-panel" aria-labelledby="orders-title" aria-busy={loading}>
    <div className="section-heading"><div><p className="eyebrow">ORDERS</p><h2 id="orders-title">订单</h2></div><span>共 {orders.total} 条</span></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="order-toolbar"><label htmlFor="order-status">状态</label><select id="order-status" value={status} onChange={event => { setStatus(event.target.value); setOrders(current => ({ ...current, page: 1 })) }}>{statuses.map(option => <option value={option.value} key={option.value}>{option.label}</option>)}</select></div>
    {loading ? <div className="order-list" aria-label="正在加载订单">{Array.from({ length: 5 }, (_, index) => <div className="order-card skeleton" key={index} />)}</div>
      : orders.orders.length === 0 ? <p className="empty-state">当前筛选没有订单。</p>
        : <div className="order-list">{orders.orders.map(order => <article className="order-card" key={order.id}><div className="order-heading"><div><h3><button type="button" className="order-link" onClick={() => onOpen(order.id)}>{order.id}</button></h3><time dateTime={order.created_at}>{formatDate(order.created_at)}</time></div><span className="order-status">{orderStatus(order)}</span></div><dl><div><dt>金额</dt><dd>{orderAmount(order)}</dd></div><div><dt>项目</dt><dd>{order.items.length} 项</dd></div><div><dt>收货地址</dt><dd>{order.shipping_address || '未提供'}</dd></div></dl></article>)}</div>}
    <nav className="pagination" aria-label="订单分页"><button type="button" className="secondary-button" disabled={loading || orders.page <= 1} onClick={() => setOrders(current => ({ ...current, page: current.page - 1 }))}>上一页</button><span>第 {orders.page} / {pageCount} 页</span><button type="button" className="secondary-button" disabled={loading || orders.page >= pageCount} onClick={() => setOrders(current => ({ ...current, page: current.page + 1 }))}>下一页</button></nav>
  </section>
}
