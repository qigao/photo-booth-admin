import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import { useOperatorScope } from './OperatorScopeContext'

type Permission = { tenant_id: string; role: string; resource: string; can_read: boolean; can_manage: boolean }
const roleLabels: Record<string, string> = { admin: '管理员', accountant: '财务', printer_store: '打印机', operations: '运维' }
const resourceLabels: Record<string, string> = { overview: '概览', devices: '设备', printer: '打印机', operations: '运维', supplies: '耗材', orders: '订单', finance: '财务', users: '成员', settings: '设置' }

export function PermissionsPage({ client, isPlatformAdmin }: { client: ApiClient; isPlatformAdmin: boolean }) {
  const { operatorId } = useOperatorScope()
  const query = isPlatformAdmin ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''
  const [roles, setRoles] = useState<string[]>([]), [resources, setResources] = useState<string[]>([]), [items, setItems] = useState<Permission[]>([])
  const [loading, setLoading] = useState(true), [saving, setSaving] = useState(false), [error, setError] = useState(''), [saved, setSaved] = useState(false)
  useEffect(() => {
    if (isPlatformAdmin && !operatorId) { setLoading(false); return }
    let cancelled = false
    setLoading(true); setError(''); setSaved(false)
    client.get<{ roles: string[]; resources: string[]; items: Permission[] }>(`/api/v1/operator/permissions${query}`).then(matrix => {
      if (!cancelled) { setRoles(matrix.roles || []); setResources(matrix.resources || []); setItems(matrix.items || []) }
    }).catch(cause => { if (!cancelled) setError(cause instanceof Error ? cause.message : '读取权限失败') }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [client, query, operatorId, isPlatformAdmin])
  const itemAt = (role: string, resource: string) => items.find(item => item.role === role && item.resource === resource)
  const toggle = (role: string, resource: string, manage: boolean) => { setSaved(false); setItems(current => current.map(item => item.role === role && item.resource === resource ? { ...item, can_read: manage ? true : !item.can_read, can_manage: manage ? !item.can_manage : item.can_manage && !item.can_read } : item)) }
  const save = async () => {
    setSaving(true); setSaved(false); setError('')
    try { await client.put(`/api/v1/operator/permissions${query}`, { items }); setSaved(true) }
    catch (cause) { setError(cause instanceof Error ? cause.message : '保存权限失败') }
    finally { setSaving(false) }
  }
  if (isPlatformAdmin && !operatorId) return <section className="page-panel"><h2>权限管理</h2><p>请先在左侧选择一个运营商。</p></section>
  return <section className="page-panel" aria-busy={loading || saving}><div className="page-heading"><div><h2>权限管理</h2><p className="page-description">按角色设置读取和管理权限。</p></div><ActionButton type="button" className="primary-button" disabled={loading || saving || items.length === 0} onClick={() => void save()}>保存</ActionButton></div>{error && <p role="alert" className="inline-error">{error}</p>}{saved && <p role="status">权限已保存。</p>}<section className='detail-card'><h3>权限矩阵</h3>{loading ? <div className='settings-skeleton skeleton' /> : <div className='table-scroll'><table className='legacy-table permissions-matrix'>
        <caption className='sr-only'>角色权限矩阵</caption>
        <thead><tr><th scope='col'>功能</th>{roles.map(role => <th scope='col' key={role}>{roleLabels[role] || role}</th>)}</tr></thead>
        <tbody>{resources.map(resource => <tr key={resource}>
          <th scope='row'>{resourceLabels[resource] || resource}</th>
          {roles.map(role => {
            const item = itemAt(role, resource)
            return <td key={role}>{item && <div className='permission-cell'>
              <label><input type='checkbox' aria-label={`${roleLabels[role] || role} · ${resourceLabels[resource] || resource} · 读取`} disabled={saving} checked={item.can_read} onChange={() => toggle(role, resource, false)} />读取</label>
              <label><input type='checkbox' aria-label={`${roleLabels[role] || role} · ${resourceLabels[resource] || resource} · 管理`} disabled={saving} checked={item.can_manage} onChange={() => toggle(role, resource, true)} />管理</label>
            </div>}</td>
          })}
        </tr>)}</tbody>
      </table></div>}</section></section>
}
