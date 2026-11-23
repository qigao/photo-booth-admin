import { useEffect, useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import type { ApiClient } from './api'

const endpoint = '/api/v1/mqtt/service-account'

type ManagementConfig = {
  control_endpoint: string
  management_rpc_endpoint: string
  business_domain: string
  management_principal: string
  management_password_configured: boolean
}
type Status = {
  broker_endpoint: string
  configured_broker_endpoint: string
  mqtt_status: string
  service_account: ManagementConfig & {
    flowie_configured: boolean
    flowie_credential_valid: boolean
    flowie_policy_published: boolean
    last_checked_at: string
    error?: string
  }
}

const mqttLabels: Record<string, string> = {
  disconnected: '未连接', connected: '已连接，订阅就绪', subscribing: '正在订阅', subscription_failed: '订阅失败',
}
const statusFailure = '读取 MQTT 服务器状态失败。'

function managementFields(value: ManagementConfig): ManagementConfig {
  const { control_endpoint, management_rpc_endpoint, business_domain, management_principal, management_password_configured } = value
  return { control_endpoint, management_rpc_endpoint, business_domain, management_principal, management_password_configured }
}

export function MQTTSettingsPage({ client }: { client: ApiClient }) {
  const [status, setStatus] = useState<Status | null>(null)
  const [form, setForm] = useState<ManagementConfig | null>(null)
  const [broker, setBroker] = useState('')
  const [secret, setSecret] = useState('')
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => {
    let active = true
    client.get<Status>(endpoint).then(result => {
      if (active) {
        setStatus(result)
        setBroker(result.configured_broker_endpoint)
        setForm(managementFields(result.service_account))
      }
    }).catch(() => { if (active) setError(statusFailure) })
      .finally(() => { if (active) setLoading(false) })
    return () => { active = false }
  }, [client])

  function update<K extends keyof ManagementConfig>(field: K, value: ManagementConfig[K]) {
    setForm(current => current && { ...current, [field]: value })
    setNotice('')
  }

  async function check() {
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const result = await client.get<Status>(endpoint)
      if (!status) setBroker(result.configured_broker_endpoint)
      setStatus(result)
      setForm(current => current ?? managementFields(result.service_account))
      setNotice('状态已更新。')
    } catch { setError(statusFailure) }
    finally { setBusy(false) }
  }

  async function saveBroker(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await client.put(`${endpoint}/broker`, { endpoint: broker.trim() })
      setNotice('Broker 配置已保存。后端重启后会使用新地址。')
      try {
        const result = await client.get<Status>(endpoint)
        setStatus(result)
        setBroker(result.configured_broker_endpoint)
      } catch { setError(statusFailure) }
    } catch (cause) { setError(cause instanceof Error ? cause.message : '无法保存 Broker 配置。') }
    finally { setBusy(false) }
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!form) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const { management_password_configured: _, ...fields } = form
      const result = await client.put<{ management_config: ManagementConfig }>(`${endpoint}/config`, { ...fields, management_password: secret })
      setForm(result.management_config)
      setSecret('')
      setStatus(null)
      setNotice('配置已保存。')
      try { setStatus(await client.get<Status>(endpoint)) }
      catch { setError(statusFailure) }
    } catch (cause) { setError(cause instanceof Error ? cause.message : '无法保存 Flowie 管理配置。') }
    finally { setBusy(false) }
  }

  return <section className="page-panel" aria-labelledby="mqtt-settings-title" aria-busy={loading || busy}>
    <header className="page-heading">
      <h2 id="mqtt-settings-title">MQTT 服务器</h2>
      <ActionButton type="button" className="secondary-button" disabled={loading || busy} onClick={() => void check()}>检查状态</ActionButton>
    </header>
    {notice && <p role="status">{notice}</p>}
    {error && <p role="alert" className="inline-error">{error}</p>}
    {loading && <p>正在读取 MQTT 配置…</p>}
    {status && <dl className="detail-list">
      <div><dt>当前 MQTT Broker</dt><dd>{status.broker_endpoint || '未启动'}</dd></div>
      {status.configured_broker_endpoint !== status.broker_endpoint &&
        <div><dt>重启后使用</dt><dd>{status.configured_broker_endpoint}</dd></div>}
      <div><dt>后端连接与订阅</dt><dd>{mqttLabels[status.mqtt_status] ?? '未知'}</dd></div>
      <div><dt>Flowie 管理检查</dt><dd>{!status.service_account.flowie_configured ? '未配置' : status.service_account.error ? '检查失败' : '已连接'}</dd></div>
      <div><dt>服务账号凭据</dt><dd>{status.service_account.flowie_credential_valid ? '有效' : '未验证'}</dd></div>
      <div><dt>ACL 发布</dt><dd>{status.service_account.flowie_policy_published ? '已发布' : '未确认'}</dd></div>
      <div><dt>检查时间</dt><dd>{new Date(status.service_account.last_checked_at).toLocaleString('zh-CN')}</dd></div>
    </dl>}
    {status && <form className="settings-form compact-form" onSubmit={event => void saveBroker(event)}>
      <label className="field-wide">MQTT Broker 地址<input type="url" maxLength={2048} disabled={busy}
        value={broker} aria-describedby="mqtt-broker-help" onChange={event => { setBroker(event.target.value); setNotice('') }} /></label>
      <p id="mqtt-broker-help">远程地址使用 mqtts://主机:端口。留空恢复部署默认地址。保存后重启 Web 后端生效。</p>
      <div className="form-actions"><ActionButton type="submit" className="primary-button" disabled={busy}>保存 Broker</ActionButton></div>
    </form>}
    {form && <form className="settings-form compact-form storage-settings-form" onSubmit={event => void save(event)}>
      <fieldset disabled={busy} className="field-wide">
        <legend>Flowie 管理连接</legend>
        <label>管理地址<input type="url" required maxLength={2048} value={form.control_endpoint} onChange={event => update('control_endpoint', event.target.value)} /></label>
        <label>管理 RPC 地址<input type="url" maxLength={2048} value={form.management_rpc_endpoint} onChange={event => update('management_rpc_endpoint', event.target.value)} /></label>
        <label>业务域<input required maxLength={255} value={form.business_domain} onChange={event => update('business_domain', event.target.value)} /></label>
        <label>管理账号<input required autoComplete="off" maxLength={255} value={form.management_principal} onChange={event => update('management_principal', event.target.value)} /></label>
        <label>管理密码<input type="password" autoComplete="new-password" required={!form.management_password_configured} value={secret}
          placeholder={form.management_password_configured ? '留空保留已保存密码' : ''} onChange={event => { setSecret(event.target.value); setNotice('') }} /></label>
      </fieldset>
      <div className="form-actions"><ActionButton type="submit" className="primary-button" disabled={busy}>保存配置</ActionButton></div>
    </form>}
  </section>
}
