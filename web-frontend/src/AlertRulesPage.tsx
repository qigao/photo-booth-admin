import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import { AlertRuleEditor } from './AlertRuleEditor'
import type { ApiClient } from './api'
import { Pagination } from './PaginationControl'
import { useLatestRequest } from './useLatestRequest'
import { useModalDialog } from './useModalDialog'

const rulesPath = '/api/v1/operator/alert-rules'
const defaultRule = `rule DeviceFault "设备故障告警" salience 10 {
    when
        MF.IsFault == true || MF.Status == "error"
    then
        MF.Alert = true;
        MF.AlertKind = "device_fault";
        MF.AlertReason = MF.Message;
        Retract("DeviceFault");
}`

type Rule = {
  id: string; name: string; content: string; enabled: boolean; version: number
  tenant_id?: string; tenant_name?: string
}
type RulePage = { items: Rule[]; total: number }
type Draft = { rule?: Rule; name: string; content: string; enabled: boolean }

function scopeName(rule: Rule) {
  return rule.tenant_name || rule.tenant_id || '全平台'
}

export function AlertRulesPage({ client }: { client: ApiClient }) {
  const ruleContentLabel = useId()
  const [data, setData] = useState<RulePage>({ items: [], total: 0 })
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [revision, setRevision] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [draft, setDraft] = useState<Draft | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<Rule | null>(null)
  const [saving, setSaving] = useState(false)
  const [actionError, setActionError] = useState('')
  const newRuleButton = useRef<HTMLButtonElement>(null)
  const latest = useLatestRequest()
  const editorModal = useModalDialog(draft !== null, () => { if (!saving) setDraft(null) })
  const deleteModal = useModalDialog(deleteTarget !== null, () => { if (!saving) setDeleteTarget(null) })

  useEffect(() => {
    const current = latest()
    setLoading(true)
    setError('')
    client.get<RulePage>(`${rulesPath}?page=${page}&page_size=${pageSize}`).then(result => {
      if (!current()) return
      const lastPage = Math.max(1, Math.ceil(result.total / pageSize))
      if (page > lastPage) { setPage(lastPage); return }
      setData(result)
    }).catch(cause => {
      if (current()) setError(cause instanceof Error ? cause.message : '读取告警规则失败')
    }).finally(() => { if (current()) setLoading(false) })
  }, [client, latest, page, pageSize, revision])

  function openEditor(trigger: HTMLButtonElement, rule?: Rule) {
    editorModal.rememberTrigger(trigger)
    setActionError('')
    setNotice('')
    setDraft({ rule, name: rule?.name ?? '', content: rule?.content ?? defaultRule, enabled: rule?.enabled ?? true })
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!draft || saving) return
    setSaving(true)
    setActionError('')
    try {
      const payload = { name: draft.name.trim(), content: draft.content.trim(), enabled: draft.enabled }
      if (draft.rule) {
        await client.put(`${rulesPath}/${encodeURIComponent(draft.rule.id)}`, { ...payload, version: draft.rule.version })
      } else {
        await client.post(rulesPath, payload)
        setPage(1)
      }
      setDraft(null)
      setNotice('告警规则已保存。')
      setRevision(value => value + 1)
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : '保存告警规则失败')
    } finally { setSaving(false) }
  }

  async function remove() {
    if (!deleteTarget || saving) return
    setSaving(true)
    setActionError('')
    try {
      await client.delete(`${rulesPath}/${encodeURIComponent(deleteTarget.id)}`)
      deleteModal.triggerRef.current = newRuleButton.current
      setDeleteTarget(null)
      setNotice('告警规则已删除。')
      setRevision(value => value + 1)
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : '删除告警规则失败')
    } finally { setSaving(false) }
  }

  return <section className="page-panel" aria-labelledby="alert-rules-title" aria-busy={loading}>
    <header className="page-heading">
      <h2 id="alert-rules-title">告警规则</h2>
      <ActionButton ref={newRuleButton} type="button" className="primary-button" onClick={event => openEditor(event.currentTarget)}>新增规则</ActionButton>
    </header>
    <p role="status">{notice}</p>
    {error && <p className="inline-error" role="alert">{error} <ActionButton type="button" className="text-button" onClick={() => setRevision(value => value + 1)}>重试</ActionButton></p>}
    {loading && <p role="status">正在读取告警规则…</p>}
    {!error && (data.items.length ? <div className="table-scroll">
      <table className="legacy-table">
        <caption className="sr-only">告警规则列表</caption>
        <thead><tr><th scope="col">规则名称</th><th scope="col">适用范围</th><th scope="col">状态</th><th scope="col">版本</th><th scope="col">操作</th></tr></thead>
        <tbody>{data.items.map(rule => <tr key={rule.id}>
          <th scope="row">{rule.name}</th><td>{scopeName(rule)}</td><td>{rule.enabled ? '启用' : '停用'}</td><td>v{rule.version}</td>
          <td><div className="table-actions">
            <ActionButton type="button" className="text-button" aria-label={`编辑规则 ${rule.name}`} onClick={event => openEditor(event.currentTarget, rule)}>编辑</ActionButton>
            <ActionButton type="button" className="text-button danger-text" aria-label={`删除规则 ${rule.name}`} onClick={event => {
              deleteModal.rememberTrigger(event.currentTarget); setActionError(''); setNotice(''); setDeleteTarget(rule)
            }}>删除</ActionButton>
          </div></td>
        </tr>)}</tbody>
      </table>
    </div> : !loading && <p className="empty-state">暂无自定义规则。设备故障由系统默认规则处理。</p>)}
    {data.total > 0 && <Pagination label="告警规则分页" page={page} pageSize={pageSize} total={data.total} loading={loading}
      onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />}
    {draft && <div className="dialog-backdrop">
      <dialog ref={editorModal.dialogRef} className="inline-dialog dialog-wide" aria-labelledby="alert-rule-editor-title" aria-busy={saving}>
        <div className="dialog-heading">
          <h3 id="alert-rule-editor-title">{draft.rule ? '编辑告警规则' : '新增告警规则'}</h3>
          <ActionButton type="button" className="text-button" aria-label="关闭规则编辑" disabled={saving} onClick={() => setDraft(null)}>关闭</ActionButton>
        </div>
        <p>适用范围：{draft.rule ? scopeName(draft.rule) : '全平台'}</p>
        {actionError && <p className="inline-error" role="alert">{actionError}</p>}
        <form className="settings-form compact-form" onSubmit={save}>
          <fieldset className="field-wide alert-rule-fieldset" disabled={saving}>
            <legend>MQTT 告警规则</legend>
            <label>规则名称<input required maxLength={120} value={draft.name} onChange={event => setDraft({ ...draft, name: event.target.value })} /></label>
            <div className="alert-rule-field">
              <span id={ruleContentLabel}>规则内容</span>
              <AlertRuleEditor value={draft.content} labelId={ruleContentLabel} disabled={saving}
                onChange={content => setDraft(current => current && { ...current, content })} />
            </div>
            <label><input type="checkbox" checked={draft.enabled} onChange={event => setDraft({ ...draft, enabled: event.target.checked })} />启用规则</label>
          </fieldset>
          <div className="dialog-actions">
            <ActionButton type="button" className="secondary-button" disabled={saving} onClick={() => setDraft(null)}>取消</ActionButton>
            <ActionButton type="submit" className="primary-button" disabled={saving || !draft.name.trim() || !draft.content.trim()}>保存</ActionButton>
          </div>
        </form>
      </dialog>
    </div>}
    {deleteTarget && <div className="dialog-backdrop">
      <dialog ref={deleteModal.dialogRef} className="inline-dialog" aria-labelledby="alert-rule-delete-title" aria-busy={saving}>
        <div className="dialog-heading"><h3 id="alert-rule-delete-title">删除告警规则</h3></div>
        <p>确定删除「{deleteTarget.name}」？</p>
        {actionError && <p className="inline-error" role="alert">{actionError}</p>}
        <div className="dialog-actions">
          <ActionButton type="button" className="secondary-button" disabled={saving} onClick={() => setDeleteTarget(null)}>取消</ActionButton>
          <ActionButton type="button" className="danger-button" disabled={saving} onClick={() => void remove()}>确认删除</ActionButton>
        </div>
      </dialog>
    </div>}
  </section>
}
