import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeAuditResponse, type AuditResponse } from './audit'

type AuditPageProps = { client: ApiClient; canRead: boolean }
const emptyResponse: AuditResponse = { logs: [], total: 0, page: 1, pageSize: 20 }

export function AuditPage({ client, canRead }: AuditPageProps) {
  const [response, setResponse] = useState(emptyResponse)
  const [filters, setFilters] = useState({ actorId: '', action: '', target: '', outcome: '', from: '', to: '' })
  const [page, setPage] = useState(1)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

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

  if (!canRead) return <section className="page-panel" aria-labelledby="audit-title"><div className="section-heading"><div><p className="eyebrow">PLATFORM HISTORY</p><h2 id="audit-title">Audit history</h2></div></div><p className="empty-state">当前角色没有审计记录查看权限。</p></section>
  const pageCount = Math.max(1, Math.ceil(response.total / response.pageSize))
  const updateFilter = (key: keyof typeof filters, value: string) => { setFilters(current => ({ ...current, [key]: value })); setPage(1) }
  return <section className="page-panel" aria-labelledby="audit-title" aria-busy={loading}>
    <header className="page-heading"><div><p className="eyebrow">PLATFORM HISTORY</p><h2 id="audit-title">Audit history</h2><p className="page-description">Search recorded workspace activity. Date filters use local calendar days; event times are shown in UTC.</p></div><span>{response.total} matching events</span></header>
    <div className="audit-filters"><label>Actor ID<input className="filter-input" value={filters.actorId} onChange={event => updateFilter('actorId', event.target.value)} /></label><label>Action<input className="filter-input" value={filters.action} onChange={event => updateFilter('action', event.target.value)} /></label><label>Target<input className="filter-input" value={filters.target} onChange={event => updateFilter('target', event.target.value)} /></label><label>Outcome<input className="filter-input" value={filters.outcome} onChange={event => updateFilter('outcome', event.target.value)} /></label><label>From<input className="filter-input" type="date" value={filters.from} onChange={event => updateFilter('from', event.target.value)} /></label><label>To<input className="filter-input" type="date" value={filters.to} onChange={event => updateFilter('to', event.target.value)} /></label><button className="secondary-button" type="button" onClick={() => { setFilters({ actorId: '', action: '', target: '', outcome: '', from: '', to: '' }); setPage(1) }}>Reset</button></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="device-table-skeleton skeleton" aria-label="Loading audit history" /> : response.logs.length === 0 ? <p className="empty-state">No audit events match these filters.</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">Filtered audit events</caption><thead><tr><th scope="col">Time (UTC)</th><th scope="col">Actor</th><th scope="col">Action</th><th scope="col">Target</th><th scope="col">Outcome</th></tr></thead><tbody>{response.logs.map(log => <tr key={log.id}><td>{log.createdAt ? new Date(log.createdAt).toISOString() : '—'}</td><td><strong>{log.actorLabel}</strong><small>{log.actorId || '—'}</small></td><td>{log.action}</td><td>{log.target}</td><td><span className={`trace-direction ${log.outcome === 'success' ? 'inbound' : 'outbound'}`}>{log.outcome}</span></td></tr>)}</tbody></table></div>}
    <nav className="pagination" aria-label="Audit pages"><button className="secondary-button" type="button" disabled={loading || page <= 1} onClick={() => setPage(current => current - 1)}>Previous events</button><span>Page {page} / {pageCount}</span><button className="secondary-button" type="button" disabled={loading || page >= pageCount} onClick={() => setPage(current => current + 1)}>Next events</button></nav>
  </section>
}
