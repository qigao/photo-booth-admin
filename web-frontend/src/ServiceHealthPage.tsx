import { useEffect, useState } from 'react'
import { ActionButton } from './ActionButton'
import type { ApiClient } from './api'

type ServiceStatus = 'ok' | 'degraded' | 'failed' | 'disabled'
type HealthReport = { checked_at: string; services: Array<{ service: string; status: ServiceStatus; code: string }> }
type CheckResult = { status: ServiceStatus; message: string; checkedAt?: string }

const services = [
  { id: 'database', label: '应用数据库' },
  { id: 'mqtt', label: 'MQTT' },
  { id: 'flowie', label: 'Flowie 管理' },
  { id: 's3', label: 'S3 对象访问' },
  { id: 'rustfs', label: 'RustFS 管理' },
] as const
type ServiceID = (typeof services)[number]['id']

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
  s3_probe_not_configured: '尚未指定用于检查的 S3 对象。',
  s3_probe_accessible: '业务账号可以读取探针对象的元数据。',
  s3_probe_forbidden: '探针对象返回 HTTP 403。请核对对象是否存在及业务账号的读取权限。',
  s3_probe_not_found: '探针对象未找到（HTTP 404）。',
  s3_probe_check_failed: 'S3 对象访问检查失败。',
  rustfs_configuration_invalid: '管理连接配置无效。',
  rustfs_disabled: '设备账号同步已停用。',
  rustfs_management_ready: '管理接口检查通过。',
  rustfs_management_forbidden: '管理接口拒绝访问（HTTP 403）。',
  rustfs_management_failed: '管理接口检查失败。',
}

export function ServiceHealthPage({ client }: { client: ApiClient }) {
  const [checks, setChecks] = useState<Partial<Record<ServiceID, CheckResult>>>({})
  const [activeService, setActiveService] = useState<ServiceID | null>(null)
  const [revision, setRevision] = useState(0)
  const completed = Object.keys(checks).length
  const loading = completed < services.length
  const lastCheckedAt = Object.values(checks).reduce((latest, result) => {
    return Math.max(latest, result?.checkedAt ? Date.parse(result.checkedAt) || 0 : 0)
  }, 0)

  useEffect(() => {
    const request = new AbortController()
    setChecks({})
    setActiveService(null)

    async function checkInOrder() {
      for (const { id } of services) {
        if (request.signal.aborted) return
        setActiveService(id)
        let outcome: CheckResult
        try {
          const report = await client.get<HealthReport>(`/api/v1/service-health?service=${id}`, request.signal)
          const result = report.services[0]
          if (report.services.length !== 1 || result.service !== id) {
            throw new Error('Service check did not return exactly the requested item')
          }
          outcome = {
            status: result.status,
            message: messages[result.code] ?? '检查结果不可用。',
            checkedAt: report.checked_at,
          }
        } catch {
          outcome = { status: 'failed', message: '无法获取检查结果，请重试。' }
        }
        if (request.signal.aborted) return
        setChecks(current => ({ ...current, [id]: outcome }))
      }
      setActiveService(null)
    }

    // Give the browser a frame to paint the waiting rows before any probe starts.
    let start = window.requestAnimationFrame(() => {
      start = window.requestAnimationFrame(() => void checkInOrder())
    })
    return () => {
      window.cancelAnimationFrame(start)
      request.abort()
    }
  }, [client, revision])

  return <section className="page-panel" aria-labelledby="service-health-title">
    <header className="page-heading">
      <h2 id="service-health-title">服务检查</h2>
      <ActionButton type="button" className="secondary-button" aria-disabled={loading} onClick={() => {
        if (loading) return
        setChecks({})
        setRevision(value => value + 1)
      }}>重新检查</ActionButton>
    </header>
    <p role="status">
      {loading ? (activeService === null ? '等待检查' : `正在检查服务，已完成 ${completed} / ${services.length}`)
        : lastCheckedAt > 0 ? <>检查时间 <time dateTime={new Date(lastCheckedAt).toISOString()}>{new Date(lastCheckedAt).toLocaleString('zh-CN')}</time></>
          : '检查请求已结束。'}
    </p>
    <div className="table-scroll">
      <table className="legacy-table service-health-table">
        <caption className="sr-only">平台服务检查结果</caption>
        <thead><tr><th scope="col">服务</th><th scope="col">状态</th><th scope="col">检查结果</th></tr></thead>
        <tbody>{services.map(({ id, label }) => {
          const result = checks[id]
          const status = result
            ? statusLabels[result.status] ?? { label: '未知', style: 'unknown' }
            : { label: activeService === id ? '检查中' : '待检查', style: 'offline' }
          return <tr key={id}>
            <th scope="row">{label}</th>
            <td><span className={`status-badge ${status.style}`}>{status.label}</span></td>
            <td>{result?.message}</td>
          </tr>
        })}</tbody>
      </table>
    </div>
  </section>
}
