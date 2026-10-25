import { ActionButton } from './ActionButton'
import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { createPrintSettingsPayload, normalizePrintSettings, type LegacyPrintSettings } from './printSettings'
import { useModalDialog } from './useModalDialog'

type PrintSettingsPageProps = { client: ApiClient; deviceId: string; canManage: boolean; onBack: () => void; modal?: boolean; onClose?: () => void }

const initialSettings: LegacyPrintSettings = { mode: 'immediate', copies: 2, enabledPrinter: false, revision: 0 }

export function PrintSettingsPage({ client, deviceId, canManage, onBack, modal = false, onClose }: PrintSettingsPageProps) {
  const [settings, setSettings] = useState(initialSettings)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const modalDialog = useModalDialog(modal, () => onClose?.())

  useEffect(() => {
    if (!canManage) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError('')
    client.get<unknown>(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}/print-settings`).then(response => {
      if (!cancelled) setSettings(normalizePrintSettings(response))
    }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError && cause.status === 404 ? '设备不存在或已移除。' : '打印设置暂不可用，请稍后重试。')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canManage, client, deviceId])

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setSaving(true)
    setSaved(false)
    setError('')
    try {
      const response = await client.put<unknown>(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}/print-settings`, createPrintSettingsPayload(settings))
      setSettings(normalizePrintSettings(response))
      setSaved(true)
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 409) setError('打印设置已被其他管理员修改，请刷新后再保存。')
      else setError(cause instanceof ApiError ? cause.message : '保存打印设置失败，请稍后重试。')
    } finally {
      setSaving(false)
    }
  }

  if (!canManage) return <section className="page-panel" aria-labelledby="print-settings-title"><div className="section-heading"><div><p className="eyebrow">DEVICE POLICY</p><h2 id="print-settings-title">打印设置</h2></div></div><p className="empty-state">当前角色没有打印设置权限。</p></section>

  const content = <section className="page-panel print-settings-page" aria-labelledby="print-settings-title" aria-busy={loading || saving}>
    <header className="page-heading"><div><p className="eyebrow">DEVICE POLICY</p><h2 id="print-settings-title">打印设置</h2><p className="page-description">设置该设备新订单的打印方式。</p></div><ActionButton className="secondary-button" type="button" onClick={onBack}>返回设备</ActionButton></header>
    <p className="inline-info">这些设置只影响新订单。已有订单会保留创建时的打印设置。</p>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {saved && <p className="save-status" role="status">打印设置已保存。</p>}
    {loading ? <div className="settings-skeleton skeleton" aria-label="正在加载打印设置" /> : <form className="settings-form print-settings-form" onSubmit={submit}>
      <fieldset className="settings-fieldset"><legend>打印时机</legend><label className="choice-card"><input type="radio" name="print-mode" value="immediate" checked={settings.mode === 'immediate'} onChange={() => setSettings(current => ({ ...current, mode: 'immediate' }))} /><span><strong>立即打印</strong><small>订单完成并满足条件后发送打印任务。</small></span></label><label className="choice-card"><input type="radio" name="print-mode" value="deferred" checked={settings.mode === 'deferred'} onChange={() => setSettings(current => ({ ...current, mode: 'deferred' }))} /><span><strong>延迟打印</strong><small>客户领取完整照片后，再释放打印任务。</small></span></label></fieldset>
      <label htmlFor="print-copies">打印份数<input id="print-copies" type="number" min={1} max={20} step={1} value={settings.copies} onChange={event => setSettings(current => ({ ...current, copies: Number(event.target.value) }))} required /><small>每个新订单打印 1–20 份。</small></label>
      <label className="checkbox-row"><input type="checkbox" checked={settings.enabledPrinter} onChange={event => setSettings(current => ({ ...current, enabledPrinter: event.target.checked }))} /><span><strong>启用打印机</strong><small>允许该设备作为新订单的打印目标。</small></span></label>
      <p className="revision-note">配置版本 {settings.revision}</p>
      <div className="form-actions"><ActionButton type="submit" className="primary-button" disabled={saving}>{saving ? '保存中…' : '保存打印设置'}</ActionButton></div>
    </form>}
  </section>
  if (!modal) return content
  return <div className="dialog-backdrop" role="presentation"><dialog ref={modalDialog.dialogRef} className="inline-dialog dialog-wide print-settings-dialog" aria-modal="true" aria-labelledby="print-settings-title"><div className="dialog-heading"><h2 id="print-settings-title">打印设置</h2><ActionButton className="text-button" type="button" onClick={() => onClose?.()} disabled={saving} aria-label="关闭打印设置">×</ActionButton></div>{content}</dialog></div>
}
