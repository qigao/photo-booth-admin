import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { ActionButton } from './ActionButton'
import { formatACLRules, parseACLRules, type ACLDeviceType, type ACLRule } from './aclRules'
import { useModalDialog } from './useModalDialog'

const endpoint = '/api/v1/mqtt/service-account/acl-template'
const deviceLabels = { station: '拍照设备', printer: '打印设备' }
const deviceTypes = ['station', 'printer'] as const
const effectLabels = { allow: '允许', deny: '拒绝' }
const accessLabels = { read: '订阅', write: '发布', readwrite: '订阅和发布' }
const sourceLabels: Record<string, string> = { super_admin: '平台配置', environment: '环境配置', built_in: '内置模板' }
const topicVariables = '{{.Domain}}、{{.ClientID}}、{{.Group}}、{{.Region}}、{{.Username}}、{{.DeviceType}}'

type Settings = {
  template: string
  source: string
  pending_principals: number
  inherited_station_template: string
  inherited_printer_template: string
}
type Preview = {
  valid: boolean
  summary: { principal_count: number; change_count: number; rule_count: number }
  remote: { checked: boolean }
  diagnostics: Array<{ code: string; message: string }>
  previews: Array<{ owner_id: string; owner_type: string; document: string }>
}
type RuleEditor = {
  original?: { deviceType: ACLDeviceType; index: number }
  deviceType: ACLDeviceType
  rule: ACLRule
}

export function ACLSettingsPage({ client }: { client: ApiClient }) {
  const [settings, setSettings] = useState<Settings | null>(null)
  const [template, setTemplate] = useState('')
  const [preview, setPreview] = useState<Preview | null>(null)
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [confirm, setConfirm] = useState(false)
  const [editor, setEditor] = useState<RuleEditor | null>(null)
  const [editorError, setEditorError] = useState('')
  const syncModal = useModalDialog(confirm, () => { if (!busy) setConfirm(false) })
  const ruleModal = useModalDialog(editor !== null, () => setEditor(null))
  const dirty = settings !== null && template !== settings.template
  const rules = settings && parseACLRules(template, { station: settings.inherited_station_template, printer: settings.inherited_printer_template })

  function accept(value: Settings) {
    setSettings(value)
    setTemplate(value.template)
  }

  useEffect(() => {
    let active = true
    client.get<{ acl_template: Settings }>(endpoint).then(value => {
      if (active) accept(value.acl_template)
    }).catch(cause => {
      if (active) setError(cause instanceof Error ? cause.message : '读取模板失败')
    }).finally(() => { if (active) setLoading(false) })
    return () => { active = false }
  }, [client])

  function edit(value: string) {
    setTemplate(value)
    setPreview(null)
    setNotice('')
    setError('')
  }

  function openEditor(trigger: HTMLButtonElement, original?: RuleEditor['original']) {
    if (!rules) return
    ruleModal.rememberTrigger(trigger)
    setEditorError('')
    setEditor(original
      ? { original, deviceType: original.deviceType, rule: rules[original.deviceType][original.index] }
      : { deviceType: 'station', rule: { effect: 'allow', access: 'read', topic: '' } })
  }

  function submitRule(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!rules || !editor) return
    const topic = editor.rule.topic.trim()
    const rule = { ...editor.rule, topic }
    const next = { station: [...rules.station], printer: [...rules.printer] }
    if (editor.original) {
      const { deviceType, index } = editor.original
      next[deviceType][index] = rule
    } else {
      next[editor.deviceType].push(rule)
    }
    const formatted = formatACLRules(next)
    if (!parseACLRules(formatted, { station: '', printer: '' })) {
      setEditorError('请输入一个主题，可包含下方列出的模板变量。')
      return
    }
    if (formatted.length > 32768) {
      setEditorError('模板总长度超过 32768 字符。')
      return
    }
    edit(formatted)
    setEditor(null)
    setNotice('规则已更新到草稿。')
  }

  function removeRule(deviceType: ACLDeviceType, index: number) {
    if (!rules || rules[deviceType].length <= 1) return
    edit(formatACLRules({ ...rules, [deviceType]: rules[deviceType].filter((_, row) => row !== index) }))
    setNotice('规则已从草稿删除。')
  }

  async function run(action: 'check' | 'save' | 'sync') {
    setBusy(true)
    setError('')
    setNotice('')
    try {
      if (action === 'check') {
        setPreview(null)
        const value = await client.post<{ dry_run: Preview }>(`${endpoint}/dry-run`, { template })
        setPreview(value.dry_run)
      } else if (action === 'save') {
        const value = await client.put<{ acl_template: Settings }>(endpoint, { template })
        accept(value.acl_template)
        setNotice('模板已保存。请同步到现有设备。')
      } else {
        const value = await client.post<{ result: { synced: number; total: number } }>(`${endpoint}/sync`, {})
        setConfirm(false)
        setNotice(`同步完成：${value.result.synced} / ${value.result.total} 台设备。`)
        const current = await client.get<{ acl_template: Settings }>(endpoint)
        accept(current.acl_template)
      }
    } catch (cause) {
      setError(cause instanceof ApiError ? [cause.message, cause.details].filter(Boolean).join('：')
        : cause instanceof Error ? cause.message : '操作失败')
    } finally {
      setBusy(false)
    }
  }

  return <section className="page-panel" aria-busy={loading || busy}>
    <header className="page-heading">
      <div><h2>访问规则</h2><p className="page-description">管理拍照和打印设备的 MQTT 访问权限。</p></div>
      <ActionButton className="primary-button" type="button" disabled={busy || !rules} onClick={event => openEditor(event.currentTarget)}>新增规则</ActionButton>
    </header>
    {error && !confirm && <p role="alert" className="inline-error">{error}</p>}
    {notice && <p role="status">{notice}</p>}
    {loading && <p role="status">正在加载模板…</p>}
    {settings && <>
      <p>模板来源：{sourceLabels[settings.source] ?? settings.source} · 待同步设备：{settings.pending_principals}</p>
      {rules ? deviceTypes.map(deviceType => <div className="table-scroll" key={deviceType}>
        <table className="legacy-table acl-rules-table">
          <caption>{deviceLabels[deviceType]}</caption>
          <thead><tr><th scope="col">权限</th><th scope="col">操作</th><th scope="col">主题</th><th scope="col">管理</th></tr></thead>
          <tbody>{rules[deviceType].map((rule, index) => <tr key={index}>
            <td>{effectLabels[rule.effect]}</td><td>{accessLabels[rule.access]}</td><td><code>{rule.topic}</code></td>
            <td><div className="table-actions">
              <ActionButton className="text-button" type="button" disabled={busy}
                aria-label={`编辑规则 ${rule.topic}`} onClick={event => openEditor(event.currentTarget, { deviceType, index })}>编辑</ActionButton>
              <ActionButton className="text-button danger-text" type="button" disabled={busy || rules[deviceType].length <= 1}
                aria-label={`删除规则 ${rule.topic}`} onClick={() => removeRule(deviceType, index)}>删除</ActionButton>
            </div></td>
          </tr>)}</tbody>
        </table>
      </div>) : <p>此模板包含高级表达式，可在高级模板编辑中修改。</p>}
      <details className="acl-template-details">
        <summary>高级模板编辑</summary>
        <div className="settings-form"><label className="field-wide">自定义 ACL 模板<textarea className="acl-template-editor" rows={12}
          spellCheck={false} maxLength={32768} disabled={busy} value={template} onChange={event => edit(event.target.value)}
          placeholder="留空使用环境配置或内置模板" /></label></div>
        <p>清空并保存可恢复环境配置或内置模板。</p>
      </details>
      <div className="form-actions">
        <ActionButton className="secondary-button" disabled={busy} type="button" onClick={() => void run('check')}>预检</ActionButton>
        <ActionButton className="primary-button" disabled={busy || !dirty} type="button" onClick={() => void run('save')}>保存</ActionButton>
        <ActionButton className="secondary-button" disabled={busy || dirty} type="button"
          onClick={event => { syncModal.rememberTrigger(event.currentTarget); setError(''); setConfirm(true) }}>同步</ActionButton>
      </div>
      {preview && <section className="detail-card" aria-label="ACL 预检结果">
        <h3>{preview.valid ? '预检通过' : '预检未通过'}</h3>
        <p>设备 {preview.summary.principal_count} · 变更 {preview.summary.change_count} · 规则 {preview.summary.rule_count} · {preview.remote.checked ? 'Flowie 已验证' : '仅本地验证'}</p>
        {preview.diagnostics.map((item, index) => <p key={index} className="inline-error">{item.code}：{item.message}</p>)}
        {preview.previews.map(item => <details className="acl-template-details" key={`${item.owner_type}/${item.owner_id}`}>
          <summary>{item.owner_id}</summary><pre>{item.document}</pre>
        </details>)}
      </section>}
    </>}
    {editor && <div className="dialog-backdrop">
      <dialog ref={ruleModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="acl-editor-title">
        <h3 id="acl-editor-title">{editor.original ? '编辑规则' : '新增规则'}</h3>
        <form className="settings-form compact-form" onSubmit={submitRule}>
          <label>设备类型<select disabled={!!editor.original} value={editor.deviceType}
            onChange={event => setEditor({ ...editor, deviceType: event.target.value as ACLDeviceType })}>
            {deviceTypes.map(type => <option key={type} value={type}>{deviceLabels[type]}</option>)}
          </select></label>
          <label>权限<select value={editor.rule.effect}
            onChange={event => setEditor({ ...editor, rule: { ...editor.rule, effect: event.target.value as ACLRule['effect'] } })}>
            {Object.entries(effectLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select></label>
          <label>操作<select value={editor.rule.access}
            onChange={event => setEditor({ ...editor, rule: { ...editor.rule, access: event.target.value as ACLRule['access'] } })}>
            <option value="read">{accessLabels.read}</option><option value="write">{accessLabels.write}</option>
            {editor.rule.access === 'readwrite' && <option value="readwrite">{accessLabels.readwrite}</option>}
          </select></label>
          <label className="field-wide">主题<input required maxLength={2048} spellCheck={false} value={editor.rule.topic}
            aria-describedby="acl-topic-variables" aria-invalid={!!editorError}
            onChange={event => { setEditor({ ...editor, rule: { ...editor.rule, topic: event.target.value } }); setEditorError('') }} /></label>
          <p id="acl-topic-variables" className="field-wide">可用变量：{topicVariables}</p>
          {editorError && <p role="alert" className="field-wide inline-error">{editorError}</p>}
          <div className="dialog-actions field-wide">
            <ActionButton className="secondary-button" type="button" onClick={() => setEditor(null)}>取消</ActionButton>
            <ActionButton className="primary-button" type="submit">应用到草稿</ActionButton>
          </div>
        </form>
      </dialog>
    </div>}
    {confirm && <div className="dialog-backdrop">
      <dialog ref={syncModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="acl-sync-title">
        <h3 id="acl-sync-title">同步设备权限</h3>
        <p>将已保存的 MQTT 账号和 ACL 同步到所有运营商已启用的设备。已启用 RustFS 同步时也会同步上传权限。</p>
        {error && <p role="alert" className="inline-error">{error}</p>}
        <div className="dialog-actions">
          <ActionButton className="secondary-button" type="button" disabled={busy} onClick={() => setConfirm(false)}>取消</ActionButton>
          <ActionButton className="primary-button" type="button" disabled={busy} onClick={() => void run('sync')}>同步</ActionButton>
        </div>
      </dialog>
    </div>}
  </section>
}
