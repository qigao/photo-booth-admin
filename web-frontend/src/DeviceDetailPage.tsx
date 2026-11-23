import { StationLocationSelect } from './StationLocationSelect'
import { DeviceModelSelect } from './DeviceModelSelect'
import { ActionButton } from './ActionButton'
import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { deviceCredentialDialogCopy, deviceManagementDialogCopy, normalizeDeviceDetail, type DeviceDetail, type DeviceManagementDialog } from './devices'
import { useModalDialog } from './useModalDialog'
import { operatorPath } from './operators'
import { platformAnalyticsPath } from './dealerOverview'
import { stationScopeQuery } from './stations'
import { StationMaintenance } from './StationMaintenance'

type DeviceCredential = { username: string; token: string; client_id: string }
type DeviceDetailPageProps = { client: ApiClient; deviceId: string; platformOperatorId: string; isPlatformAdmin: boolean; canManage: boolean; onBack: () => void; onCommand: (deviceId: string, type: string) => Promise<void>; liveUpdate: string }

function formatTime(value: string): string {
  return value ? new Date(value).toLocaleString('zh-CN') : '暂无记录'
}

export function DeviceDetailPage({ client, deviceId, platformOperatorId, isPlatformAdmin, canManage, onBack, onCommand, liveUpdate }: DeviceDetailPageProps) {
  const [device, setDevice] = useState<DeviceDetail | null>(null)
  const [credential, setCredential] = useState<DeviceCredential | null>(null)
  const [showToken, setShowToken] = useState(false)
  const [credentialDialogOpen, setCredentialDialogOpen] = useState(false)
  const [credentialLoading, setCredentialLoading] = useState(false)
  const [dialog, setDialog] = useState<DeviceManagementDialog | null>(null)
  const [form, setForm] = useState({ name: '', serial: '', type: 'booth', location: '' })
  const [loading, setLoading] = useState(true)
  const [working, setWorking] = useState(false)
  const [error, setError] = useState('')
  const [credentialError, setCredentialError] = useState('')
  const managementModal = useModalDialog(dialog !== null, () => { if (!working) setDialog(null) })
  const credentialModal = useModalDialog(credentialDialogOpen, () => { if (!credentialLoading) closeCredentialDialog() })

  const load = async () => {
    setLoading(true)
    setError('')
    try {
      const response = await client.get<unknown>(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}${stationScopeQuery(isPlatformAdmin, platformOperatorId)}`)
      const next = normalizeDeviceDetail(response)
      if (!next) throw new ApiError('Station not found', 404)
      setDevice(next)
      setForm({ name: next.name, serial: next.serial, type: next.model, location: next.locationName })
    } catch (cause) {
      setError(cause instanceof ApiError && cause.status === 404 ? '设备不存在或已移除。' : '设备详情暂不可用，请稍后重试。')
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void load() }, [client, deviceId, isPlatformAdmin, platformOperatorId])

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setWorking(true)
    setError('')
    try {
      await client.put(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}`, { name: form.name.trim(), serial: form.serial.trim(), type: form.type, location: form.location.trim() })
      setDialog(null)
      await load()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '设备信息保存失败，请稍后重试。')
    } finally {
      setWorking(false)
    }
  }

  const remove = async () => {
    setWorking(true)
    setError('')
    try {
      await client.delete(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}`)
      onBack()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '设备删除失败，请稍后重试。')
    } finally {
      setWorking(false)
    }
  }

  const command = async (type: 'status_app' | 'restart_app') => {
    setWorking(true)
    setError('')
    try {
      await onCommand(deviceId, type)
      setDialog(null)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '设备命令发送失败，请稍后重试。')
    } finally {
      setWorking(false)
    }
  }

  const loadCredential = async () => {
    setCredentialDialogOpen(true)
    setCredential(null)
    setShowToken(false)
    setCredentialError('')
    setCredentialLoading(true)
    try {
      const response = await client.get<{ mqtt?: DeviceCredential }>(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}/mqtt-credentials`)
      if (!response.mqtt?.username || !response.mqtt.token) throw new Error('凭据响应不完整')
      setCredential(response.mqtt)
    } catch (cause) {
      setCredentialError(cause instanceof ApiError && cause.status === 409 ? '凭据尚未同步到 MQTT 服务，请稍后重试。' : '当前没有可用的 MQTT 凭据。')
    } finally {
      setCredentialLoading(false)
    }
  }

  const closeCredentialDialog = () => {
    if (credentialLoading) return
    setCredentialDialogOpen(false)
    setCredential(null)
    setShowToken(false)
    setCredentialError('')
  }

  if (loading) return <section className="page-panel" aria-labelledby="device-detail-title" aria-busy="true"><p className="eyebrow">DEVICE</p><h2 id="device-detail-title">设备详情</h2><div className="device-detail-skeleton skeleton" aria-label="正在加载设备详情" /></section>
  if (!device) return <section className="page-panel" aria-labelledby="device-detail-title"><ActionButton className="secondary-button" type="button" onClick={onBack}>返回设备</ActionButton><h2 id="device-detail-title">设备详情</h2><p className="inline-error" role="alert">{error || '设备不存在。'}</p></section>

  return <section className="page-panel device-detail-page" aria-labelledby="device-detail-title" aria-busy={working}>
    <nav className="device-data-links" aria-label="设备导航"><ActionButton className="secondary-button" type="button" onClick={onBack}>← 返回设备</ActionButton><a className="secondary-button" href={operatorPath(`/devices/${encodeURIComponent(deviceId)}/data`, isPlatformAdmin ? device.operatorId : '')}>数据历史</a>{isPlatformAdmin && device.operatorId && <a className="secondary-button" href={platformAnalyticsPath(device.operatorId, deviceId)}>终端分析</a>}{!isPlatformAdmin && <><a className="secondary-button" href={`/devices/${encodeURIComponent(deviceId)}/print-settings`}>打印设置</a><a className="secondary-button" href={`/devices/${encodeURIComponent(deviceId)}/supplies`}>耗材</a><a className="secondary-button" href={`/devices/${encodeURIComponent(deviceId)}/lifecycle`}>生命周期</a></>}</nav>
    <header className="page-heading"><div><p className="eyebrow">DEVICE</p><h2 id="device-detail-title">{device.name}</h2><p className="page-description">{device.model} · {device.serial}</p></div><span className={`status-badge ${device.status === 'online' ? 'online' : device.status === 'fault' ? 'attention' : 'unknown'}`}>{device.status || 'unknown'}</span></header>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="device-detail-grid">
      <section className="detail-card"><h3>设备信息</h3><dl className="detail-list"><div><dt>设备 ID</dt><dd>{device.id}</dd></div><div><dt>位置</dt><dd>{device.locationName || '未设置'}</dd></div><div><dt>序列号</dt><dd>{device.serial}</dd></div><div><dt>型号</dt><dd>{device.model}</dd></div><div><dt>最近心跳</dt><dd>{formatTime(device.lastSeen ?? '')}</dd></div><div><dt>更新时间</dt><dd>{formatTime(device.updatedAt)}</dd></div></dl></section>
      <section className="detail-card"><h3>MQTT 连接</h3><dl className="detail-list"><div><dt>同步状态</dt><dd>{device.mqtt?.syncStatus || '未创建'}</dd></div><div><dt>凭据状态</dt><dd>{device.mqtt?.enabled ? '已启用' : '未启用'}</dd></div><div><dt>最后同步</dt><dd>{formatTime(device.mqtt?.lastSyncedAt ?? '')}</dd></div>{device.mqtt?.lastError && <div><dt>同步错误</dt><dd className="inline-error">{device.mqtt.lastError}</dd></div>}</dl>{canManage && <div className="detail-actions"><ActionButton className="secondary-button" type="button" onClick={event => { credentialModal.rememberTrigger(event.currentTarget); void loadCredential() }}>在安全窗口获取凭据</ActionButton></div>}</section>
    </div>
    <StationMaintenance key={deviceId} client={client} deviceId={deviceId} deviceName={device.name} canManage={canManage} liveUpdate={liveUpdate} />
    {canManage && <section className="detail-card detail-actions-panel"><div className="section-heading"><div><h3>管理操作</h3><p>每项操作都会先说明影响，再通过模态窗口确认。</p></div></div><div className="detail-actions"><ActionButton className="secondary-button" type="button" onClick={event => { managementModal.rememberTrigger(event.currentTarget); setDialog('status') }}>刷新状态</ActionButton><ActionButton className="secondary-button" type="button" onClick={event => { managementModal.rememberTrigger(event.currentTarget); setDialog('restart') }}>重启应用</ActionButton><ActionButton className="secondary-button" type="button" onClick={event => { managementModal.rememberTrigger(event.currentTarget); setForm({ name: device.name, serial: device.serial, type: device.model, location: device.locationName }); setDialog('edit') }}>编辑设备</ActionButton><ActionButton className="secondary-button danger-text" type="button" disabled={working} onClick={event => { managementModal.rememberTrigger(event.currentTarget); setDialog('delete') }}>删除设备</ActionButton></div></section>}
    {canManage && dialog && <div className="dialog-backdrop" role="presentation"><dialog ref={managementModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="device-management-dialog-title" aria-busy={working}><div className="dialog-heading"><h3 id="device-management-dialog-title">{dialog === 'edit' ? '编辑设备' : deviceManagementDialogCopy(dialog).title}</h3><ActionButton className="text-button" type="button" onClick={() => setDialog(null)} disabled={working} aria-label="关闭设备操作">×</ActionButton></div>{error && <p className="inline-error" role="alert">{error}</p>}{dialog === 'edit' ? <form className="settings-form compact-form" onSubmit={save}><p>更新设备基础信息后，系统会保留 MQTT 凭据和历史记录。</p><label>设备名称<input required maxLength={100} value={form.name} onChange={event => setForm(current => ({ ...current, name: event.target.value }))} autoFocus /></label><label>序列号<input required maxLength={64} value={form.serial} onChange={event => setForm(current => ({ ...current, serial: event.target.value }))} /></label><label>型号<DeviceModelSelect client={client} value={form.type} allowCurrent onChange={type => setForm(current => ({ ...current, type }))} /></label><StationLocationSelect client={client} value={form.location} onChange={location => setForm(current => ({ ...current, location }))} disabled={working} /><div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setDialog(null)} disabled={working}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={working}>{working ? '保存中…' : '保存设备'}</ActionButton></div></form> : (() => { const copy = deviceManagementDialogCopy(dialog); const type = dialog === 'status' ? 'status_app' : dialog === 'restart' ? 'restart_app' : null; return <><p>{copy.description}</p>{dialog === 'delete' && <p className="notice">设备删除后无法恢复；如需再次接入，必须重新注册并交付新的 MQTT 凭据。</p>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setDialog(null)} disabled={working}>取消</ActionButton><ActionButton className={copy.danger ? 'primary-button danger-button' : 'primary-button'} type="button" onClick={() => { if (type) void command(type); else void remove() }} disabled={working}>{working ? '处理中…' : copy.confirmLabel}</ActionButton></div></> })()}</dialog></div>}
    {credentialDialogOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={credentialModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="device-credentials-title" aria-busy={credentialLoading}><div className="dialog-heading"><h3 id="device-credentials-title">{deviceCredentialDialogCopy().title}</h3><ActionButton className="text-button" type="button" onClick={closeCredentialDialog} disabled={credentialLoading} aria-label="关闭设备凭据窗口">×</ActionButton></div><p>{deviceCredentialDialogCopy().description}</p>{credentialLoading && <p className="inline-info" role="status">正在获取设备凭据…</p>}{credentialError && <p className="inline-error" role="alert">{credentialError}</p>}{credential && <div className="credential-box"><p><strong>用户名</strong><code>{credential.username}</code></p><p><strong>Client ID</strong><code>{credential.client_id}</code></p><p><strong>Token</strong><code>{showToken ? credential.token : '••••••••'}</code></p><ActionButton className="text-button" type="button" onClick={() => setShowToken(current => !current)}>{showToken ? '隐藏 Token' : deviceCredentialDialogCopy().tokenLabel}</ActionButton><p className="inline-info">Token 仅用于当前设备接入，请通过安全渠道交付给现场设备。</p></div>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={closeCredentialDialog} disabled={credentialLoading}>关闭</ActionButton></div></dialog></div>}
  </section>
}
