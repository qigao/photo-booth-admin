import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { normalizeOrdersResponse, orderStatus, type OrdersResponse, type PrintOrder } from './orders'

type OrdersPageProps = { client: ApiClient; canRead: boolean }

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

export function OrdersPage({ client, canRead }: OrdersPageProps) {
  const [orders, setOrders] = useState<OrdersResponse>({ total: 0, page: 1, pageSize: 20, orders: [] })
  const [status, setStatus] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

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

  const pageCount = Math.max(1, Math.ceil(orders.total / orders.pageSize))

  if (!canRead) return <section className="page-panel" aria-labelledby="orders-title"><div className="section-heading"><div><p className="eyebrow">ORDERS</p><h2 id="orders-title">订单</h2></div></div><p className="empty-state">当前角色没有订单查看权限。</p></section>

  return <section className="page-panel" aria-labelledby="orders-title" aria-busy={loading}>
    <div className="section-heading"><div><p className="eyebrow">ORDERS</p><h2 id="orders-title">订单</h2></div><span>共 {orders.total} 条</span></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="order-toolbar"><label htmlFor="order-status">状态</label><select id="order-status" value={status} onChange={event => { setStatus(event.target.value); setOrders(current => ({ ...current, page: 1 })) }}>{statuses.map(option => <option value={option.value} key={option.value}>{option.label}</option>)}</select></div>
    {loading ? <div className="order-list" aria-label="正在加载订单">{Array.from({ length: 5 }, (_, index) => <div className="order-card skeleton" key={index} />)}</div>
      : orders.orders.length === 0 ? <p className="empty-state">当前筛选没有订单。</p>
        : <div className="order-list">{orders.orders.map(order => <article className="order-card" key={order.id}><div className="order-heading"><div><h3>{order.id}</h3><time dateTime={order.created_at}>{order.created_at ? new Date(order.created_at).toLocaleString() : '时间未知'}</time></div><span className="order-status">{orderStatus(order)}</span></div><dl><div><dt>金额</dt><dd>{orderAmount(order)}</dd></div><div><dt>项目</dt><dd>{order.items.length} 项</dd></div><div><dt>收货地址</dt><dd>{order.shipping_address || '未提供'}</dd></div></dl></article>)}</div>}
    <nav className="pagination" aria-label="订单分页"><button type="button" className="secondary-button" disabled={loading || orders.page <= 1} onClick={() => setOrders(current => ({ ...current, page: current.page - 1 }))}>上一页</button><span>第 {orders.page} / {pageCount} 页</span><button type="button" className="secondary-button" disabled={loading || orders.page >= pageCount} onClick={() => setOrders(current => ({ ...current, page: current.page + 1 }))}>下一页</button></nav>
  </section>
}
