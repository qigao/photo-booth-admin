import { ActionButton } from './ActionButton'
import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { normalizeUsersResponse, createPasswordResetPayload, createUserPayload, usernameFromStoredIdentifier, userRole, type ManagedUser, type UserForm } from './users'
import { Pagination } from './PaginationControl'
import { collectAllPages, paginatedPath, paginationMeta } from './pagination'
import { useModalDialog } from './useModalDialog'
import { MemberWechatBinding } from './MemberWechatBinding'

type UsersPageProps = {
  client: ApiClient
  canRead: boolean
  canManage: boolean
  isPlatformAdmin: boolean
}

type RoleDialog = { user: ManagedUser; role: string }
type PasswordDialog = { user: ManagedUser; password: string; confirmation: string }

const managedRoles = [
  { value: 'admin', label: '管理员' },
  { value: 'accountant', label: '财务' },
  { value: 'printer_store', label: '打印机' },
  { value: 'operations', label: '运维' },
]

function emptyForm(): UserForm {
  return { username: '', password: '', role: 'printer_store', contactName: '', phone: '', targetOperatorId: '' }
}

export function UsersPage({ client, canRead, canManage, isPlatformAdmin }: UsersPageProps) {
  const [users, setUsers] = useState<ManagedUser[]>([])
  const [operators, setOperators] = useState<Operator[]>([])
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [dialog, setDialog] = useState(false)
  const [roleDialog, setRoleDialog] = useState<RoleDialog | null>(null)
  const [passwordDialog, setPasswordDialog] = useState<PasswordDialog | null>(null)
  const [wechatBinding, setWechatBinding] = useState<{ member: ManagedUser; trigger: HTMLButtonElement } | null>(null)
  const [form, setForm] = useState<UserForm>(emptyForm)
  const [saving, setSaving] = useState(false)
  const [roleSaving, setRoleSaving] = useState(false)
  const [passwordSaving, setPasswordSaving] = useState(false)
  const [passwordError, setPasswordError] = useState('')
  const [notice, setNotice] = useState('')
  const createModal = useModalDialog(dialog, () => { if (!saving) setDialog(false) })
  const roleModal = useModalDialog(Boolean(roleDialog), () => { if (!roleSaving) setRoleDialog(null) })
  const passwordModal = useModalDialog(Boolean(passwordDialog), () => { if (!passwordSaving) setPasswordDialog(null) })
  const roleOptions = managedRoles.filter(role => isPlatformAdmin || role.value === 'printer_store' || role.value === 'operations')

  const loadUsers = async () => {
    if (!canRead) {
      setLoading(false)
      return
    }
    setLoading(true)
    setError('')
    try {
      const [usersResponse, operatorsResponse] = await Promise.all([
        client.get<unknown>(paginatedPath(isPlatformAdmin ? '/api/v1/auth/all-users' : '/api/v1/auth/users', page, pageSize)),
        isPlatformAdmin ? collectAllPages((operatorPage, size) => client.get<unknown>(paginatedPath('/api/v1/operator/distributors', operatorPage, size)), normalizeOperatorsResponse) : Promise.resolve(null),
      ])
      const values = normalizeUsersResponse(usersResponse)
      setUsers(values)
      setTotal(paginationMeta(usersResponse, values.length).total)
      if (operatorsResponse) setOperators(operatorsResponse)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '成员列表暂不可用，请稍后重试')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void loadUsers() }, [canRead, client, isPlatformAdmin, page, pageSize])

  const openCreate = () => {
    setForm(emptyForm())
    setDialog(true)
  }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true)
    setError('')
    try {
      await client.post('/api/v1/auth/users', createUserPayload(form))
      setDialog(false)
      await loadUsers()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '成员创建失败，请稍后重试')
    } finally {
      setSaving(false)
    }
  }

  const updateRole = async (user: ManagedUser, role: string) => {
    setError('')
    setRoleSaving(true)
    try {
      const response = await client.patch<unknown>(`/api/v1/auth/users/${encodeURIComponent(user.id)}/role`, { role })
      const hasSyncWarning = typeof response === 'object' && response !== null && 'principal_sync_errors' in response
      setRoleDialog(null)
      await loadUsers()
      if (hasSyncWarning) setError('角色已更新，但 MQTT 权限同步仍待重试；旧权限已撤销。')
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '角色更新失败，请稍后重试')
    } finally {
      setRoleSaving(false)
    }
  }

  const resetPassword = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!passwordDialog) return
    if (passwordDialog.password !== passwordDialog.confirmation) {
      setPasswordError('两次输入的密码不一致')
      return
    }
    setPasswordSaving(true)
    setPasswordError('')
    setNotice('')
    try {
      await client.patch(`/api/v1/auth/users/${encodeURIComponent(passwordDialog.user.id)}`, createPasswordResetPayload(passwordDialog.password))
      setNotice(`${passwordDialog.user.username} 的密码已重置`)
      setPasswordDialog(null)
    } catch (cause) {
      setPasswordError(cause instanceof ApiError ? cause.message : '密码重置失败，请稍后重试')
    } finally {
      setPasswordSaving(false)
    }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="users-title"><div className="section-heading"><div><p className="eyebrow">TEAM</p><h2 id="users-title">成员</h2></div></div><p className="empty-state">当前角色没有成员查看权限。</p></section>

  return <section className="page-panel" aria-labelledby="users-title" aria-busy={loading || saving || roleSaving || passwordSaving}>
    <header className="page-heading"><div><p className="eyebrow">TEAM & ACCESS</p><h2 id="users-title">成员</h2><p className="page-description">使用用户名管理后台账号；邮箱不是登录凭据。这里只显示归属于运营商的成员账号。</p></div>{canManage && <ActionButton ref={createModal.triggerRef} className="primary-button" type="button" onClick={openCreate}>创建成员</ActionButton>}</header>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <p className={notice ? 'save-status' : 'sr-only'} role="status">{notice}</p>
    {loading ? <div className="user-list" aria-label="正在加载成员列表">{Array.from({ length: 4 }, (_, index) => <div className="user-card skeleton" key={index} />)}</div>
      : users.length === 0 ? <p className="empty-state">当前没有可显示的成员。</p>
        : <div className="user-table-wrap"><table className="user-table"><caption>成员账号列表</caption><thead><tr><th scope="col">用户名</th><th scope="col">角色</th>{isPlatformAdmin && <th scope="col">运营商</th>}<th scope="col">联系人</th><th scope="col">创建时间</th>{canManage && <th scope="col">操作</th>}</tr></thead><tbody>{users.map(user => <tr key={user.id}><td><strong>{user.username}</strong><small>{user.id}</small></td><td>{canManage && roleOptions.some(role => role.value === user.role) ? <ActionButton type="button" className="secondary-button" aria-label={`修改 ${user.username} 的角色`} onClick={event => { roleModal.rememberTrigger(event.currentTarget); setRoleDialog({ user, role: user.role }) }}>{roleOptions.find(role => role.value === user.role)?.label ?? userRole(user)}</ActionButton> : <span className="role-badge">{userRole(user)}</span>}</td>{isPlatformAdmin && <td>{operators.find(operator => operator.id === user.operator_id)?.name ?? user.operator_id ?? '未分配'}</td>}<td>{[user.contact_name, user.phone].filter(Boolean).join(' · ') || '未提供'}</td><td>{user.created_at ? new Date(user.created_at).toLocaleString() : '时间未知'}</td>{canManage && <td><ActionButton className="text-button" type="button" onClick={event => { passwordModal.rememberTrigger(event.currentTarget); setPasswordError(''); setNotice(''); setPasswordDialog({ user, password: '', confirmation: '' }) }}>重置密码</ActionButton>{user.operator_id && ['admin', 'operations', 'printer_store'].includes(user.role) && <ActionButton className="text-button" type="button" onClick={event => { setNotice(''); setWechatBinding({ member: user, trigger: event.currentTarget }) }}>绑定微信</ActionButton>}</td>}</tr>)}</tbody></table></div>}
    <Pagination label="成员列表分页" page={page} pageSize={pageSize} total={total} loading={loading} onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />

    {wechatBinding && <MemberWechatBinding client={client} member={wechatBinding.member} trigger={wechatBinding.trigger}
      onClose={() => setWechatBinding(null)} onBound={name => { setWechatBinding(null); setNotice(`已绑定微信：${name}`) }} />}

    {dialog && <div className="dialog-backdrop" role="presentation"><dialog ref={createModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="user-dialog-title" aria-busy={saving}><div className="dialog-heading"><h3 id="user-dialog-title">创建成员</h3><ActionButton className="text-button" type="button" onClick={() => setDialog(false)} disabled={saving} aria-label="关闭成员表单">×</ActionButton></div><p>设置成员的用户名、密码和角色。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="settings-form compact-form" onSubmit={submit}>
      <label>用户名<input required maxLength={80} pattern="[a-zA-Z0-9][a-zA-Z0-9._-]*" autoComplete="username" value={form.username} onChange={event => setForm(current => ({ ...current, username: event.target.value }))} /></label>
      <label>初始密码<input required minLength={8} type="password" autoComplete="new-password" value={form.password} onChange={event => setForm(current => ({ ...current, password: event.target.value }))} /></label>
      <label>角色<select value={form.role} onChange={event => setForm(current => ({ ...current, role: event.target.value }))}>{roleOptions.map(role => <option value={role.value} key={role.value}>{role.label}</option>)}</select></label>
      {isPlatformAdmin && <label>运营商<select required value={form.targetOperatorId} onChange={event => setForm(current => ({ ...current, targetOperatorId: event.target.value }))}><option value="">请选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
      <label>联系人<input required={form.role === 'printer_store'} maxLength={120} value={form.contactName} onChange={event => setForm(current => ({ ...current, contactName: event.target.value }))} /></label>
      <label>联系电话<input required={form.role === 'printer_store'} maxLength={40} value={form.phone} onChange={event => setForm(current => ({ ...current, phone: event.target.value }))} /></label>
      <div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setDialog(false)} disabled={saving}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={saving}>{saving ? '保存中…' : '保存'}</ActionButton></div>
    </form></dialog></div>}
    {roleDialog && <div className="dialog-backdrop" role="presentation"><dialog ref={roleModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="role-dialog-title" aria-busy={roleSaving}><div className="dialog-heading"><h3 id="role-dialog-title">确认角色修改</h3><ActionButton className="text-button" type="button" onClick={() => setRoleDialog(null)} disabled={roleSaving} aria-label="关闭角色修改">×</ActionButton></div><p>修改 <strong>{roleDialog.user.username}</strong> 的后台角色会立即刷新 HTTP 和实时权限。已有 MQTT 身份会先撤销，再同步新角色。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="settings-form compact-form" onSubmit={event => { event.preventDefault(); void updateRole(roleDialog.user, roleDialog.role) }}><label>新角色<select value={roleDialog.role} onChange={event => setRoleDialog(current => current ? { ...current, role: event.target.value } : current)} disabled={roleSaving}>{roleOptions.map(role => <option value={role.value} key={role.value}>{role.label}</option>)}</select></label><div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setRoleDialog(null)} disabled={roleSaving}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={roleSaving || roleDialog.role === roleDialog.user.role}>{roleSaving ? '保存中…' : '确认修改'}</ActionButton></div></form></dialog></div>}
    {passwordDialog && <div className="dialog-backdrop" role="presentation"><dialog ref={passwordModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="password-dialog-title" aria-busy={passwordSaving}><div className="dialog-heading"><h3 id="password-dialog-title">重置 {passwordDialog.user.username} 的密码</h3><ActionButton className="text-button" type="button" onClick={() => setPasswordDialog(null)} disabled={passwordSaving} aria-label="关闭密码重置">×</ActionButton></div>{passwordError && <p id="password-reset-error" className="inline-error" role="alert">{passwordError}</p>}<form className="settings-form compact-form" onSubmit={event => void resetPassword(event)}><label>新密码<input required minLength={8} type="password" autoComplete="new-password" value={passwordDialog.password} aria-invalid={Boolean(passwordError)} aria-describedby={passwordError ? 'password-reset-error' : undefined} onChange={event => setPasswordDialog(current => current ? { ...current, password: event.target.value } : current)} /></label><label>确认新密码<input required minLength={8} type="password" autoComplete="new-password" value={passwordDialog.confirmation} aria-invalid={Boolean(passwordError)} aria-describedby={passwordError ? 'password-reset-error' : undefined} onChange={event => setPasswordDialog(current => current ? { ...current, confirmation: event.target.value } : current)} /></label><div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setPasswordDialog(null)} disabled={passwordSaving}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={passwordSaving}>{passwordSaving ? '保存中…' : '重置密码'}</ActionButton></div></form></dialog></div>}
  </section>
}
