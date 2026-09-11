import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { normalizeUsersResponse, userRole, type ManagedUser } from './users'

type UsersPageProps = { client: ApiClient; canRead: boolean }

export function UsersPage({ client, canRead }: UsersPageProps) {
  const [users, setUsers] = useState<ManagedUser[]>([])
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
    client.get<unknown>('/api/v1/auth/users').then(response => {
      if (!cancelled) setUsers(normalizeUsersResponse(response))
    }).catch(() => {
      if (!cancelled) setError('成员列表暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client])

  if (!canRead) return <section className="page-panel" aria-labelledby="users-title"><div className="section-heading"><div><p className="eyebrow">TEAM</p><h2 id="users-title">成员</h2></div></div><p className="empty-state">当前角色没有成员查看权限。</p></section>

  return <section className="page-panel" aria-labelledby="users-title" aria-busy={loading}>
    <div className="section-heading"><div><p className="eyebrow">TEAM</p><h2 id="users-title">成员</h2></div><span>{users.length} 个账号</span></div>
    <p className="page-description">账号角色由 Go 后端统一管理；此处只展示当前账号可见的成员信息。</p>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="user-list" aria-label="正在加载成员列表">{Array.from({ length: 4 }, (_, index) => <div className="user-card skeleton" key={index} />)}</div>
      : users.length === 0 ? <p className="empty-state">当前没有可显示的成员。</p>
        : <div className="user-table-wrap"><table className="user-table"><caption>成员账号列表</caption><thead><tr><th scope="col">账号</th><th scope="col">角色</th><th scope="col">联系人</th><th scope="col">创建时间</th></tr></thead><tbody>{users.map(user => <tr key={user.id}><td><strong>{user.email}</strong><small>{user.id}</small></td><td><span className="role-badge">{userRole(user)}</span></td><td>{[user.contact_name, user.phone].filter(Boolean).join(' · ') || '未提供'}</td><td>{user.created_at ? new Date(user.created_at).toLocaleString() : '时间未知'}</td></tr>)}</tbody></table></div>}
  </section>
}
