import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { createOperatorSettingsPayload, createOperatorSettingsQuery, normalizeOperatorSettings, type OperatorSettings } from './settings'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { operatorTerminology } from './terminology'

type SettingsPageProps = { client: ApiClient; canRead: boolean; isPlatformAdmin: boolean }

const emptySettings: OperatorSettings = { id: '', name: '', description: '', site_title: '', brand_color: '', logo_url: '', favicon_url: '', support_email: '', website_url: '', price_plans: {} }

export function SettingsPage({ client, canRead, isPlatformAdmin }: SettingsPageProps) {
  const [settings, setSettings] = useState<OperatorSettings>(emptySettings)
  const [operators, setOperators] = useState<Operator[]>([])
  const [operatorId, setOperatorId] = useState('')
  const [operatorLoading, setOperatorLoading] = useState(isPlatformAdmin)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)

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
      setOperatorId(current => current && values.some(operator => operator.id === current) ? current : values[0]?.id ?? '')
    }).catch(cause => setError(cause instanceof ApiError ? cause.message : '运营商列表暂不可用')).finally(() => setOperatorLoading(false))
  }, [canRead, client, isPlatformAdmin])

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true)
    setSaved(false)
    setError('')
    try {
      await client.put(`/api/v1/operator/settings${createOperatorSettingsQuery(isPlatformAdmin ? operatorId : undefined)}`, createOperatorSettingsPayload(settings))
      setSaved(true)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '保存设置失败，请稍后重试')
    } finally {
      setSaving(false)
    }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="settings-title"><div className="section-heading"><div><p className="eyebrow">{operatorTerminology.eyebrow}</p><h2 id="settings-title">{operatorTerminology.settingsTitle}</h2></div></div><p className="empty-state">{operatorTerminology.settingsPermission}</p></section>

  return <section className="page-panel" aria-labelledby="settings-title" aria-busy={loading || saving || operatorLoading}>
    <div className="section-heading"><div><p className="eyebrow">{operatorTerminology.eyebrow}</p><h2 id="settings-title">{operatorTerminology.settingsTitle}</h2></div><span>{settings.id || operatorTerminology.currentLabel}</span></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {saved && <p className="save-status" role="status">设置已保存。</p>}
    {isPlatformAdmin && <label className="configuration-scope" htmlFor="settings-operator">运营商<select id="settings-operator" value={operatorId} onChange={event => { setOperatorId(event.target.value); setSettings(emptySettings); setSaved(false) }} required><option value="">请选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
    {isPlatformAdmin && !operatorId ? <p className="empty-state">请选择运营商后查看和编辑运营商设置。</p> : loading ? <div className="settings-skeleton skeleton" aria-label={operatorTerminology.settingsLoading} /> : <form className="settings-form" onSubmit={submit}>
      <label htmlFor="operator-name">{operatorTerminology.nameLabel}<input id="operator-name" value={settings.name} onChange={event => setSettings(current => ({ ...current, name: event.target.value }))} required /></label>
      <label htmlFor="operator-description">描述<textarea id="operator-description" rows={3} value={settings.description} onChange={event => setSettings(current => ({ ...current, description: event.target.value }))} /></label>
      <label htmlFor="operator-site-title">站点标题<input id="operator-site-title" value={settings.site_title} onChange={event => setSettings(current => ({ ...current, site_title: event.target.value }))} /></label>
      <label htmlFor="operator-brand-color">品牌色<input id="operator-brand-color" type="text" inputMode="text" value={settings.brand_color} onChange={event => setSettings(current => ({ ...current, brand_color: event.target.value }))} placeholder="#2f5d50" /></label>
      <label htmlFor="operator-logo-url">Logo 地址<input id="operator-logo-url" type="url" value={settings.logo_url} onChange={event => setSettings(current => ({ ...current, logo_url: event.target.value }))} /></label>
      <label htmlFor="operator-favicon-url">Favicon 地址<input id="operator-favicon-url" type="url" value={settings.favicon_url} onChange={event => setSettings(current => ({ ...current, favicon_url: event.target.value }))} /></label>
      <label htmlFor="operator-support-email">支持邮箱<input id="operator-support-email" type="email" value={settings.support_email} onChange={event => setSettings(current => ({ ...current, support_email: event.target.value }))} /></label>
      <label htmlFor="operator-website-url">官网地址<input id="operator-website-url" type="url" value={settings.website_url} onChange={event => setSettings(current => ({ ...current, website_url: event.target.value }))} /></label>
      <button type="submit" className="primary-button" disabled={saving}>{saving ? '保存中…' : '保存设置'}</button>
    </form>}
  </section>
}
