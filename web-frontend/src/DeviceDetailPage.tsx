import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeDeviceDetail, type DeviceDetail } from './devices'

type DeviceCredential = { username: string; token: string; client_id: string }
type DeviceDetailPageProps = { client: ApiClient; deviceId: string; canManage: boolean; onBack: () => void; onCommand: (deviceId: string, type: string) => Promise<void> }

function formatTime(value: string): string {
  return value ? new Date(value).toLocaleString('zh-CN') : '暂无记录'
}

export function DeviceDetailPage({ client, deviceId, canManage, onBack, onCommand }: DeviceDetailPageProps) {
  const [device, setDevice] = useState<DeviceDetail | null>(null)
  const [credential, setCredential] = useState<DeviceCredential | null>(null)
  const [showToken, setShowToken] = useState(false)
  const [editing, setEditing] = useState(false)
  const [form, setForm] = useState({ name: '', serial: '', type: 'booth', location: '' })
  const [loading, setLoading] = useState(true)
  const [working, setWorking] = useState(false)
  const [error, setError] = useState('')
  const [credentialError, setCredentialError] = useState('')

  const load = async () => {
    setLoading(true)
    setError('')
    try {
      const response = await client.get<unknown>(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}`)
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

  useEffect(() => { void load() }, [client, deviceId])

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setWorking(true)
    setError('')
    try {
      await client.put(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}`, { name: form.name.trim(), serial: form.serial.trim(), type: form.type, location: form.location.trim() })
      setEditing(false)
      await load()
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '设备信息保存失败，请稍后重试。')
    } finally {
      setWorking(false)
    }
  }

  const remove = async () => {
    if (!window.confirm('确定删除这台设备吗？删除前会撤销其 MQTT 凭据。')) return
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

  const loadCredential = async () => {
    setCredentialError('')
    try {
      const response = await client.get<{ mqtt?: DeviceCredential }>(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}/mqtt-credentials`)
      if (!response.mqtt?.username || !response.mqtt.token) throw new Error('凭据响应不完整')
      setCredential(response.mqtt)
      setShowToken(true)
    } catch (cause) {
      setCredentialError(cause instanceof ApiError && cause.status === 409 ? '凭据尚未同步到 MQTT 服务，请稍后重试。' : '当前没有可用的 MQTT 凭据。')
    }
  }

  if (loading) return <section className="page-panel" aria-labelledby="device-detail-title" aria-busy="true"><p className="eyebrow">DEVICE</p><h2 id="device-detail-title">设备详情</h2><div className="device-detail-skeleton skeleton" aria-label="正在加载设备详情" /></section>
  if (!device) return <section className="page-panel" aria-labelledby="device-detail-title"><button className="secondary-button" type="button" onClick={onBack}>返回设备</button><h2 id="device-detail-title">设备详情</h2><p className="inline-error" role="alert">{error || '设备不存在。'}</p></section>

  return <section className="page-panel device-detail-page" aria-labelledby="device-detail-title" aria-busy={working}>
    <nav className="device-data-links" aria-label="设备导航"><button className="secondary-button" type="button" onClick={onBack}>← 返回设备</button><a className="secondary-button" href={`/devices/${encodeURIComponent(deviceId)}/print-settings`}>打印设置</a><a className="secondary-button" href={`/devices/${encodeURIComponent(deviceId)}/supplies`}>耗材</a><a className="secondary-button" href={`/devices/${encodeURIComponent(deviceId)}/lifecycle`}>生命周期</a></nav>
    <header className="page-heading"><div><p className="eyebrow">DEVICE</p><h2 id="device-detail-title">{device.name}</h2><p className="page-description">{device.model} · {device.serial}</p></div><span className={`status-badge ${device.status === 'online' ? 'online' : device.status === 'fault' ? 'attention' : 'unknown'}`}>{device.status || 'unknown'}</span></header>
    {error && <p className="inline-error" role="alert">{error}</p>}
    <div className="device-detail-grid">
      <section className="detail-card"><h3>设备信息</h3><dl className="detail-list"><div><dt>设备 ID</dt><dd>{device.id}</dd></div><div><dt>位置</dt><dd>{device.locationName || '未设置'}</dd></div><div><dt>序列号</dt><dd>{device.serial}</dd></div><div><dt>型号</dt><dd>{device.model}</dd></div><div><dt>最近心跳</dt><dd>{formatTime(device.lastSeen ?? '')}</dd></div><div><dt>更新时间</dt><dd>{formatTime(device.updatedAt)}</dd></div></dl></section>
      <section className="detail-card"><h3>MQTT 连接</h3><dl className="detail-list"><div><dt>同步状态</dt><dd>{device.mqtt?.syncStatus || '未创建'}</dd></div><div><dt>凭据状态</dt><dd>{device.mqtt?.enabled ? '已启用' : '未启用'}</dd></div><div><dt>最后同步</dt><dd>{formatTime(device.mqtt?.lastSyncedAt ?? '')}</dd></div>{device.mqtt?.lastError && <div><dt>同步错误</dt><dd className="inline-error">{device.mqtt.lastError}</dd></div>}</dl><div className="detail-actions"><button className="secondary-button" type="button" onClick={() => void loadCredential()}>获取连接凭据</button></div>{credentialError && <p className="inline-error" role="alert">{credentialError}</p>}{credential && <div className="credential-box"><p><strong>用户名</strong><code>{credential.username}</code></p><p><strong>Client ID</strong><code>{credential.client_id}</code></p><p><strong>Token</strong><code>{showToken ? credential.token : '••••••••'}</code></p><button className="text-button" type="button" onClick={() => setShowToken(current => !current)}>{showToken ? '隐藏 Token' : '显示 Token'}</button><p className="inline-info">Token 仅用于当前设备接入，请通过安全渠道交付给现场设备。</p></div>}</section>
    </div>
    {canManage && <section className="detail-card detail-actions-panel"><div className="section-heading"><div><h3>管理操作</h3><p>命令通过 Go 后端进入 MQTT 出站队列，并等待设备确认。</p></div></div><div className="detail-actions"><button className="secondary-button" type="button" onClick={() => void onCommand(device.id, 'status_app')}>刷新状态</button><button className="secondary-button" type="button" onClick={() => void onCommand(device.id, 'restart_app')}>重启应用</button><button className="secondary-button" type="button" onClick={() => setEditing(current => !current)}>{editing ? '取消编辑' : '编辑设备'}</button><button className="secondary-button danger-text" type="button" disabled={working} onClick={() => void remove()}>删除设备</button></div>{editing && <form className="settings-form compact-form" onSubmit={save}><label>设备名称<input required maxLength={100} value={form.name} onChange={event => setForm(current => ({ ...current, name: event.target.value }))} /></label><label>序列号<input required maxLength={64} value={form.serial} onChange={event => setForm(current => ({ ...current, serial: event.target.value }))} /></label><label>型号<input maxLength={80} value={form.type} onChange={event => setForm(current => ({ ...current, type: event.target.value }))} /></label><label>位置<input maxLength={100} value={form.location} onChange={event => setForm(current => ({ ...current, location: event.target.value }))} /></label><div className="dialog-actions"><button className="primary-button" type="submit" disabled={working}>{working ? '保存中…' : '保存设备'}</button></div></form>}</section>}
  </section>
}
