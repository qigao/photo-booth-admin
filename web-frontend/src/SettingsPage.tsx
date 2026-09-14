import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { createOperatorSettingsPayload, createOperatorSettingsQuery, normalizeOperatorSettings, type OperatorSettings } from './settings'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { operatorTerminology } from './terminology'
import { useModalDialog } from './useModalDialog'

type SettingsPageProps = { client: ApiClient; canRead: boolean; isPlatformAdmin: boolean }

const emptySettings: OperatorSettings = { id: '', name: '', description: '', site_title: '', brand_color: '', logo_url: '', favicon_url: '', support_email: '', website_url: '', price_plans: {} }

export function SettingsPage({ client, canRead, isPlatformAdmin }: SettingsPageProps) {
  const [settings, setSettings] = useState<OperatorSettings>(emptySettings)
  const [draft, setDraft] = useState<OperatorSettings>(emptySettings)
  const [operators, setOperators] = useState<Operator[]>([])
  const [operatorId, setOperatorId] = useState('')
  const [operatorLoading, setOperatorLoading] = useState(isPlatformAdmin)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const [editorOpen, setEditorOpen] = useState(false)
  const settingsModal = useModalDialog(editorOpen, () => { if (!saving) setEditorOpen(false) })

  useEffect(() => {
    if (!canRead || isPlatformAdmin && !operatorId) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    client.get<unknown>(`/api/v1/operator/settings${createOperatorSettingsQuery(isPlatformAdmin ? operatorId : undefined)}`).then(response => {
      if (!cancelled) {
        const next = normalizeOperatorSettings(response)
        setSettings(next)
        setDraft(next)
      }
    }).catch(() => {
      if (!cancelled) setError(operatorTerminology.settingsUnavailable)
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client, isPlatformAdmin, operatorId])

  useEffect(() => {
    if (!canRead || !isPlatformAdmin) { setOperatorLoading(false); return }
    setOperatorLoading(true)
    client.get<unknown>('/api/v1/operator/distributors').then(response => {
      const values = normalizeOperatorsResponse(response)
      setOperators(values)
      setOperatorId(current => current && values.some(operator => operator.id === current) ? current : '')
    }).catch(cause => setError(cause instanceof ApiError ? cause.message : '运营商列表暂不可用')).finally(() => setOperatorLoading(false))
  }, [canRead, client, isPlatformAdmin])

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true)
    setSaved(false)
    setError('')
    try {
      await client.put(`/api/v1/operator/settings${createOperatorSettingsQuery(isPlatformAdmin ? operatorId : undefined)}`, createOperatorSettingsPayload(draft))
      setSettings(draft)
      setSaved(true)
      setEditorOpen(false)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '保存设置失败，请稍后重试')
    } finally {
      setSaving(false)
    }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="settings-title"><div className="section-heading"><div><p className="eyebrow">{operatorTerminology.eyebrow}</p><h2 id="settings-title">{operatorTerminology.settingsTitle}</h2></div></div><p className="empty-state">{operatorTerminology.settingsPermission}</p></section>

  return <section className="page-panel" aria-labelledby="settings-title" aria-busy={loading || saving || operatorLoading}>
    <div className="page-heading"><div><p className="eyebrow">{operatorTerminology.eyebrow}</p><h2 id="settings-title">{operatorTerminology.settingsTitle}</h2><p className="page-description">页面用于查看当前设置；修改在独立任务窗口中完成。</p></div><button ref={settingsModal.triggerRef} type="button" className="primary-button" onClick={() => { setDraft(settings); setError(''); setEditorOpen(true) }} disabled={loading || isPlatformAdmin && !operatorId}>编辑设置</button></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {saved && <p className="save-status" role="status">设置已保存。</p>}
    {isPlatformAdmin && <label className="configuration-scope" htmlFor="settings-operator">查看运营商数据<select id="settings-operator" value={operatorId} onChange={event => { setOperatorId(event.target.value); setSettings(emptySettings); setDraft(emptySettings); setSaved(false); setEditorOpen(false) }} required><option value="">请选择数据范围</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
    {isPlatformAdmin && !operatorId ? <p className="empty-state">请选择运营商后查看和编辑运营商设置。</p> : loading ? <div className="settings-skeleton skeleton" aria-label={operatorTerminology.settingsLoading} /> : <dl className="settings-summary"><div><dt>{operatorTerminology.nameLabel}</dt><dd>{settings.name || '未设置'}</dd></div><div><dt>站点标题</dt><dd>{settings.site_title || '未设置'}</dd></div><div><dt>品牌色</dt><dd><span className="brand-color-swatch" style={{ backgroundColor: settings.brand_color || '#2f5d50' }} aria-hidden="true" />{settings.brand_color || '使用默认值'}</dd></div><div><dt>支持邮箱</dt><dd>{settings.support_email || '未设置'}</dd></div><div><dt>官网地址</dt><dd>{settings.website_url || '未设置'}</dd></div><div className="settings-summary-wide"><dt>描述</dt><dd>{settings.description || '未设置'}</dd></div></dl>}
    {editorOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={settingsModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="settings-dialog-title" aria-busy={saving}><div className="dialog-heading"><div><p className="eyebrow">OPERATOR SETTINGS</p><h3 id="settings-dialog-title">编辑运营商设置</h3></div><button type="button" className="text-button" onClick={() => setEditorOpen(false)} disabled={saving} aria-label="关闭运营商设置编辑器">×</button></div><p>保存后会更新当前选择的数据范围，不会改变平台管理员身份。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="settings-form" onSubmit={submit}>
      <label htmlFor="operator-name">{operatorTerminology.nameLabel}<input id="operator-name" value={draft.name} onChange={event => setDraft(current => ({ ...current, name: event.target.value }))} required autoFocus /></label>
      <label htmlFor="operator-description">描述<textarea id="operator-description" rows={3} value={draft.description} onChange={event => setDraft(current => ({ ...current, description: event.target.value }))} /></label>
      <label htmlFor="operator-site-title">站点标题<input id="operator-site-title" value={draft.site_title} onChange={event => setDraft(current => ({ ...current, site_title: event.target.value }))} /></label>
      <label htmlFor="operator-brand-color">品牌色<input id="operator-brand-color" type="text" inputMode="text" value={draft.brand_color} onChange={event => setDraft(current => ({ ...current, brand_color: event.target.value }))} placeholder="#2f5d50" /></label>
      <label htmlFor="operator-logo-url">Logo 地址<input id="operator-logo-url" type="url" value={draft.logo_url} onChange={event => setDraft(current => ({ ...current, logo_url: event.target.value }))} /></label>
      <label htmlFor="operator-favicon-url">Favicon 地址<input id="operator-favicon-url" type="url" value={draft.favicon_url} onChange={event => setDraft(current => ({ ...current, favicon_url: event.target.value }))} /></label>
      <label htmlFor="operator-support-email">支持邮箱<input id="operator-support-email" type="email" value={draft.support_email} onChange={event => setDraft(current => ({ ...current, support_email: event.target.value }))} /></label>
      <label htmlFor="operator-website-url">官网地址<input id="operator-website-url" type="url" value={draft.website_url} onChange={event => setDraft(current => ({ ...current, website_url: event.target.value }))} /></label>
      <div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setEditorOpen(false)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>{saving ? '保存中…' : '保存设置'}</button></div>
    </form></dialog></div>}
  </section>
}
