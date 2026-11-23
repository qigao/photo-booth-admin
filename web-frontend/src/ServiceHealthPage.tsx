import { useEffect, useRef, useState } from 'react'
import { ActionButton } from './ActionButton'
import type { ApiClient } from './api'

const healthPath = '/api/v1/service-health'
type ServiceStatus = 'ok' | 'degraded' | 'failed' | 'disabled'
type CheckResult = { service: string; status: ServiceStatus; checked_at?: string; last_ok_at?: string }
type HealthReport = { services: CheckResult[]; recorded?: boolean }

const services = [
  { id: 'database', label: '应用数据库' },
  { id: 'mqtt', label: 'MQTT' },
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

function localTime(value?: string) {
  if (!value) return '—'
  const time = new Date(value)
  return <time dateTime={value}>{time.toLocaleString('zh-CN')}</time>
}

export function ServiceHealthPage({ client }: { client: ApiClient }) {
  const [checks, setChecks] = useState<Partial<Record<ServiceID, CheckResult>>>({})
  const [activeService, setActiveService] = useState<ServiceID | null>(null)
  const [historyLoading, setHistoryLoading] = useState(true)
  const [completed, setCompleted] = useState(0)
  const [historyError, setHistoryError] = useState('')
  const [unrecorded, setUnrecorded] = useState(false)
  const checkRequest = useRef<AbortController | null>(null)
  const lastCheckedAt = Object.values(checks).reduce((latest, result) =>
    Math.max(latest, result?.checked_at ? Date.parse(result.checked_at) || 0 : 0), 0)

  useEffect(() => {
    const request = new AbortController()
    setHistoryLoading(true)
    setHistoryError('')
    client.get<HealthReport>(healthPath, request.signal).then(report => {
      if (request.signal.aborted) return
      const known: Partial<Record<ServiceID, CheckResult>> = {}
      for (const { id } of services) {
        known[id] = report.services.find(result => result.service === id)
      }
      setChecks(known)
    }).catch(cause => {
      if (!request.signal.aborted) setHistoryError(cause instanceof Error ? cause.message : '无法读取服务检查历史')
    }).finally(() => {
      if (!request.signal.aborted) setHistoryLoading(false)
    })
    return () => {
      request.abort()
      checkRequest.current?.abort()
      checkRequest.current = null
    }
  }, [client])

  async function runChecks() {
    if (historyLoading || checkRequest.current) return
    const request = new AbortController()
    checkRequest.current = request
    setCompleted(0)
    setUnrecorded(false)
    setHistoryError('')
    try {
      for (const { id } of services) {
        if (request.signal.aborted) return
        setActiveService(id)
        let result: CheckResult
        try {
          const report = await client.post<HealthReport>(`${healthPath}?service=${id}`, {}, request.signal)
          if (report.services.length !== 1 || report.services[0].service !== id) {
            throw new Error('Service check did not return exactly the requested item')
          }
          result = report.services[0]
          if (!request.signal.aborted && report.recorded === false) setUnrecorded(true)
        } catch {
          result = { service: id, status: 'failed' }
        }
        if (request.signal.aborted) return
        setChecks(current => ({
          ...current,
          [id]: { ...result, last_ok_at: result.last_ok_at ?? current[id]?.last_ok_at },
        }))
        setCompleted(count => count + 1)
      }
    } finally {
      if (checkRequest.current === request) {
        checkRequest.current = null
        setActiveService(null)
      }
    }
  }

  const checking = activeService !== null
  return <section className="page-panel" aria-labelledby="service-health-title">
    <header className="page-heading">
      <h2 id="service-health-title">服务检查</h2>
      <ActionButton type="button" className="secondary-button" aria-disabled={historyLoading || checking}
        onClick={() => void runChecks()}>检查</ActionButton>
    </header>
    <p role="status">
      {checking ? `正在检查服务，已完成 ${completed} / ${services.length}`
        : historyLoading ? '正在读取检查历史…'
          : lastCheckedAt > 0 ? <>最近检查 {localTime(new Date(lastCheckedAt).toISOString())}</>
            : '等待检查'}
    </p>
    {historyError && <p role="alert" className="inline-error">{historyError}</p>}
    {unrecorded && <p role="alert" className="inline-error">部分检查结果未能保存。</p>}
    <div className="table-scroll">
      <table className="legacy-table service-health-table">
        <caption className="sr-only">平台服务状态</caption>
        <thead><tr><th scope="col">服务</th><th scope="col">状态</th><th scope="col">上次正常时间</th></tr></thead>
        <tbody>{services.map(({ id, label }) => {
          const result = checks[id]
          const status = activeService === id ? { label: '检查中', style: 'unknown' }
            : result ? statusLabels[result.status] ?? { label: '未知', style: 'unknown' }
              : { label: '待检查', style: 'offline' }
          return <tr key={id}>
            <th scope="row">{label}</th>
            <td><span className={`status-badge ${status.style}`}>{status.label}</span></td>
            <td>{localTime(result?.last_ok_at)}</td>
          </tr>
        })}</tbody>
      </table>
    </div>
  </section>
}
