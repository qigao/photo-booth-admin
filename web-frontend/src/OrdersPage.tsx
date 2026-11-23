import { ActionButton } from './ActionButton'
import { useCallback, useEffect, useState, type FormEvent } from 'react'
import type { ApiClient } from './api'
import { ApiError } from './api'
import { createOrderListQuery, getOrderImageViewURL, normalizeOrderDetail, normalizeOrdersResponse, orderListScopeFromSearch, orderStatus, type OrdersResponse, type PrintOrder, type PrintOrderDetail, type PrintOrderItem, type OrderListScope } from './orders'
import { Pagination } from './PaginationControl'
import { paginationMeta } from './pagination'
import { useModalDialog } from './useModalDialog'

type OrdersPageProps = { client: ApiClient; canRead: boolean; canManage: boolean; canRequestRefund: boolean; canReviewRefund: boolean; currentUserId: string; orderId?: string; onOpen: (orderId: string) => void; onBack: () => void }

const statuses = [
  { value: '', label: '全部状态' },
  { value: 'created', label: '待处理' },
  { value: 'paid', label: '已支付' },
  { value: 'received', label: '已接收' },
  { value: 'processing', label: '处理中' },
  { value: 'printed', label: '已打印' },
  { value: 'shipped', label: '已发货' },
  { value: 'delivered', label: '已送达' },
  { value: 'cancelled', label: '已取消' },
]

function orderAmount(order: PrintOrder): string {
  return new Intl.NumberFormat('zh-CN', { style: 'currency', currency: order.payment?.currency || 'CNY' }).format(order.total_amount)
}

const nextStatuses: Record<string, string[]> = {
  created: ['paid', 'received', 'cancelled'], paid: ['received', 'cancelled'], received: ['processing', 'created', 'cancelled'],
  processing: ['printed', 'received', 'cancelled'], printed: ['shipped', 'processing', 'cancelled'], shipped: ['delivered', 'cancelled'], delivered: [], cancelled: [],
}

function detailItemLabel(item: PrintOrderItem, index: number): string {
  const title = item.image?.title || item.image_id || ''
  const quantity = typeof item.quantity === 'number' ? ` × ${item.quantity}` : ''
  const size = item.size ? ` · ${item.size}` : ''
  return `${title || `项目 ${index + 1}`}${quantity}${size}`
}

function formatDate(value: string): string {
  return value ? new Date(value).toLocaleString() : '时间未知'
}

const emptyFilters = { orderID: '', startDate: '', endDate: '' }

function dateBoundary(date: string, nextDay = false): string {
  if (!date) return ''
  const time = new Date(`${date}T00:00:00`)
  if (nextDay) time.setDate(time.getDate() + 1)
  return Number.isFinite(time.getTime()) ? time.toISOString() : ''
}

export function OrdersPage({ client, canRead, canManage, canRequestRefund, canReviewRefund, currentUserId, orderId, onOpen, onBack }: OrdersPageProps) {
  const [orders, setOrders] = useState<OrdersResponse>({ total: 0, page: 1, pageSize: 20, orders: [] })
  const [scope] = useState<OrderListScope>(() => orderListScopeFromSearch(typeof window === 'undefined' ? '' : window.location.search))
  const [status, setStatus] = useState('')
  const [draftFilters, setDraftFilters] = useState(emptyFilters)
  const [filters, setFilters] = useState(emptyFilters)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [detail, setDetail] = useState<PrintOrderDetail | null>(null)
  const [detailLoading, setDetailLoading] = useState(false)
  const [detailError, setDetailError] = useState('')
  const [detailPages, setDetailPages] = useState({ items: 1, fulfillments: 1, refunds: 1, compensations: 1 })
  const [detailPageSizes, setDetailPageSizes] = useState({ items: 20, fulfillments: 20, refunds: 20, compensations: 20 })
  const [detailTotals, setDetailTotals] = useState({ items: 0, fulfillments: 0, refunds: 0, compensations: 0 })
  const [updating, setUpdating] = useState(false)
  const [dialog, setDialog] = useState<{ kind: 'request' | 'review' | 'compensation'; refundId?: string; early?: boolean } | null>(null)
  const [operationAmount, setOperationAmount] = useState('')
  const [operationReason, setOperationReason] = useState('')
  const [acceptEarly, setAcceptEarly] = useState(false)
  const [reviewAction, setReviewAction] = useState<'approve' | 'reject'>('approve')
  const [operationLoading, setOperationLoading] = useState(false)
  const [photoLoadingId, setPhotoLoadingId] = useState('')
  const [photoError, setPhotoError] = useState('')
  const [photoPreviewError, setPhotoPreviewError] = useState('')
  const [photoPreview, setPhotoPreview] = useState<{ title: string; url: string; originalReady: boolean } | null>(null)
  const operationModal = useModalDialog(dialog !== null, () => { if (!operationLoading) setDialog(null) })
  const closePhotoPreview = () => { setPhotoPreview(null); setPhotoPreviewError('') }
  const photoModal = useModalDialog(photoPreview !== null, closePhotoPreview)
  const loadDetail = useCallback(async (targetOrderId: string, isCurrent: () => boolean = () => true) => {
    setDetailLoading(true)
    setDetailError('')
    try {
      const params = new URLSearchParams()
      for (const name of ['items', 'fulfillments', 'refunds', 'compensations'] as const) { params.set(`${name}_page`, String(detailPages[name])); params.set(`${name}_page_size`, String(detailPageSizes[name])) }
      const response = await client.get<unknown>(`/api/v1/orders/${encodeURIComponent(targetOrderId)}?${params}`)
      const next = normalizeOrderDetail(response)
      if (!next) throw new Error('订单详情格式无法识别')
      if (!isCurrent()) return
      setDetail(next)
      const root = typeof response === 'object' && response !== null ? response as Record<string, unknown> : {}
      const collections = typeof root.collections === 'object' && root.collections !== null ? root.collections as Record<string, unknown> : {}
      setDetailTotals({ items: paginationMeta(collections.items, next.items.length).total, fulfillments: paginationMeta(collections.fulfillments, next.print_fulfillments.length).total, refunds: paginationMeta(collections.refunds, next.refund_requests.length).total, compensations: paginationMeta(collections.compensations, next.print_compensations.length).total })
    } catch (cause) {
      if (isCurrent()) setDetailError(cause instanceof ApiError ? cause.message : '订单详情暂不可用，请稍后重试')
    } finally {
      if (isCurrent()) setDetailLoading(false)
    }
  }, [client, detailPageSizes, detailPages])

  useEffect(() => {
    if (!canRead) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError('')
    const startAt = dateBoundary(filters.startDate)
    const endAt = dateBoundary(filters.endDate, true)
    const query = new URLSearchParams(createOrderListQuery({
      page: orders.page, pageSize: orders.pageSize, ...scope,
      startAt: startAt && (!scope.startAt || Date.parse(startAt) > Date.parse(scope.startAt)) ? startAt : scope.startAt,
      endAt: endAt && (!scope.endAt || Date.parse(endAt) < Date.parse(scope.endAt)) ? endAt : scope.endAt,
    }))
    if (status) query.set('status', status)
    if (filters.orderID) query.set('order_id', filters.orderID)
    client.get<unknown>(`/api/v1/orders?${query}`).then(response => {
      if (!cancelled) setOrders(normalizeOrdersResponse(response))
    }).catch(() => {
      if (!cancelled) setError('订单列表暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client, orders.page, orders.pageSize, scope, status, filters])

  useEffect(() => {
    if (!canRead || !orderId) {
      setDetail(null)
      setDetailError('')
      return
    }
    let cancelled = false
    void loadDetail(orderId, () => !cancelled)
    return () => { cancelled = true }
  }, [canRead, loadDetail, orderId])

  const newRequestKey = () => {
    try { return crypto.randomUUID() } catch { return `web-${Date.now()}-${Math.random().toString(36).slice(2)}` }
  }

  const openRefundRequest = (early: boolean) => {
    if (!detail?.payment) return
    setOperationAmount(String(detail.payment.amount))
    setOperationReason('')
    setAcceptEarly(false)
    setDialog({ kind: 'request', early })
  }

  const submitOperation = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!detail || !dialog) return
    setOperationLoading(true)
    setDetailError('')
    try {
      if (dialog.kind === 'request' && detail.payment) {
        await client.post(`/api/v1/payments/${encodeURIComponent(detail.payment.id)}/refund-requests`, { amount: Number(operationAmount), reason: operationReason, request_key: newRequestKey(), early_refund: dialog.early === true })
      } else if (dialog.kind === 'review' && dialog.refundId) {
        await client.post(`/api/v1/payments/refund-requests/${encodeURIComponent(dialog.refundId)}/review`, { action: reviewAction, note: operationReason, accept_early: acceptEarly })
      } else if (dialog.kind === 'compensation' && dialog.refundId) {
        await client.post(`/api/v1/payments/refund-requests/${encodeURIComponent(dialog.refundId)}/compensate`, { request_key: newRequestKey(), reason: operationReason })
      }
      setDialog(null)
      await loadDetail(detail.id)
    } catch (cause) {
      setDetailError(cause instanceof ApiError ? cause.message : '操作失败，请稍后重试')
    } finally {
      setOperationLoading(false)
    }
  }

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

  const openOrderPhoto = async (item: PrintOrderItem, index: number) => {
    if (!detail || !item.image_id) return
    setPhotoLoadingId(item.id)
    setPhotoError('')
    setPhotoPreviewError('')
    try {
      const access = await getOrderImageViewURL(client, detail.id, item.image_id)
      setPhotoPreview({ title: item.image?.title || `订单照片 ${index + 1}`, ...access })
    } catch {
      setPhotoError('照片暂时无法打开，请稍后重试。')
    } finally {
      setPhotoLoadingId('')
    }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="orders-title"><div className="section-heading"><div><p className="eyebrow">ORDERS</p><h2 id="orders-title">订单</h2></div></div><p className="empty-state">当前角色没有订单查看权限。</p></section>

  if (orderId) return <section className="page-panel order-detail-page" aria-labelledby="order-detail-title" aria-busy={detailLoading || updating || Boolean(photoLoadingId)}>
    <div className="section-heading"><div><p className="eyebrow">ORDER DETAIL</p><h2 id="order-detail-title">订单详情</h2></div><ActionButton type="button" className="secondary-button" onClick={onBack}>返回订单</ActionButton></div>
    {detailError && <p className="inline-error" role="alert">{detailError}</p>}
    {detailLoading ? <div className="order-card skeleton" aria-label="正在加载订单详情" /> : !detail ? <p className="empty-state">找不到该订单。</p> : <>
      <div className="order-detail-header"><div><h3>{detail.id}</h3><time dateTime={detail.created_at}>{formatDate(detail.created_at)}</time></div><span className="order-status">{orderStatus(detail)}</span></div>
      <div className="detail-grid"><article className="detail-card"><h3>订单信息</h3><dl><div><dt>金额</dt><dd>{orderAmount(detail)}</dd></div><div><dt>收货地址</dt><dd>{detail.shipping_address || '未提供'}</dd></div><div><dt>客户</dt><dd>{detail.user?.username || '未记录'}</dd></div><div><dt>打印门店</dt><dd>{detail.store?.username || '未分配'}</dd></div></dl></article>
        <article className="detail-card"><h3>支付</h3>{detail.payment ? <dl><div><dt>渠道</dt><dd>{detail.payment.provider || '未知'}</dd></div><div><dt>状态</dt><dd>{detail.payment.status}</dd></div><div><dt>金额</dt><dd>{detail.payment.amount} {detail.payment.currency}</dd></div><div><dt>外部流水</dt><dd>{detail.payment.external_id || '未提供'}</dd></div></dl> : <p className="empty-state">暂无支付记录。</p>}</article></div>
      <article className="detail-card"><h3>打印项目</h3>{photoError && <p className="inline-error" role="alert">{photoError}</p>}<p className="sr-only" role="status">{photoLoadingId ? '正在获取订单照片' : ''}</p>{detail.items.length === 0 ? <p className="empty-state">暂无打印项目。</p> : <ul className="detail-list order-photo-list">{detail.items.map((item, index) => <li key={item.id}><span>{detailItemLabel(item, index)}</span>{item.image_id && <ActionButton type="button" className="secondary-button" disabled={Boolean(photoLoadingId)} onClick={event => { photoModal.rememberTrigger(event.currentTarget); void openOrderPhoto(item, index) }}>{photoLoadingId === item.id ? '载入中…' : '预览'}</ActionButton>}</li>)}</ul>}<Pagination label="打印项目分页" page={detailPages.items} pageSize={detailPageSizes.items} total={detailTotals.items} loading={detailLoading} onPageChange={value => setDetailPages(current => ({ ...current, items: value }))} onPageSizeChange={value => { setDetailPages(current => ({ ...current, items: 1 })); setDetailPageSizes(current => ({ ...current, items: value })) }} /></article>
      <article className="detail-card"><h3>履约状态</h3>{detail.print_fulfillments.length === 0 ? <p className="empty-state">暂无履约记录。</p> : <ul className="detail-list">{detail.print_fulfillments.map(fulfillment => <li key={fulfillment.id}><span>{fulfillment.status}</span><small>{fulfillment.target_device_id || '设备未分配'}{typeof fulfillment.requested_copies === 'number' ? ` · 请求 ${fulfillment.requested_copies} 份` : ''}{typeof fulfillment.printed_copies === 'number' ? ` · 已出 ${fulfillment.printed_copies} 份` : ''}{fulfillment.last_error ? ` · ${fulfillment.last_error}` : ''}</small></li>)}</ul>}<Pagination label="履约记录分页" page={detailPages.fulfillments} pageSize={detailPageSizes.fulfillments} total={detailTotals.fulfillments} loading={detailLoading} onPageChange={value => setDetailPages(current => ({ ...current, fulfillments: value }))} onPageSizeChange={value => { setDetailPages(current => ({ ...current, fulfillments: 1 })); setDetailPageSizes(current => ({ ...current, fulfillments: value })) }} /></article>
      {detail.refund_safety_reason && <p className="notice" role="status">普通退款暂缓：{detail.refund_safety_reason}。如业务政策允许，可提交异常退款，由另一位授权成员单独确认风险。</p>}
      <article className="detail-card"><div className="section-heading"><div><h3>退款与补偿</h3><p className="page-description">退款不会自动恢复打印资格；补偿打印必须单独审计。</p></div>{canRequestRefund && detail.payment && !detail.refund_safety_reason && <ActionButton type="button" className="secondary-button" onClick={event => { operationModal.rememberTrigger(event.currentTarget); openRefundRequest(false) }}>申请退款</ActionButton>}{canRequestRefund && detail.payment && detail.refund_safety_reason && <ActionButton type="button" className="secondary-button" onClick={event => { operationModal.rememberTrigger(event.currentTarget); openRefundRequest(true) }}>申请异常退款</ActionButton>}</div>{detail.refund_requests.length === 0 ? <p className="empty-state">暂无退款申请。</p> : <ul className="detail-list">{detail.refund_requests.map(refund => <li key={refund.id}><span>{refund.amount.toFixed(2)} · {refund.status}{refund.early_refund ? ' · 异常退款' : ''}</span><small>{refund.reason || '未填写原因'} · 申请人 {refund.requested_by || '未知'}{refund.approved_by ? ` · 审批人 ${refund.approved_by}` : ''}</small>{canReviewRefund && refund.status === 'pending' && refund.requested_by !== currentUserId && <ActionButton type="button" className="text-button" onClick={event => { operationModal.rememberTrigger(event.currentTarget); setOperationReason(''); setAcceptEarly(false); setReviewAction('approve'); setDialog({ kind: 'review', refundId: refund.id, early: refund.early_refund }) }}>审核退款</ActionButton>}{canReviewRefund && refund.status === 'processed' && refund.early_refund && !detail.print_compensations.some(compensation => compensation.refund_request_id === refund.id) && <ActionButton type="button" className="text-button" onClick={event => { operationModal.rememberTrigger(event.currentTarget); setOperationReason(''); setDialog({ kind: 'compensation', refundId: refund.id }) }}>申请补偿打印</ActionButton>}</li>)}</ul>}<Pagination label="退款申请分页" page={detailPages.refunds} pageSize={detailPageSizes.refunds} total={detailTotals.refunds} loading={detailLoading} onPageChange={value => setDetailPages(current => ({ ...current, refunds: value }))} onPageSizeChange={value => { setDetailPages(current => ({ ...current, refunds: 1 })); setDetailPageSizes(current => ({ ...current, refunds: value })) }} />{detail.print_compensations.length > 0 && <p className="small-note">补偿记录：{detail.print_compensations.map(compensation => `${compensation.status} · ${compensation.copies}份`).join('；')}</p>}<Pagination label="补偿记录分页" page={detailPages.compensations} pageSize={detailPageSizes.compensations} total={detailTotals.compensations} loading={detailLoading} onPageChange={value => setDetailPages(current => ({ ...current, compensations: value }))} onPageSizeChange={value => { setDetailPages(current => ({ ...current, compensations: 1 })); setDetailPageSizes(current => ({ ...current, compensations: value })) }} /></article>
      {canManage && <div className="detail-actions"><span>推进状态</span>{(nextStatuses[detail.status] ?? []).map(next => <ActionButton type="button" className="secondary-button" key={next} disabled={updating} onClick={() => void updateOrderStatus(next)}>{orderStatus({ status: next })}</ActionButton>)}</div>}
      {dialog && <div className="dialog-backdrop" role="presentation"><dialog ref={operationModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="order-operation-title" aria-busy={operationLoading}><div className="dialog-heading"><h3 id="order-operation-title">{dialog.kind === 'request' ? (dialog.early ? '申请异常退款' : '申请退款') : dialog.kind === 'review' ? '审核退款' : '申请补偿打印'}</h3><ActionButton type="button" className="text-button" onClick={() => setDialog(null)} disabled={operationLoading} aria-label="关闭订单操作">×</ActionButton></div>{detailError && <p className="inline-error" role="alert">{detailError}</p>}<form className="settings-form compact-form" onSubmit={submitOperation}>{dialog.kind === 'request' && <label>退款金额<input type="number" min="0.01" step="0.01" value={operationAmount} onChange={event => setOperationAmount(event.target.value)} required /></label>}<label>原因<textarea value={operationReason} onChange={event => setOperationReason(event.target.value)} maxLength={500} required /></label>{dialog.kind === 'request' && dialog.early && <p className="notice">原打印证据尚未解决。该例外会先处理退款，后续打印只能通过单独审计的补偿操作。</p>}{dialog.kind === 'review' && <><div className="choice-row"><label><input type="radio" name="refund-action" checked={reviewAction === 'approve'} onChange={() => setReviewAction('approve')} />批准</label><label><input type="radio" name="refund-action" checked={reviewAction === 'reject'} onChange={() => setReviewAction('reject')} />拒绝</label></div>{dialog.early && reviewAction === 'approve' && <label className="checkbox-row"><input type="checkbox" name="accept-early" checked={acceptEarly} onChange={event => setAcceptEarly(event.target.checked)} required /><span>我确认已了解未决打印风险，并批准异常退款。</span></label>}</>}{dialog.kind === 'compensation' && <p className="notice">仅建立一次补偿打印尝试，不会恢复付款，也不会新增客户收费。</p>}<div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => setDialog(null)} disabled={operationLoading}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={operationLoading}>{operationLoading ? '提交中…' : '确认'}</ActionButton></div></form></dialog></div>}
      {photoPreview && <div className="dialog-backdrop" role="presentation"><dialog ref={photoModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="order-photo-title"><div className="dialog-heading"><h3 id="order-photo-title">{photoPreview.title}</h3><ActionButton type="button" className="text-button" aria-label="关闭订单照片预览" onClick={closePhotoPreview}>×</ActionButton></div>{photoPreviewError ? <p className="inline-error" role="alert">{photoPreviewError}</p> : <img className="gallery-preview-image" src={photoPreview.url} alt={photoPreview.title} onError={() => setPhotoPreviewError('照片加载失败，请关闭后重试。')} />}<div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={closePhotoPreview}>关闭</ActionButton><a className="primary-button" href={photoPreview.url} target="_blank" rel="noopener noreferrer">{photoPreview.originalReady ? '打开原图' : '打开照片'}</a></div></dialog></div>}
    </>}
  </section>

  return <section className="page-panel" aria-labelledby="orders-title" aria-busy={loading}>
    <div className="section-heading"><div><p className="eyebrow">ORDERS</p><h2 id="orders-title">订单</h2>{(scope.locationId || scope.startAt || scope.endAt || scope.currency || scope.source) && <p className="small-note">当前列表沿用经营分析的门店、周期、币种和来源范围。</p>}</div><span>共 {orders.total} 条</span></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <form className="order-toolbar" onSubmit={event => {
      event.preventDefault()
      setFilters({ ...draftFilters, orderID: draftFilters.orderID.trim() })
      setOrders(current => ({ ...current, page: 1 }))
    }}>
      <label>订单号 <input type="search" value={draftFilters.orderID} maxLength={128} onChange={event => setDraftFilters(current => ({ ...current, orderID: event.target.value }))} /></label>
      <label>状态 <select value={status} onChange={event => { setStatus(event.target.value); setOrders(current => ({ ...current, page: 1 })) }}>{statuses.map(option => <option value={option.value} key={option.value}>{option.label}</option>)}</select></label>
      <label>开始日期 <input type="date" value={draftFilters.startDate} max={draftFilters.endDate || undefined} onChange={event => setDraftFilters(current => ({ ...current, startDate: event.target.value }))} /></label>
      <label>结束日期 <input type="date" value={draftFilters.endDate} min={draftFilters.startDate || undefined} onChange={event => setDraftFilters(current => ({ ...current, endDate: event.target.value }))} /></label>
      <ActionButton type="submit" className="primary-button">查询</ActionButton>
      {(Object.values(draftFilters).some(Boolean) || Object.values(filters).some(Boolean) || status) && <ActionButton type="button" className="secondary-button" onClick={() => {
        setDraftFilters(emptyFilters); setFilters(emptyFilters); setStatus(''); setOrders(current => ({ ...current, page: 1 }))
      }}>清除筛选</ActionButton>}
    </form>
    {loading ? <div className="order-list" aria-label="正在加载订单">{Array.from({ length: 5 }, (_, index) => <div className="order-card skeleton" key={index} />)}</div>
      : orders.orders.length === 0 ? <p className="empty-state">当前筛选没有订单。</p>
        : <div className="order-list">{orders.orders.map(order => <article className="order-card" key={order.id}><div className="order-heading"><div><h3><ActionButton type="button" className="order-link" onClick={() => onOpen(order.id)}>{order.id}</ActionButton></h3><time dateTime={order.created_at}>{formatDate(order.created_at)}</time></div><span className="order-status">{orderStatus(order)}</span></div><dl><div><dt>金额</dt><dd>{orderAmount(order)}</dd></div><div><dt>项目</dt><dd>{order.items.length} 项</dd></div><div><dt>收货地址</dt><dd>{order.shipping_address || '未提供'}</dd></div></dl></article>)}</div>}
    <Pagination label="订单分页" page={orders.page} pageSize={orders.pageSize} total={orders.total} loading={loading} onPageChange={value => setOrders(current => ({ ...current, page: value }))} onPageSizeChange={value => setOrders(current => ({ ...current, page: 1, pageSize: value }))} />
  </section>
}
