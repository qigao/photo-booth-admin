import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { createTenantSettingsPayload, normalizeTenantSettings, type TenantSettings } from './settings'

type SettingsPageProps = { client: ApiClient; canRead: boolean }

const emptySettings: TenantSettings = { id: '', name: '', description: '', site_title: '', brand_color: '', logo_url: '', favicon_url: '', support_email: '', website_url: '' }

export function SettingsPage({ client, canRead }: SettingsPageProps) {
  const [settings, setSettings] = useState<TenantSettings>(emptySettings)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)

  useEffect(() => {
    if (!canRead) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    client.get<unknown>('/api/v1/tenant/settings').then(response => {
      if (!cancelled) setSettings(normalizeTenantSettings(response))
    }).catch(() => {
      if (!cancelled) setError('租户设置暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client])

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true)
    setSaved(false)
    setError('')
    try {
      await client.put('/api/v1/tenant/settings', createTenantSettingsPayload(settings))
      setSaved(true)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '保存设置失败，请稍后重试')
    } finally {
      setSaving(false)
    }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="settings-title"><div className="section-heading"><div><p className="eyebrow">TENANT</p><h2 id="settings-title">租户设置</h2></div></div><p className="empty-state">当前角色没有租户设置权限。</p></section>

  return <section className="page-panel" aria-labelledby="settings-title" aria-busy={loading || saving}>
    <div className="section-heading"><div><p className="eyebrow">TENANT</p><h2 id="settings-title">租户设置</h2></div><span>{settings.id || '当前租户'}</span></div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {saved && <p className="save-status" role="status">设置已保存。</p>}
    {loading ? <div className="settings-skeleton skeleton" aria-label="正在加载租户设置" /> : <form className="settings-form" onSubmit={submit}>
      <label htmlFor="tenant-name">租户名称<input id="tenant-name" value={settings.name} onChange={event => setSettings(current => ({ ...current, name: event.target.value }))} required /></label>
      <label htmlFor="tenant-description">描述<textarea id="tenant-description" rows={3} value={settings.description} onChange={event => setSettings(current => ({ ...current, description: event.target.value }))} /></label>
      <label htmlFor="tenant-site-title">站点标题<input id="tenant-site-title" value={settings.site_title} onChange={event => setSettings(current => ({ ...current, site_title: event.target.value }))} /></label>
      <label htmlFor="tenant-brand-color">品牌色<input id="tenant-brand-color" type="text" inputMode="text" value={settings.brand_color} onChange={event => setSettings(current => ({ ...current, brand_color: event.target.value }))} placeholder="#2f5d50" /></label>
      <label htmlFor="tenant-logo-url">Logo 地址<input id="tenant-logo-url" type="url" value={settings.logo_url} onChange={event => setSettings(current => ({ ...current, logo_url: event.target.value }))} /></label>
      <label htmlFor="tenant-favicon-url">Favicon 地址<input id="tenant-favicon-url" type="url" value={settings.favicon_url} onChange={event => setSettings(current => ({ ...current, favicon_url: event.target.value }))} /></label>
      <label htmlFor="tenant-support-email">支持邮箱<input id="tenant-support-email" type="email" value={settings.support_email} onChange={event => setSettings(current => ({ ...current, support_email: event.target.value }))} /></label>
      <label htmlFor="tenant-website-url">官网地址<input id="tenant-website-url" type="url" value={settings.website_url} onChange={event => setSettings(current => ({ ...current, website_url: event.target.value }))} /></label>
      <button type="submit" className="primary-button" disabled={saving}>{saving ? '保存中…' : '保存设置'}</button>
    </form>}
  </section>
}
