import { ActionButton } from './ActionButton'
import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { collectAllPages, paginatedPath } from './pagination'
import { normalizeUsersResponse, userRole, type ManagedUser } from './users'
import { useModalDialog } from './useModalDialog'
import { Pagination } from './PaginationControl'

type BindingStatus = 'pending' | 'approved' | 'rejected'
type BindingRequest = { id: string; issuer: string; display_name?: string; status: BindingStatus; user_id?: string; tenant_id?: string; reviewed_by?: string; review_reason?: string; created_at?: string; reviewed_at?: string }

type FieldWechatBindingsPageProps = { client: ApiClient; isPlatformAdmin: boolean }

const statusLabels: Record<BindingStatus, string> = { pending: '待处理', approved: '已批准', rejected: '已拒绝' }

export function FieldWechatBindingsPage({ client, isPlatformAdmin }: FieldWechatBindingsPageProps) {
  const [status, setStatus] = useState<BindingStatus>('pending')
  const [requests, setRequests] = useState<BindingRequest[]>([])
  const [users, setUsers] = useState<ManagedUser[]>([])
  const [selected, setSelected] = useState<BindingRequest | null>(null)
  const [selectedUser, setSelectedUser] = useState('')
  const [reason, setReason] = useState('')
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [total, setTotal] = useState(0)
  const loadVersion = useRef(0)
  const modal = useModalDialog(Boolean(selected), () => { if (!saving) setSelected(null) })
  const operatorUsers = useMemo(() => users.filter(user => ['admin', 'operations', 'printer_store'].includes(user.role) &&
    (!selected?.tenant_id || selected.tenant_id === user.operator_id)), [users, selected?.tenant_id])

  const load = async () => {
    const version = ++loadVersion.current
    setLoading(true)
    setError('')
    try {
      const [bindingResponse, userValues] = await Promise.all([
        client.get<{ items: BindingRequest[]; total: number }>(`/api/v1/tenant/field/wechat-bindings?status=${status}&page=${page}&page_size=${pageSize}`),
        collectAllPages((page, pageSize) => client.get<unknown>(paginatedPath(isPlatformAdmin ? '/api/v1/auth/all-users' : '/api/v1/auth/users', page, pageSize)), normalizeUsersResponse),
      ])
      if (version !== loadVersion.current) return
      setRequests(bindingResponse.items)
      setTotal(bindingResponse.total)
      setUsers(userValues)
    } catch (cause) {
      if (version === loadVersion.current) setError(cause instanceof ApiError ? cause.message : '现场账号绑定申请暂不可用，请稍后重试')
    } finally { if (version === loadVersion.current) setLoading(false) }
  }

  useEffect(() => {
    void load()
    return () => { loadVersion.current++ }
  }, [status, isPlatformAdmin, client, page, pageSize])

  const openApproval = (request: BindingRequest, trigger: HTMLButtonElement) => {
    modal.rememberTrigger(trigger)
    setSelected(request)
    setSelectedUser(request.user_id ?? '')
    setReason('')
  }

  const approve = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!selected || !selectedUser) return
    setSaving(true)
    setError('')
    try {
      await client.post(`/api/v1/tenant/field/wechat-bindings/${encodeURIComponent(selected.id)}/approve`, { user_id: selectedUser, reason: reason.trim() })
      setSelected(null)
      await load()
    } catch (cause) { setError(cause instanceof ApiError ? cause.message : '批准现场账号绑定失败，请稍后重试') } finally { setSaving(false) }
  }

  const reject = async (request: BindingRequest) => {
    if (!window.confirm('确定拒绝这条运维账号绑定申请吗？')) return
    setSaving(true)
    setError('')
    try { await client.post(`/api/v1/tenant/field/wechat-bindings/${encodeURIComponent(request.id)}/reject`, { reason: '管理员拒绝' }); await load() }
    catch (cause) { setError(cause instanceof ApiError ? cause.message : '拒绝现场账号绑定失败，请稍后重试') }
    finally { setSaving(false) }
  }

  return <section className="page-panel" aria-labelledby="field-wechat-bindings-title" aria-busy={loading || saving}>
    <header className="page-heading"><div><p className="eyebrow">FIELD ACCESS</p><h2 id="field-wechat-bindings-title">现场用户</h2><p className="page-description">绑定微信或支付宝身份到已有现场运维账号。</p></div><ActionButton type="button" className="secondary-button" onClick={() => void load()} disabled={loading || saving}>刷新</ActionButton></header>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="workspace-tabs" role="tablist" aria-label="现场账号绑定申请状态">{(['pending', 'approved', 'rejected'] as BindingStatus[]).map(value => <ActionButton key={value} type="button" role="tab" aria-selected={status === value} className={status === value ? 'active' : ''} onClick={() => { setStatus(value); setPage(1) }}>{statusLabels[value]}</ActionButton>)}</div>
    {loading ? <div className="user-list" aria-label="正在加载绑定申请"><div className="user-card skeleton" /><div className="user-card skeleton" /></div> : requests.length === 0 ? <p className="empty-state">当前没有{statusLabels[status]}的现场账号绑定申请。</p> : <div className="table-scroll"><table className="user-table"><caption>运维账号绑定申请列表</caption><thead><tr><th scope="col">平台身份</th><th scope="col">申请时间</th><th scope="col">状态</th><th scope="col">处理</th></tr></thead><tbody>{requests.map(request => <tr key={request.id}><td><strong>{request.issuer}</strong><small>{request.display_name || '未填写显示名'}</small><small>{request.id}</small></td><td>{request.created_at ? new Date(request.created_at).toLocaleString('zh-CN') : '时间未知'}</td><td><span className="role-badge">{statusLabels[request.status]}</span></td><td className="table-actions">{status === 'pending' ? <><ActionButton type="button" className="primary-button" onClick={event => openApproval(request, event.currentTarget)} disabled={saving}>批准并绑定</ActionButton><ActionButton type="button" className="text-button" onClick={() => void reject(request)} disabled={saving}>拒绝</ActionButton></> : <span>{request.user_id ? `用户 ${request.user_id}` : request.review_reason || '—'}</span>}</td></tr>)}</tbody></table></div>}
    <Pagination label="现场账号绑定申请分页" page={page} pageSize={pageSize} total={total} loading={loading || saving}
      onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />
    {selected && <div className="dialog-backdrop" role="presentation"><dialog ref={modal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="field-wechat-approve-title" aria-busy={saving}><div className="dialog-heading"><div><p className="eyebrow">FIELD ACCESS</p><h3 id="field-wechat-approve-title">批准现场账号绑定</h3></div><ActionButton type="button" className="text-button" onClick={() => setSelected(null)} disabled={saving} aria-label="关闭现场账号绑定审批">×</ActionButton></div><p>平台身份 <code>{selected.display_name || selected.id}</code> 将绑定到所选运维账号。</p><form className="settings-form compact-form" onSubmit={approve}><label htmlFor="field-wechat-user">运维账号<select id="field-wechat-user" required value={selectedUser} onChange={event => setSelectedUser(event.target.value)}><option value="">请选择已有运维账号</option>{operatorUsers.map(user => <option value={user.id} key={user.id}>{user.username} · {userRole(user)}{user.operator_id ? ` · ${user.operator_id}` : ''}</option>)}</select></label><label className="field-wide" htmlFor="field-wechat-reason">备注（可选）<textarea id="field-wechat-reason" rows={3} maxLength={1000} value={reason} onChange={event => setReason(event.target.value)} /></label><div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={() => setSelected(null)} disabled={saving}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={saving || !selectedUser}>{saving ? '处理中…' : '批准并绑定'}</ActionButton></div></form></dialog></div>}
  </section>
}
