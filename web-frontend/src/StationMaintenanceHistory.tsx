import { useEffect, useRef, useState } from 'react'
import type { ApiClient } from './api'
import { commandLabels, maintenanceStatus, operationStatus, type Snapshot } from './StationMaintenance'
import { StationHistory } from './StationHistory'

const resultLabels: Record<string, string> = {
  target: '目标', state: '状态', pid: '进程 ID', os_version: 'Windows 版本', boot_id: '启动标识',
  job_count: '队列作业数', windows_status: 'Windows 队列状态码', job_id: '打印作业 ID', resource_id: '资源', installed_version: '已安装版本',
  activation: '激活条件', error_code: '错误代码', error: '错误',
}

export function StationMaintenanceHistory({ client, deviceId, scopeQuery, showReceipts }: {
  client: ApiClient; deviceId: string; scopeQuery: string; showReceipts: boolean
}) {
  const path = `/api/v1/operator/stations/${encodeURIComponent(deviceId)}/maintenance`
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null)
  const [error, setError] = useState('')
  const receiptsHeading = useRef<HTMLHeadingElement>(null)
  useEffect(() => {
    const request = new AbortController()
    client.get<Snapshot>(path + scopeQuery, request.signal).then(value => {
      if (!Array.isArray(value.operations) || !Array.isArray(value.faults)) throw new Error('操作记录响应不完整。')
      if (!request.signal.aborted) setSnapshot(value)
    }).catch(cause => {
      if (!request.signal.aborted) setError(cause instanceof Error ? cause.message : '无法读取操作记录')
    })
    return () => request.abort()
  }, [client, path, scopeQuery])
  const loaded = snapshot !== null
  useEffect(() => {
    if (showReceipts && loaded) receiptsHeading.current?.focus()
  }, [showReceipts, loaded])

  return <>
    <StationHistory client={client} path={path} scopeQuery={scopeQuery} commandLabels={commandLabels} operationStatus={maintenanceStatus} />
    {error && <p className="inline-error" role="alert">{error}</p>}
    {snapshot && <section aria-labelledby="station-operations-title">
      <h4 id="station-operations-title" ref={receiptsHeading} tabIndex={-1}>操作记录</h4>
      {snapshot.operations.length ? <ul>{snapshot.operations.map(operation => <li key={operation.operation_id}>
        <details><summary>{commandLabels[operation.command_type] ?? operation.command_type} · {operationStatus(operation)} · {new Date(operation.created_at).toLocaleString()}</summary>
          <dl className="detail-list"><div><dt>命令 ID</dt><dd>{operation.message_id}</dd></div>
            {operation.active_plan && <div><dt>定价方案</dt><dd>{operation.active_plan}</dd></div>}
            {Object.entries(resultLabels).map(([key, label]) => {
              const value = operation.result?.[key]
              return typeof value === 'number' || typeof value === 'string' ? <div key={key}><dt>{label}</dt><dd>{value}</dd></div> : null
            })}
          </dl>
        </details></li>)}</ul> : <p>暂无操作记录</p>}
      {snapshot.faults.length > 0 && <><h4>维护故障</h4><ul>{snapshot.faults.map(fault => <li key={`${fault.fault_id}:${fault.observed_at}:${fault.state}`}>
        {fault.component} · {fault.code} · {fault.state === 'cleared' ? '已恢复' : fault.severity} · {new Date(fault.observed_at * 1000).toLocaleString()}
      </li>)}</ul></>}
    </section>}
  </>
}
