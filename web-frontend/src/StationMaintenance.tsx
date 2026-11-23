import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import { ApiError, type ApiClient } from './api'
import { useModalDialog } from './useModalDialog'
import { StationHistory } from './StationHistory'

const commandLabels: Record<string, string> = {
  'app.status': '查询应用', 'app.start': '启动应用', 'app.stop': '停止应用', 'app.restart': '重启应用',
  'app.update': '更新软件',
  'os.status': '查询 Windows', 'os.restart': '重启 Windows', 'os.shutdown': '关闭 Windows',
  'printer.status': '查询队列', 'printer.start': '恢复队列', 'printer.stop': '暂停队列',
  'printer.restart': '重启队列', 'print.cancel': '取消打印', 'print.submit': '提交打印',
  'photo_templates.update': '更新模板', 'background.update': '更新背景', 'screensaver.update': '更新屏保',
}
const statusLabels: Record<string, string> = {
  online: '在线', offline: '离线', disabled: '禁用', unknown: '未知',
  pending: '后台已受理', sent: '等待设备', accepted: '设备已接受', succeeded: '执行成功',
  rejected: '设备拒绝', failed: '执行失败', uncertain: '待核对', awaiting_verification: '未收到结果，待核对',
}
type Operation = {
  operation_id: string; message_id: string; command_type: string; status: string; created_at: string
  result?: Record<string, unknown>
}
type Snapshot = {
  status: string; last_seen?: string; received_at?: string; can_manage: boolean
  host?: { cpu_usage_percent?: number; memory?: Capacity; delivery_disk?: Capacity }
  commands: Record<string, string[]>
  packages: { id: string; name: string; version: string; kind: string; target?: string; platform?: string }[]
  faults: { fault_id: string; component: string; code: string; severity: string; state: string; observed_at: number }[]
  operations: Operation[]
}
type Capacity = { total_bytes: number; available_bytes: number }

function capacity(value?: Capacity) {
  return value ? `${(value.available_bytes / 2 ** 30).toFixed(1)} / ${(value.total_bytes / 2 ** 30).toFixed(1)} GiB 可用` : '未知'
}

function operationStatus(operation: Operation) {
  return maintenanceStatus(operation.status, operation.result?.completion_basis)
}

function maintenanceStatus(status: string, basis?: unknown) {
  if (status === 'succeeded') {
    if (basis === 'windows_restart_request' || basis === 'windows_shutdown_request') return 'Windows 已接受请求'
    if (basis === 'spooler_submission') return '已提交至打印队列'
  }
  return statusLabels[status] ?? status
}

const resultLabels: Record<string, string> = {
  target: '目标', state: '状态', pid: '进程 ID', os_version: 'Windows 版本', boot_id: '启动标识',
  job_count: '队列作业数', job_id: '打印作业 ID', resource_id: '资源', installed_version: '已安装版本',
  activation: '激活条件', error_code: '错误代码', error: '错误',
}

export function StationMaintenance({ client, deviceId, deviceName, canManage, liveUpdate }: {
  client: ApiClient; deviceId: string; deviceName: string; canManage: boolean; liveUpdate: string
}) {
  const path = `/api/v1/operator/stations/${encodeURIComponent(deviceId)}/maintenance`
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null)
  const [loadError, setLoadError] = useState('')
  const [commandError, setCommandError] = useState('')
  const [announcement, setAnnouncement] = useState('')
  const [type, setType] = useState('')
  const [target, setTarget] = useState('')
  const [packageId, setPackageId] = useState('')
  const [printId, setPrintId] = useState('')
  const [reprint, setReprint] = useState(false)
  const [reason, setReason] = useState('')
  const [confirming, setConfirming] = useState(false)
  const [busy, setBusy] = useState(false)
  const modal = useModalDialog(confirming, () => { if (!busy) setConfirming(false) })
  const retry = useRef<{ key: string; signature: string } | null>(null)
  const sequence = useRef(0)
  const refresh = useCallback(async () => {
    const request = ++sequence.current
    try {
      const next = await client.get<Snapshot>(path)
      if (request === sequence.current) { setSnapshot(next); setLoadError('') }
    } catch (error) {
      if (request !== sequence.current) return
      if (error instanceof ApiError && [401, 403, 404].includes(error.status)) {
        setSnapshot(null)
        setConfirming(false)
      }
      setLoadError(error instanceof Error ? error.message : '无法获取设备运维状态')
    }
  }, [client, path])

  useEffect(() => {
    void refresh()
    const poll = window.setInterval(() => { if (document.visibilityState === 'visible') void refresh() }, 10000)
    window.addEventListener('focus', refresh)
    return () => { ++sequence.current; window.clearInterval(poll); window.removeEventListener('focus', refresh) }
  }, [refresh])

  useEffect(() => {
    if (!liveUpdate) return
    const timer = window.setTimeout(() => { void refresh() }, 250)
    return () => window.clearTimeout(timer)
  }, [liveUpdate, refresh])

  const targets = snapshot?.commands[type] ?? []
  const resourceUpdate = type.endsWith('.update')
  const packages = snapshot?.packages.filter(pkg => `${pkg.kind}.update` === type && (type !== 'app.update' || pkg.target === target)) ?? []
  const selectedPackage = packages.find(pkg => pkg.id === packageId)

  function confirm(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!type) return
    const button = event.currentTarget.querySelector<HTMLButtonElement>('button[type="submit"]')
    if (button) modal.rememberTrigger(button)
    setCommandError('')
    setConfirming(true)
  }

  async function send() {
    if (busy) return
    if (resourceUpdate && !selectedPackage) { setCommandError('所选发布包已不可用'); return }
    const payload = { type, target, package_id: resourceUpdate ? packageId : '',
      job_id: type === 'print.cancel' ? printId.trim() : '',
      order_id: type === 'print.submit' && !reprint ? printId.trim() : '',
      reprint_of: type === 'print.submit' && reprint ? printId.trim() : '', reason: type === 'print.submit' && reprint ? reason.trim() : '' }
    const signature = JSON.stringify(payload)
    if (retry.current?.signature !== signature) retry.current = { signature, key: crypto.randomUUID() }
    setBusy(true)
    setCommandError('')
    try {
      const operation = await client.post<Operation>(path, { ...payload, request_key: retry.current.key })
      retry.current = null
      setConfirming(false)
      setAnnouncement(operationStatus(operation))
      await refresh()
    } catch (error) {
      setCommandError(error instanceof Error ? error.message : '操作提交失败，请重试')
    } finally {
      setBusy(false)
    }
  }

  return <section className="detail-card" aria-labelledby="station-maintenance-title">
    <h3 id="station-maintenance-title">设备运维</h3>
    <p role="status">{announcement}</p>
    {loadError && <p className="inline-error" role="alert">{loadError} <button type="button" onClick={() => void refresh()}>重试</button></p>}
    {!snapshot && !loadError && <p role="status">正在读取运维状态…</p>}
    {snapshot && <>
      <dl className="detail-list">
        <div><dt>设备状态</dt><dd>{statusLabels[snapshot.status]}</dd></div>
        <div><dt>最后在线</dt><dd>{snapshot.last_seen ? new Date(snapshot.last_seen).toLocaleString() : '暂无心跳'}</dd></div>
        <div><dt>CPU</dt><dd>{snapshot.host?.cpu_usage_percent == null ? '未知' : `${snapshot.host.cpu_usage_percent.toFixed(1)}%`}</dd></div>
        <div><dt>内存</dt><dd>{capacity(snapshot.host?.memory)}</dd></div>
        <div><dt>磁盘</dt><dd>{capacity(snapshot.host?.delivery_disk)}</dd></div>
      </dl>
      {canManage && snapshot.can_manage && Object.keys(snapshot.commands).length > 0 && <form className="settings-form compact-form" onSubmit={confirm}>
        <label>操作<select required value={type} onChange={event => {
          const next = event.target.value
          setType(next); setTarget(snapshot.commands[next]?.[0] ?? ''); setPackageId(''); setPrintId(''); setReason(''); setReprint(false)
        }}><option value="">选择操作</option>{Object.keys(snapshot.commands).map(name => <option key={name} value={name}>{commandLabels[name]}</option>)}</select></label>
        {targets.length > 0 && <label>目标<select required value={target} onChange={event => { setTarget(event.target.value); setPackageId('') }}>{targets.map(value => <option key={value}>{value}</option>)}</select></label>}
        {resourceUpdate && <label>{type === 'app.update' ? '软件包' : '资源包'}<select required value={packageId} onChange={event => setPackageId(event.target.value)}>
          <option value="">{packages.length ? '选择发布包' : '暂无匹配的已上传发布包'}</option>
          {packages.map(pkg => <option key={pkg.id} value={pkg.id}>{pkg.name} · {pkg.version}{pkg.platform ? ` · ${pkg.platform}` : ''}</option>)}</select></label>}
        {type === 'print.submit' && <label>打印方式<select value={reprint ? 'reprint' : 'submit'} onChange={event => { setReprint(event.target.value === 'reprint'); setPrintId('') }}><option value="submit">首次打印</option><option value="reprint">重印</option></select></label>}
        {(type === 'print.cancel' || type === 'print.submit') && <label>{type === 'print.cancel' ? '打印作业 ID' : reprint ? '原打印命令 ID' : '订单 ID'}<input required maxLength={reprint || type === 'print.cancel' ? 512 : 128} value={printId} onChange={event => setPrintId(event.target.value)} /></label>}
        {type === 'print.submit' && reprint && <label>重印原因<input required maxLength={512} value={reason} onChange={event => setReason(event.target.value)} /></label>}
        <div><ActionButton className="primary-button" type="submit" disabled={resourceUpdate && !selectedPackage}>提交操作</ActionButton></div>
      </form>}
      <StationHistory client={client} path={path} commandLabels={commandLabels} operationStatus={maintenanceStatus} />
      <h4>操作记录</h4>
      {snapshot.operations.length ? <ul>{snapshot.operations.map(operation => <li key={operation.operation_id}>
        <details><summary>{commandLabels[operation.command_type]} · {operationStatus(operation)} · {new Date(operation.created_at).toLocaleString()}</summary>
          <dl className="detail-list"><div><dt>命令 ID</dt><dd>{operation.message_id}</dd></div>
            {Object.entries(resultLabels).map(([key, label]) => {
              const value = operation.result?.[key]
              return typeof value === 'number' || typeof value === 'string' ? <div key={key}><dt>{label}</dt><dd>{value}</dd></div> : null
            })}
          </dl>
        </details></li>)}</ul> : <p>暂无操作记录</p>}
      {snapshot.faults.length > 0 && <><h4>维护故障</h4><ul>{snapshot.faults.map(fault => <li key={`${fault.fault_id}:${fault.observed_at}:${fault.state}`}>
        {fault.component} · {fault.code} · {fault.state === 'cleared' ? '已恢复' : fault.severity} · {new Date(fault.observed_at * 1000).toLocaleString()}
      </li>)}</ul></>}
    </>}
    {confirming && <div className="dialog-backdrop" role="presentation"><dialog ref={modal.dialogRef} className="inline-dialog" aria-labelledby="station-maintenance-confirm" aria-busy={busy}>
      <h3 id="station-maintenance-confirm">确认{type === 'print.submit' && reprint ? '重印' : commandLabels[type]}</h3>
      <p>{deviceName}{target ? ` · ${target}` : ''}</p>
      {selectedPackage && <p>{selectedPackage.name} · {selectedPackage.version}</p>}
      {type.startsWith('os.') && type !== 'os.status' && <p>操作可能中断设备服务。</p>}
      {commandError && <p className="inline-error" role="alert">{commandError}</p>}
      <div className="dialog-actions">
        <ActionButton type="button" className="secondary-button" disabled={busy} onClick={() => setConfirming(false)}>取消</ActionButton>
        <ActionButton type="button" className="primary-button" disabled={busy} onClick={() => void send()}>确认提交</ActionButton>
      </div>
    </dialog></div>}
  </section>
}
