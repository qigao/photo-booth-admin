import { useEffect, useState } from 'react'
import { ActionButton } from './ActionButton'
import type { ApiClient } from './api'

type ServiceStatus = 'ok' | 'degraded' | 'failed' | 'disabled'
type HealthReport = { checked_at: string; services: Array<{ service: string; status: ServiceStatus; code: string }> }

const serviceLabels: Record<string, string> = {
  database: '应用数据库',
  config_database: '配置数据库',
  mqtt: 'MQTT',
  flowie: 'Flowie 管理',
  s3: 'S3 默认桶',
  rustfs: 'RustFS 管理',
}

const statusLabels: Record<ServiceStatus, { label: string; style: string }> = {
  ok: { label: '正常', style: 'online' },
  degraded: { label: '待确认', style: 'unknown' },
  failed: { label: '异常', style: 'fault' },
  disabled: { label: '未启用', style: 'offline' },
}

const messages: Record<string, string> = {
  database_connected: '数据库连接正常。',
  database_unavailable: '数据库连接失败。',
  mqtt_ready: '已连接，订阅就绪。',
  mqtt_subscribing: '连接已建立，正在订阅。',
  mqtt_subscription_failed: '已连接，订阅失败。',
  mqtt_disconnected: '后端尚未连接 Broker。',
  flowie_not_configured: '管理连接尚未配置。',
  flowie_inspection_failed: '管理接口检查失败。',
  flowie_credential_unverified: '服务账号凭据未通过验证。',
  flowie_acl_unconfirmed: '服务账号凭据有效，ACL 发布尚未确认。',
  flowie_verified: '服务账号凭据有效，ACL 已发布。',
  s3_not_configured: 'S3 客户端尚未初始化。',
  s3_bucket_accessible: '业务账号可以访问默认桶。',
  s3_bucket_forbidden: '默认桶返回 HTTP 403。请核对业务账号的 s3:ListBucket 权限。',
  s3_bucket_not_found: '默认桶返回 HTTP 404。',
  s3_bucket_check_failed: '默认桶访问检查失败。',
  rustfs_configuration_invalid: '管理连接配置无效。',
  rustfs_disabled: '设备账号同步已停用。',
  rustfs_management_ready: '管理接口检查通过。',
  rustfs_management_forbidden: '管理接口拒绝访问（HTTP 403）。',
  rustfs_management_failed: '管理接口检查失败。',
}

export function ServiceHealthPage({ client }: { client: ApiClient }) {
  const [report, setReport] = useState<HealthReport | null>(null)
  const [revision, setRevision] = useState(0)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)

  useEffect(() => {
    let active = true
    client.get<HealthReport>('/api/v1/service-health').then(result => {
      if (active) setReport(result)
    }).catch(() => {
      if (active) setError(true)
    }).finally(() => {
      if (active) setLoading(false)
    })
    return () => { active = false }
  }, [client, revision])

  return <section className="page-panel" aria-labelledby="service-health-title">
    <header className="page-heading">
      <h2 id="service-health-title">服务检查</h2>
      <ActionButton type="button" className="secondary-button" aria-disabled={loading} onClick={() => {
        if (loading) return
        setLoading(true)
        setError(false)
        setRevision(value => value + 1)
      }}>重新检查</ActionButton>
    </header>
    <p role="status">
      {loading ? '正在检查服务…' : report && <>
        {error ? '上次检查 ' : '检查时间 '}<time dateTime={report.checked_at}>{new Date(report.checked_at).toLocaleString('zh-CN')}</time>
      </>}
    </p>
    {error && <p role="alert" className="inline-error">无法获取服务检查结果，请重试。</p>}
    {report && <div className="table-scroll" aria-busy={loading}>
      <table className="legacy-table service-health-table">
        <caption className="sr-only">平台服务检查结果</caption>
        <thead><tr><th scope="col">服务</th><th scope="col">状态</th><th scope="col">检查结果</th></tr></thead>
        <tbody>{report.services.map(row => {
          const status = statusLabels[row.status] ?? { label: '未知', style: 'unknown' }
          return <tr key={row.service}>
            <th scope="row">{serviceLabels[row.service] ?? row.service}</th>
            <td><span className={`status-badge ${status.style}`}>{status.label}</span></td>
            <td>{messages[row.code] ?? '检查结果不可用。'}</td>
          </tr>
        })}</tbody>
      </table>
    </div>}
  </section>
}
