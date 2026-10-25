import { ActionButton } from './ActionButton'
import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { createEmptyOperatorForm, createOperatorPayload, normalizeOperatorsResponse, type Operator, type OperatorForm } from './operators'
import { Pagination } from './PaginationControl'
import { paginatedPath, paginationMeta } from './pagination'
import { useModalDialog } from './useModalDialog'

type OperatorsPageProps = { client: ApiClient; canManage: boolean }

const statusLabel: Record<string, string> = { active: '启用', suspended: '已暂停', cancelled: '已取消' }

function emptyFormFor(operator?: Operator): OperatorForm {
  if (!operator) return createEmptyOperatorForm()
  return {
    name: operator.name, slug: operator.slug, regionId: operator.region_id, groupId: operator.group_id,
    description: operator.description, billingPlan: operator.billing_plan || 'starter', subscriptionStatus: operator.subscription_status || 'active',
    ownerUsername: '', ownerPassword: '',
  }
}

export function OperatorsPage({ client, canManage }: OperatorsPageProps) {
  const [operators, setOperators] = useState<Operator[]>([])
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [dialog, setDialog] = useState<'create' | 'edit' | null>(null)
  const [editing, setEditing] = useState<Operator | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<Operator | null>(null)
  const [form, setForm] = useState<OperatorForm>(createEmptyOperatorForm)
  const [saving, setSaving] = useState(false)
  const operatorModal = useModalDialog(Boolean(dialog), () => { if (!saving) setDialog(null) })
  const deleteModal = useModalDialog(Boolean(deleteTarget), () => { if (!saving) setDeleteTarget(null) })

  const loadOperators = async () => {
    if (!canManage) {
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    try {
      const response = await client.get<unknown>(paginatedPath('/api/v1/operator/distributors', page, pageSize))
      const values = normalizeOperatorsResponse(response)
      setOperators(values)
      setTotal(paginationMeta(response, values.length).total)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '运营商列表暂不可用，请稍后重试')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void loadOperators() }, [canManage, client, page, pageSize])

  const openCreate = () => {
    setEditing(null)
    setForm(createEmptyOperatorForm())
    setDialog('create')
  }

  const openEdit = (operator: Operator) => {
    setEditing(operator)
    setForm(emptyFormFor(operator))
    setDialog('edit')
  }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true)
    setError('')
    try {
      if (dialog === 'create') await client.post('/api/v1/operator/distributors', createOperatorPayload(form))
      else if (editing) await client.put(`/api/v1/operator/distributors/${encodeURIComponent(editing.id)}`, createOperatorPayload(form))
      setDialog(null)
      await loadOperators()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '运营商保存失败，请稍后重试')
    } finally {
      setSaving(false)
    }
  }

  const remove = async () => {
    if (!deleteTarget) return
    setError('')
    setSaving(true)
    try {
      await client.delete(`/api/v1/operator/distributors/${encodeURIComponent(deleteTarget.id)}`)
      setDeleteTarget(null)
      await loadOperators()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '运营商删除失败，请先处理关联数据')
    } finally {
      setSaving(false)
    }
  }

  if (!canManage) return <section className="page-panel" aria-labelledby="operators-title"><div className="section-heading"><div><p className="eyebrow">OPERATOR ADMINISTRATION</p><h2 id="operators-title">运营商管理</h2></div></div><p className="empty-state">当前角色没有运营商管理权限。</p></section>

  return <section className="page-panel" aria-labelledby="operators-title" aria-busy={loading || saving}>
    <header className="page-heading"><div><p className="eyebrow">OPERATOR ADMINISTRATION</p><h2 id="operators-title">运营商管理</h2><p className="page-description">创建独立运营商空间，并管理其范围、套餐和状态。运营商管理员使用用户名登录。</p></div><ActionButton ref={operatorModal.triggerRef} className="primary-button" type="button" onClick={openCreate}>创建运营商</ActionButton></header>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="operator-table-skeleton skeleton" aria-label="正在加载运营商列表" /> : operators.length === 0 ? <p className="empty-state">还没有运营商，先创建一个运营商空间。</p> : <div className="table-scroll"><table className="legacy-table operator-table"><caption className="sr-only">运营商工作空间列表</caption><thead><tr><th scope="col">运营商</th><th scope="col">范围</th><th scope="col">状态</th><th scope="col">账号</th><th scope="col">设备</th><th scope="col">操作</th></tr></thead><tbody>{operators.map(operator => <tr key={operator.id}><th scope="row"><strong>{operator.name}</strong><small>{operator.slug}</small></th><td>{[operator.region_id, operator.group_id].filter(Boolean).join(' · ') || '未配置'}</td><td><span className="status-badge online">{statusLabel[operator.subscription_status] ?? (operator.subscription_status || '未知')}</span><small>{operator.billing_plan || '未设置套餐'}</small></td><td>{operator.user_count}</td><td>{operator.station_count}</td><td><div className="table-actions"><ActionButton className="text-button" type="button" onClick={event => { operatorModal.rememberTrigger(event.currentTarget); openEdit(operator) }}>编辑</ActionButton><ActionButton className="text-button danger-text" type="button" onClick={event => { deleteModal.rememberTrigger(event.currentTarget); setDeleteTarget(operator) }} disabled={saving}>删除</ActionButton></div></td></tr>)}</tbody></table></div>}
    <p className="inline-info">运营商绑定二维码（张贴后现场人员可用运维小程序绑定微信）：</p><div className="qr-list">{operators.map(operator => <details key={operator.id}><summary>{operator.name} · 运维绑定码</summary><code className="qr-payload">frame://operator?operator_id={operator.id}</code></details>)}</div>
    <Pagination label="运营商列表分页" page={page} pageSize={pageSize} total={total} loading={loading} onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />

    {dialog && <div className="dialog-backdrop" role="presentation"><dialog ref={operatorModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="operator-dialog-title" aria-busy={saving}><div className="dialog-heading"><h3 id="operator-dialog-title">{dialog === 'create' ? '创建运营商' : '编辑运营商'}</h3><ActionButton className="text-button" type="button" onClick={() => setDialog(null)} disabled={saving} aria-label="关闭运营商表单">×</ActionButton></div><p>{dialog === 'create' ? '为运营商创建独立工作空间和首个管理员账号。' : '范围字段创建后不可修改，其他设置可更新。'}</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="settings-form compact-form" onSubmit={submit}>
      <label>运营商名称<input required maxLength={120} value={form.name} onChange={event => setForm(current => ({ ...current, name: event.target.value }))} /></label>
      <label>运营商标识<input required maxLength={80} pattern="[a-z0-9][a-z0-9-]*" value={form.slug} onChange={event => setForm(current => ({ ...current, slug: event.target.value }))} placeholder="frame-studio" /></label>
      <label>区域标识<input required maxLength={255} disabled={dialog === 'edit'} value={form.regionId} onChange={event => setForm(current => ({ ...current, regionId: event.target.value }))} /></label>
      <label>分组标识<input required maxLength={255} disabled={dialog === 'edit'} value={form.groupId} onChange={event => setForm(current => ({ ...current, groupId: event.target.value }))} /></label>
      <label className="field-wide">描述<textarea rows={3} maxLength={500} value={form.description} onChange={event => setForm(current => ({ ...current, description: event.target.value }))} /></label>
      <label>套餐<select value={form.billingPlan} onChange={event => setForm(current => ({ ...current, billingPlan: event.target.value }))}><option value="starter">Starter</option><option value="pro">Pro</option><option value="enterprise">Enterprise</option></select></label>
      <label>订阅状态<select value={form.subscriptionStatus} onChange={event => setForm(current => ({ ...current, subscriptionStatus: event.target.value }))}><option value="active">启用</option><option value="suspended">暂停</option><option value="cancelled">取消</option></select></label>
      {dialog === 'create' && <><label>管理员用户名<input required maxLength={80} pattern="[a-zA-Z0-9][a-zA-Z0-9._-]*" autoComplete="username" value={form.ownerUsername} onChange={event => setForm(current => ({ ...current, ownerUsername: event.target.value }))} /></label><label>管理员密码<input required minLength={8} type="password" autoComplete="new-password" value={form.ownerPassword} onChange={event => setForm(current => ({ ...current, ownerPassword: event.target.value }))} /></label></>}
      <div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setDialog(null)} disabled={saving}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={saving}>{saving ? '保存中…' : '保存'}</ActionButton></div>
    </form></dialog></div>}
    {deleteTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={deleteModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="operator-delete-title" aria-busy={saving}><div className="dialog-heading"><h3 id="operator-delete-title">删除运营商</h3><ActionButton className="text-button" type="button" onClick={() => setDeleteTarget(null)} disabled={saving} aria-label="关闭删除确认窗口">×</ActionButton></div><p>确定删除运营商“{deleteTarget.name}”吗？仅无业务数据的运营商可以删除。</p>{error && <p className="inline-error" role="alert">{error}</p>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setDeleteTarget(null)} disabled={saving}>取消</ActionButton><ActionButton className="danger-button" type="button" onClick={() => void remove()} disabled={saving}>{saving ? '删除中…' : '确认删除'}</ActionButton></div></dialog></div>}
  </section>
}
