import { useEffect, useState } from 'react'
import { ActionButton } from './ActionButton'
import type { ApiClient } from './api'

type ServiceStatus = 'ok' | 'degraded' | 'failed' | 'disabled'
type HealthReport = { checked_at: string; services: Array<{ service: string; status: ServiceStatus }> }
type CheckResult = { status: ServiceStatus; checkedAt?: string }

const services = [
  { id: 'database', label: '应用数据库' },
  { id: 'mqtt', label: 'MQTT' },
  { id: 'flowie', label: 'Flowie 管理' },
  { id: 's3', label: 'S3 访问' },
  { id: 'rustfs', label: 'RustFS 管理' },
] as const
type ServiceID = (typeof services)[number]['id']

const statusLabels: Record<ServiceStatus, { label: string; style: string }> = {
  ok: { label: '正常', style: 'online' },
  degraded: { label: '待确认', style: 'unknown' },
  failed: { label: '异常', style: 'fault' },
  disabled: { label: '未启用', style: 'offline' },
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
          outcome = { status: result.status, checkedAt: report.checked_at }
        } catch {
          outcome = { status: 'failed' }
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
        <caption className="sr-only">平台服务状态</caption>
        <thead><tr><th scope="col">服务</th><th scope="col">状态</th></tr></thead>
        <tbody>{services.map(({ id, label }) => {
          const result = checks[id]
          const status = result
            ? statusLabels[result.status] ?? { label: '未知', style: 'unknown' }
            : { label: activeService === id ? '检查中' : '待检查', style: 'offline' }
          return <tr key={id}>
            <th scope="row">{label}</th>
            <td><span className={`status-badge ${status.style}`}>{status.label}</span></td>
          </tr>
        })}</tbody>
      </table>
    </div>
  </section>
}
