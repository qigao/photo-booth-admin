import { useEffect, useRef, useState } from 'react'
import type { ApiClient } from './api'
import { commandLabels, maintenanceStatus, OperationDetails, operationStatus, type Snapshot } from './StationMaintenance'
import { StationHistory } from './StationHistory'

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
    {error && <p className="inline-error" role="alert">{error}</p>}
    {snapshot && <section aria-labelledby="station-operations-title">
      <h4 id="station-operations-title" ref={receiptsHeading} tabIndex={-1}>操作记录</h4>
      {snapshot.operations.length ? <div className="table-scroll"><table className="legacy-table">
        <caption className="sr-only">设备操作记录</caption>
        <thead><tr><th scope="col">下发时间</th><th scope="col">操作</th><th scope="col">状态</th><th scope="col">回执</th></tr></thead>
        <tbody>{snapshot.operations.map(operation => <tr key={operation.operation_id}>
          <td><time dateTime={operation.created_at}>{new Date(operation.created_at).toLocaleString('zh-CN')}</time></td>
          <th scope="row">{commandLabels[operation.command_type] ?? operation.command_type}</th>
          <td>{operationStatus(operation)}</td>
          <td><details><summary>查看回执</summary><OperationDetails operation={operation} /></details></td>
        </tr>)}</tbody>
      </table></div> : <p>暂无操作记录</p>}
      {snapshot.faults.length > 0 && <><h4>维护故障</h4><ul>{snapshot.faults.map(fault => <li key={`${fault.fault_id}:${fault.observed_at}:${fault.state}`}>
        {fault.component} · {fault.code} · {fault.state === 'cleared' ? '已恢复' : fault.severity} · {new Date(fault.observed_at * 1000).toLocaleString()}
      </li>)}</ul></>}
    </section>}
    <StationHistory client={client} path={path} scopeQuery={scopeQuery} commandLabels={commandLabels} operationStatus={maintenanceStatus} />
  </>
}
