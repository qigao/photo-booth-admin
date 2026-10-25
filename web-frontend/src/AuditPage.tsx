import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeAuditResponse, type AuditLog, type AuditResponse } from './audit'
import { useModalDialog } from './useModalDialog'

type AuditPageProps = { client: ApiClient; canRead: boolean }
const emptyResponse: AuditResponse = { logs: [], total: 0, page: 1, pageSize: 20 }

export function AuditPage({ client, canRead }: AuditPageProps) {
  const [response, setResponse] = useState(emptyResponse)
  const [filters, setFilters] = useState({ actorId: '', action: '', target: '', outcome: '', from: '', to: '' })
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [detail, setDetail] = useState<AuditLog | null>(null)
  const detailModal = useModalDialog(Boolean(detail), () => setDetail(null))

  useEffect(() => {
    if (!canRead) { setLoading(false); return }
    let cancelled = false
    setLoading(true)
    setError('')
    const query = new URLSearchParams({ page: String(page), page_size: String(response.pageSize) })
    if (filters.actorId.trim()) query.set('user_id', filters.actorId.trim())
    if (filters.action.trim()) query.set('action', filters.action.trim())
    if (filters.target.trim()) query.set('resource', filters.target.trim())
    if (filters.outcome.trim()) query.set('status', filters.outcome.trim())
    if (filters.from) query.set('start_date', filters.from)
    if (filters.to) query.set('end_date', filters.to)
    client.get<unknown>(`/api/v1/security/audit?${query}`).then(payload => { if (!cancelled) setResponse(normalizeAuditResponse(payload)) }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError && cause.status === 403 ? '当前角色没有审计记录查看权限。' : '审计记录暂不可用，请稍后重试。')
    }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [canRead, client, filters, page, response.pageSize])

  if (!canRead) return <section className="page-panel" aria-labelledby="audit-title"><div className="section-heading"><div><p className="eyebrow">平台记录</p><h2 id="audit-title">审计记录</h2></div></div><p className="empty-state">当前角色没有审计记录查看权限。</p></section>
  const pageCount = Math.max(1, Math.ceil(response.total / response.pageSize))
  const updateFilter = (key: keyof typeof filters, value: string) => { setFilters(current => ({ ...current, [key]: value })); setPage(1) }
  const activeFilterCount = Object.values(filters).filter(Boolean).length
  return <section className="page-panel" aria-labelledby="audit-title" aria-busy={loading}>
    <header className="compact-page-heading"><div><p className="eyebrow">平台记录</p><h2 id="audit-title">审计记录</h2></div><span className="record-count">共 {response.total} 条</span></header>
    <details className="audit-filter-disclosure"><summary>筛选记录{activeFilterCount > 0 && <span>{activeFilterCount}</span>}</summary><div className="audit-filters"><label>操作人 ID<input className="filter-input" value={filters.actorId} onChange={event => updateFilter('actorId', event.target.value)} /></label><label>操作<input className="filter-input" value={filters.action} onChange={event => updateFilter('action', event.target.value)} /></label><label>对象<input className="filter-input" value={filters.target} onChange={event => updateFilter('target', event.target.value)} /></label><label>结果<input className="filter-input" value={filters.outcome} onChange={event => updateFilter('outcome', event.target.value)} /></label><label>开始日期<input className="filter-input" type="date" value={filters.from} onChange={event => updateFilter('from', event.target.value)} /></label><label>结束日期<input className="filter-input" type="date" value={filters.to} onChange={event => updateFilter('to', event.target.value)} /></label><ActionButton className="secondary-button" type="button" onClick={() => { setFilters({ actorId: '', action: '', target: '', outcome: '', from: '', to: '' }); setPage(1) }}>重置</ActionButton></div></details>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="device-table-skeleton skeleton" aria-label="正在加载审计记录" /> : response.logs.length === 0 ? <p className="empty-state">没有符合当前筛选条件的审计记录。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">筛选后的审计记录</caption><thead><tr><th scope="col">时间（UTC）</th><th scope="col">操作人</th><th scope="col">操作</th><th scope="col">对象</th><th scope="col">结果</th><th scope="col"><span className="sr-only">详情</span></th></tr></thead><tbody>{response.logs.map(log => <tr key={log.id}><td>{log.createdAt ? new Date(log.createdAt).toISOString() : '—'}</td><td><strong>{log.actorLabel}</strong><small>{log.actorId || '—'}</small></td><td>{log.action}</td><td>{log.target}</td><td><span className={`trace-direction ${log.outcome === 'success' ? 'inbound' : 'outbound'}`}>{log.outcome}</span></td><td><ActionButton className="text-button" type="button" onClick={event => { detailModal.rememberTrigger(event.currentTarget); setDetail(log) }}>查看详情</ActionButton></td></tr>)}</tbody></table></div>}
    <nav className="pagination" aria-label="审计记录分页"><ActionButton className="secondary-button" type="button" disabled={loading || page <= 1} onClick={() => setPage(current => current - 1)}>上一页</ActionButton><span>第 {page} / {pageCount} 页</span><ActionButton className="secondary-button" type="button" disabled={loading || page >= pageCount} onClick={() => setPage(current => current + 1)}>下一页</ActionButton></nav>
    {detail && <div className="dialog-backdrop" role="presentation"><dialog ref={detailModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="audit-detail-title"><div className="dialog-heading"><div><p className="eyebrow">AUDIT EVENT</p><h3 id="audit-detail-title">审计记录详情</h3></div><ActionButton className="text-button" type="button" onClick={() => setDetail(null)} aria-label="关闭审计记录详情">×</ActionButton></div><dl className="record-detail-list"><div><dt>记录 ID</dt><dd><code>{detail.id}</code></dd></div><div><dt>时间（UTC）</dt><dd>{detail.createdAt ? new Date(detail.createdAt).toISOString() : '—'}</dd></div><div><dt>操作人</dt><dd>{detail.actorLabel}<small>{detail.actorId || '—'}</small></dd></div><div><dt>操作</dt><dd>{detail.action}</dd></div><div><dt>对象</dt><dd>{detail.target}</dd></div><div><dt>结果</dt><dd><span className={`trace-direction ${detail.outcome === 'success' ? 'inbound' : 'outbound'}`}>{detail.outcome}</span></dd></div></dl><div className="dialog-actions"><ActionButton className="primary-button" type="button" onClick={() => setDetail(null)}>关闭</ActionButton></div></dialog></div>}
  </section>
}
