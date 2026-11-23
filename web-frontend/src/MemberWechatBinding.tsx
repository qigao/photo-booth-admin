import { useEffect, useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import type { ApiClient } from './api'
import { Pagination } from './PaginationControl'
import { useModalDialog } from './useModalDialog'
import type { ManagedUser } from './users'

const bindingPath = '/api/v1/tenant/field/wechat-bindings'
type Entry = { id: string; display_name?: string }
type Bindings = { items: Entry[]; total: number }

export function MemberWechatBinding({ client, member, trigger, onClose, onBound }: {
  client: ApiClient; member: ManagedUser; trigger: HTMLButtonElement
  onClose: () => void; onBound: (name: string) => void
}) {
  const [pending, setPending] = useState<Bindings>({ items: [], total: 0 })
  const [bound, setBound] = useState<Bindings>({ items: [], total: 0 })
  const [selection, setSelection] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const modal = useModalDialog(true, () => { if (!saving) onClose() })
  modal.triggerRef.current = trigger

  useEffect(() => {
    let active = true
    setLoading(true)
    setSelection('')
    setError('')
    const scope = new URLSearchParams({ issuer: 'wechat', tenant_id: member.operator_id })
    const pendingQuery = new URLSearchParams(scope)
    pendingQuery.set('page', String(page))
    pendingQuery.set('page_size', String(pageSize))
    const boundQuery = new URLSearchParams(scope)
    boundQuery.set('status', 'approved')
    boundQuery.set('user_id', member.id)
    Promise.all([
      client.get<Bindings>(`${bindingPath}?${pendingQuery}`),
      client.get<Bindings>(`${bindingPath}?${boundQuery}`),
    ]).then(([nextPending, nextBound]) => {
      if (active) { setPending(nextPending); setBound(nextBound) }
    }).catch(cause => {
      if (active) { setPending({ items: [], total: 0 }); setError(cause instanceof Error ? cause.message : '无法读取微信绑定申请') }
    }).finally(() => { if (active) setLoading(false) })
    return () => { active = false }
  }, [client, member.id, member.operator_id, page, pageSize])

  async function bind(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const entry = pending.items.find(item => item.id === selection)
    if (!entry || saving || loading) return
    setSaving(true)
    setError('')
    try {
      await client.post(`${bindingPath}/${encodeURIComponent(entry.id)}/approve`, { user_id: member.id })
      onBound(entry.display_name || entry.id)
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '绑定微信失败')
    } finally {
      setSaving(false)
    }
  }

  return <div className="dialog-backdrop"><dialog className="inline-dialog" ref={modal.dialogRef} aria-labelledby="member-wechat-title" aria-busy={loading || saving}>
    <div className="dialog-heading">
      <h3 id="member-wechat-title">绑定微信 · {member.username}</h3>
      <ActionButton type="button" className="text-button" onClick={onClose} disabled={saving} aria-label="关闭微信绑定">关闭</ActionButton>
    </div>
    <p role="status">{loading ? '正在读取绑定申请…' : bound.total ? `已绑定 ${bound.total} 个微信身份` : ''}</p>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {!loading && !pending.total && !error && <p>暂无待绑定的微信申请。请成员在现场运维小程序提交申请。</p>}
    <form className="settings-form compact-form" onSubmit={bind}>
      <label className="field-wide">微信显示名<select required value={selection} disabled={loading || saving || !pending.items.length} onChange={event => setSelection(event.target.value)}>
        <option value="">请选择申请</option>
        {pending.items.map(item => <option key={item.id} value={item.id}>{item.display_name || '未填写显示名'} · {item.id.slice(-8)}</option>)}
      </select></label>
      {pending.total > 0 && <div className="field-wide"><Pagination label="微信绑定申请分页" page={page} pageSize={pageSize} total={pending.total} loading={loading || saving}
        onPageChange={setPage} onPageSizeChange={next => { setPageSize(next); setPage(1) }} /></div>}
      <div className="dialog-actions"><ActionButton type="button" className="secondary-button" onClick={onClose} disabled={saving}>取消</ActionButton>
        <ActionButton type="submit" className="primary-button" disabled={!selection || loading || saving}>{saving ? '正在绑定…' : '确认绑定'}</ActionButton></div>
    </form>
  </dialog></div>
}
