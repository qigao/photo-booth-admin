import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import { ApiError, type ApiClient } from './api'
import { WorkspaceTabPanel, WorkspaceTabs } from './WorkspaceTabs'
import { devicePricingCommand } from './devicePricing'
import { normalizeOperatorSettings, type PricePlan } from './settings'

export const commandLabels: Record<string, string> = {
  'pricing.update': '发布定价',
  'app.status': '查询应用', 'app.start': '启动应用', 'app.stop': '停止应用', 'app.restart': '重启应用',
  'app.update': '更新软件',
  'os.status': '查询 Windows', 'os.restart': '重启 Windows', 'os.shutdown': '关闭 Windows',
  'printer.status': '查询队列', 'printer.start': '恢复队列', 'printer.stop': '暂停队列',
  'printer.restart': '重启队列', 'print.cancel': '取消打印', 'print.submit': '提交打印',
  'printer.spooler.restart': '重启打印服务',
  'photo_templates.update': '更新模板', 'background.update': '更新背景', 'screensaver.update': '更新屏保',
}
export const commandGroups = [
  { id: 'windows', label: 'Windows', commands: ['os.status', 'os.restart', 'os.shutdown'] },
  { id: 'apps', label: '应用', commands: ['app.status', 'app.start', 'app.stop', 'app.restart'] },
  { id: 'print', label: '打印', commands: ['printer.status', 'printer.start', 'printer.stop', 'printer.restart', 'printer.spooler.restart', 'print.submit', 'print.cancel'] },
  { id: 'updates', label: '资源更新', commands: ['app.update', 'photo_templates.update', 'background.update', 'screensaver.update'] },
] as const
type MachineGroup = typeof commandGroups[number]
export type MachineGroupId = MachineGroup['id']
export type CommandGroupId = MachineGroupId | 'pricing'
const statusLabels: Record<string, string> = {
  online: '在线', offline: '离线', disabled: '禁用', unknown: '未知',
  pending: '后台已受理', sent: '等待设备', accepted: '设备已接受', succeeded: '执行成功',
  applied: '已应用', rejected: '设备拒绝', failed: '执行失败', uncertain: '待核对', awaiting_verification: '未收到结果，待核对',
}
export type Operation = {
  operation_id: string; message_id: string; command_type: string; status: string; created_at: string
  active_plan?: string
  completed_at?: string
  expires_at?: string
  receipt_status?: string
  result?: Record<string, unknown>
}
export type Snapshot = {
  status: string; last_seen?: string; received_at?: string; can_manage: boolean
  maintenance_enabled?: boolean
  mqtt_ready?: boolean
  capability_status?: 'not_reported' | 'reported' | 'invalid'
  host?: { cpu_usage_percent?: number; memory?: Capacity; delivery_disk?: Capacity }
  commands: Record<string, string[]>
  packages: { id: string; name: string; version: string; kind: string; target?: string; platform?: string }[]
  faults: { fault_id: string; component: string; code: string; severity: string; state: string; observed_at: number }[]
  operations: Operation[]
}
export type CommandOptions = {
  can_manage: boolean
  disabled: boolean
  maintenance_enabled: boolean
  mqtt_ready: boolean
  capability_status: Snapshot['capability_status']
  commands: Snapshot['commands']
}
type Capacity = { total_bytes: number; available_bytes: number }

function capacity(value?: Capacity) {
  return value ? `${(value.available_bytes / 2 ** 30).toFixed(1)} / ${(value.total_bytes / 2 ** 30).toFixed(1)} GiB 可用` : '未知'
}

export function operationStatus(operation: Operation) {
  return maintenanceStatus(operation.receipt_status ?? operation.status, operation.result?.completion_basis)
}

const resultLabels: Record<string, string> = {
  target: '目标', state: '状态', pid: '进程 ID', os_version: 'Windows 版本', boot_id: '启动标识',
  job_count: '队列作业数', windows_status: 'Windows 队列状态码', job_id: '打印作业 ID', resource_id: '资源', installed_version: '已安装版本',
  activation: '激活条件', error_code: '错误代码', error: '错误',
}

export function OperationDetails({ operation }: { operation: Operation }) {
  return <dl className="detail-list">
    {operation.message_id && <div><dt>命令 ID</dt><dd>{operation.message_id}</dd></div>}
    {operation.active_plan && <div><dt>定价方案</dt><dd>{operation.active_plan}</dd></div>}
    {Object.entries(resultLabels).map(([key, label]) => {
      const value = operation.result?.[key]
      return typeof value === 'number' || typeof value === 'string' ? <div key={key}><dt>{label}</dt><dd>{value}</dd></div> : null
    })}
  </dl>
}

export function maintenanceStatus(status: string, basis?: unknown) {
  if (status === 'succeeded') {
    if (basis === 'windows_restart_request' || basis === 'windows_shutdown_request') return 'Windows 已接受请求'
    if (basis === 'spooler_submission') return '已提交至打印队列'
  }
  return statusLabels[status] ?? status
}

const machineStateLabels: Record<string, string> = { running: '运行中', stopped: '已停止', paused: '已暂停', cancelled: '已取消' }

function recordTime(value?: string) {
  return value ? new Date(value).toLocaleString('zh-CN') : '未知'
}

function machineState(value: unknown) {
  return typeof value === 'string' ? machineStateLabels[value] ?? value : '未知'
}

function MachineFacts({ group, snapshot }: { group: MachineGroup; snapshot: Snapshot }) {
  if (group.id === 'updates') return null
  if (group.id === 'windows') {
    const observations = snapshot.operations.filter(operation => operation.command_type === 'os.status'
      && operation.status === 'succeeded' && typeof operation.result?.boot_id === 'string')
      .sort((first, second) => Date.parse(second.completed_at ?? second.created_at) - Date.parse(first.completed_at ?? first.created_at))
    const [current, previous] = observations
    return <dl className="detail-list machine-facts">
      <div><dt>Windows 版本</dt><dd>{String(current?.result?.os_version ?? '未知')}</dd></div>
      <div><dt>最近查询的启动标识</dt><dd>{String(current?.result?.boot_id ?? '未知')}</dd></div>
      {previous && <div><dt>前一次查询的启动标识</dt><dd>{String(previous.result?.boot_id)}</dd></div>}
      {current && <div><dt>查询回执时间</dt><dd>{recordTime(current.completed_at ?? current.created_at)}</dd></div>}
    </dl>
  }

  const print = group.id === 'print'
  const prefix = print ? 'printer.' : 'app.'
  const configuredTargets = group.commands.flatMap(name => snapshot.commands[name] ?? [])
  const observed = new Map<string, Operation>()
  for (const operation of snapshot.operations) {
    const state = operation.result?.state
    const target = operation.result?.target
    if (!operation.command_type.startsWith(prefix) || operation.command_type === 'app.update' || operation.status !== 'succeeded'
      || typeof target !== 'string' || typeof state !== 'string') continue
    const previous = observed.get(target)
    if (!previous || Date.parse(operation.completed_at ?? operation.created_at) > Date.parse(previous.completed_at ?? previous.created_at)) {
      observed.set(target, operation)
    }
  }
  const targets = [...new Set([...configuredTargets, ...observed.keys()])]
  if (targets.length === 0) return null

  return <div className="table-scroll machine-facts"><table className="legacy-table">
    <caption className="sr-only">{print ? '打印队列最近状态' : '应用最近状态'}</caption>
    <thead><tr><th scope="col">{print ? '队列' : '应用'}</th><th scope="col">最近状态</th>
      <th scope="col">{print ? '作业数' : '进程 ID'}</th><th scope="col">回执时间</th></tr></thead>
    <tbody>{targets.map(target => {
      const operation = observed.get(target)
      const count = print ? operation?.result?.job_count : operation?.result?.pid
      return <tr key={target}><th scope="row">{target}</th><td>{machineState(operation?.result?.state)}</td>
        <td>{typeof count === 'number' ? count : '—'}</td><td>{recordTime(operation?.completed_at ?? operation?.created_at)}</td></tr>
    })}</tbody>
  </table></div>
}


export function StationMaintenance({ client, deviceId, liveUpdate, scopeQuery }: {
  client: ApiClient; deviceId: string; liveUpdate: string; scopeQuery: string
}) {
  const path = maintenancePath(deviceId) + scopeQuery
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null)
  const [error, setError] = useState('')
  const [groupId, setGroupId] = useState<MachineGroupId>('windows')
  const sequence = useRef(0)
  const refresh = useCallback(async () => {
    const request = ++sequence.current
    try {
      const next = await client.get<Snapshot>(path)
      if (request === sequence.current) { setSnapshot(next); setError('') }
    } catch (cause) {
      if (request !== sequence.current) return
      if (cause instanceof ApiError && [401, 403, 404].includes(cause.status)) setSnapshot(null)
      setError(cause instanceof Error ? cause.message : '无法获取设备运维状态')
    }
  }, [client, path])

  useEffect(() => {
    void refresh()
    const timer = window.setInterval(() => { if (document.visibilityState === 'visible') void refresh() }, 10000)
    return () => { ++sequence.current; window.clearInterval(timer) }
  }, [refresh])

  useEffect(() => {
    if (!liveUpdate) return
    const timer = window.setTimeout(() => { void refresh() }, 250)
    return () => window.clearTimeout(timer)
  }, [liveUpdate, refresh])

  const group = commandGroups.find(entry => entry.id === groupId)!
  return <section className="machine-maintenance" aria-labelledby="station-maintenance-title">
    <h3 id="station-maintenance-title">机器运维</h3>
    {error && <p className="inline-error" role="alert">{error} <button type="button" onClick={() => void refresh()}>重试</button></p>}
    {!snapshot && !error && <p role="status">正在读取运维状态…</p>}
    {snapshot && <>
      <dl className="detail-list">
        <div><dt>设备状态</dt><dd>{statusLabels[snapshot.status]}</dd></div>
        <div><dt>最后在线</dt><dd>{snapshot.last_seen ? recordTime(snapshot.last_seen) : '暂无心跳'}</dd></div>
        {snapshot.received_at && <div><dt>后台收到心跳</dt><dd>{recordTime(snapshot.received_at)}</dd></div>}
        <div><dt>CPU</dt><dd>{snapshot.host?.cpu_usage_percent == null ? '未知' : `${snapshot.host.cpu_usage_percent.toFixed(1)}%`}</dd></div>
        <div><dt>内存</dt><dd>{capacity(snapshot.host?.memory)}</dd></div>
        <div><dt>磁盘</dt><dd>{capacity(snapshot.host?.delivery_disk)}</dd></div>
      </dl>
      <WorkspaceTabs id="machine-status" label="机器状态" tabs={commandGroups.filter(entry => entry.id !== 'updates')} active={groupId} onChange={setGroupId} />
      <WorkspaceTabPanel id="machine-status" tab={group.id} label={group.label} active>
        <MachineFacts group={group} snapshot={snapshot} />
      </WorkspaceTabPanel>
    </>}
  </section>
}

function maintenancePath(deviceId: string) {
  return `/api/v1/operator/stations/${encodeURIComponent(deviceId)}/maintenance`
}

export function StationCommandForm({ client, deviceId, deviceName, groupId, options, releaseId, planId, onSubmitted, onBusyChange }: {
  client: ApiClient; deviceId: string; deviceName: string; groupId: CommandGroupId; options?: CommandOptions; releaseId: string; planId: string
  onSubmitted: (operation: Operation) => void; onBusyChange: (busy: boolean) => void
}) {
  const path = maintenancePath(deviceId)
  const snapshotPath = releaseId ? `${path}?${new URLSearchParams({ package_id: releaseId })}` : path
  const pricing = groupId === 'pricing'
  const [catalog, setCatalog] = useState<Snapshot['packages'] | null>(null)
  const [plans, setPlans] = useState<Record<string, PricePlan>>({})
  const [chosenPlanId, setChosenPlanId] = useState(planId)
  const [loadError, setLoadError] = useState('')
  const [commandError, setCommandError] = useState('')
  const [selectedType, setType] = useState('')
  const [selectedTarget, setTarget] = useState('')
  const [packageId, setPackageId] = useState('')
  const [printId, setPrintId] = useState('')
  const [reprint, setReprint] = useState(false)
  const [reason, setReason] = useState('')
  const [confirming, setConfirming] = useState(false)
  const [busy, setBusy] = useState(false)
  const [revision, setRevision] = useState(0)
  const retry = useRef<{ key: string; signature: string } | null>(null)
  const confirmationHeading = useRef<HTMLHeadingElement>(null)
  const firstField = useRef<HTMLSelectElement>(null)
  const allowed = commandGroups.find(group => group.id === groupId)?.commands.filter(name => Object.hasOwn(options?.commands ?? {}, name)) ?? []
  const needsCatalog = groupId === 'updates' && allowed.length > 0
  const canLoad = options?.can_manage === true && !options.disabled

  useEffect(() => {
    if (!canLoad || (!pricing && !needsCatalog)) return
    const request = new AbortController()
    setLoadError('')
    const read = pricing
      ? client.get<unknown>('/api/v1/operator/settings', request.signal).then(settings => {
        if (!request.signal.aborted) setPlans(normalizeOperatorSettings(settings).price_plans)
      })
      : client.get<Snapshot>(snapshotPath, request.signal).then(value => {
        if (!Array.isArray(value.packages)) throw new Error('发布包列表响应不完整。')
        if (!request.signal.aborted) setCatalog(value.packages)
      })
    read.catch(cause => {
      if (!request.signal.aborted) setLoadError(cause instanceof Error ? cause.message : pricing ? '无法读取定价方案' : '无法读取发布包')
    })
    return () => request.abort()
  }, [client, snapshotPath, pricing, revision, canLoad, needsCatalog])

  const release = releaseId ? catalog?.find(pkg => pkg.id === releaseId) : undefined
  const type = pricing ? 'pricing.update' : releaseId ? release ? `${release.kind}.update` : '' : selectedType
  const targets = options?.commands[type] ?? []
  const target = type === 'app.update' && release ? release.target ?? '' : selectedTarget
  const resourceUpdate = !pricing && type.endsWith('.update')
  const packages = catalog?.filter(pkg => `${pkg.kind}.update` === type && (type !== 'app.update' || pkg.target === target)) ?? []
  const selectedPackage = packages.find(pkg => pkg.id === (releaseId || packageId))
  const plan = Object.hasOwn(plans, chosenPlanId) ? plans[chosenPlanId] : undefined
  const mayManage = canLoad && (pricing ? Boolean(plan)
    : !!type && allowed.some(name => name === type) && (!resourceUpdate || !!selectedPackage))
  const maySend = mayManage && (targets.length ? targets.includes(target) : target === '')
  const hasForm = canLoad && (pricing || (allowed.length > 0 && (!releaseId || catalog === null || mayManage)))
  const emptyMessage = releaseId ? '所选发布包不适用于此设备。'
    : pricing ? '暂无可下发的定价方案。'
    : options?.capability_status === 'reported' ? '此设备未开放此类运维命令。'
    : '尚未收到设备的运维能力报告。'

  useEffect(() => {
    if (confirming) confirmationHeading.current?.focus()
    else if (hasForm) firstField.current?.focus()
  }, [confirming, hasForm])

  function chooseCommand(name: string) {
    const availableTargets = options?.commands[name] ?? []
    setType(name)
    setTarget(availableTargets.length === 1 ? availableTargets[0] : '')
    setPackageId('')
    setPrintId('')
    setReason('')
    setReprint(false)
  }

  function confirm(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!maySend) return
    setCommandError('')
    setConfirming(true)
  }

  async function send() {
    if (busy || !maySend) return
    const payload = { type, target, package_id: selectedPackage?.id ?? '',
      job_id: type === 'print.cancel' ? printId.trim() : '',
      order_id: type === 'print.submit' && !reprint ? printId.trim() : '',
      reprint_of: type === 'print.submit' && reprint ? printId.trim() : '', reason: type === 'print.submit' && reprint ? reason.trim() : '' }
    const signature = pricing ? chosenPlanId : JSON.stringify(payload)
    if (retry.current?.signature !== signature) retry.current = { signature, key: crypto.randomUUID() }
    setBusy(true)
    onBusyChange(true)
    setCommandError('')
    try {
      const key = retry.current.key
      let operation: Operation
      if (pricing) {
        const command = devicePricingCommand(chosenPlanId)
        operation = await client.post<Operation>(`/api/v1/operator/stations/${encodeURIComponent(deviceId)}/command`, {
          ...command, payload: { ...command.payload, id: key },
        })
      } else {
        operation = await client.post<Operation>(path, { ...payload, request_key: key })
      }
      onSubmitted(operation)
    } catch (error) {
      setCommandError(error instanceof Error ? error.message : '操作提交失败，请重试')
    } finally {
      setBusy(false)
      onBusyChange(false)
    }
  }

  if (!options) return <p role="status">设备运维能力暂不可用，请刷新设备列表。</p>
  if (!options.can_manage) return <p className="empty-state">当前账号没有设备运维权限。</p>
  if (options.disabled) return <p className="empty-state" role="status">设备已停用或被阻止。</p>
  if (!pricing && !options.maintenance_enabled) return <p className="empty-state">
    远程运维未启用。可在<a href={`/devices/${encodeURIComponent(deviceId)}`}>设备资料</a>启用。
  </p>
  if (!pricing && !options.mqtt_ready) return <p className="empty-state" role="status">
    设备 MQTT 身份待同步。可在<a href={`/devices/${encodeURIComponent(deviceId)}#device-mqtt`}>设备资料</a>同步。
  </p>
  if (!pricing && options.capability_status === 'invalid') return <p className="empty-state" role="status">设备最近一次运维能力报告无效。</p>
  if (!hasForm) return <p className="empty-state" role="status">{emptyMessage}</p>

  if (confirming) return <>
    <h3 ref={confirmationHeading} tabIndex={-1}>确认{type === 'print.submit' && reprint ? '重印' : commandLabels[type]}</h3>
    <p>{deviceName}{target ? ` · ${target}` : ''}</p>
    {selectedPackage && <p>{selectedPackage.name} · {selectedPackage.version}</p>}
    {pricing && <p>{plan?.note || chosenPlanId}</p>}
    {type.startsWith('os.') && type !== 'os.status' && <p>操作可能中断设备服务。请根据在线状态和启动标识人工核对执行情况。</p>}
    {commandError && <p className="inline-error" role="alert">{commandError}</p>}
    <div className="dialog-actions">
      <ActionButton type="button" className="secondary-button" disabled={busy} onClick={() => setConfirming(false)}>返回选择</ActionButton>
      <ActionButton type="button" className="primary-button" disabled={busy} onClick={() => void send()}>确认提交</ActionButton>
    </div>
  </>

  return <form className="settings-form compact-form machine-command-form" onSubmit={confirm}>
    {pricing ? <label>定价方案<select ref={firstField} required value={chosenPlanId} onChange={event => setChosenPlanId(event.target.value)}>
      <option value="">选择方案</option>{Object.entries(plans).map(([id, value]) => <option key={id} value={id}>{value.note || id}</option>)}
    </select></label> : release
      ? <p className="field-wide"><strong>{commandLabels[type]}</strong> · {release.name} · {release.version}{release.platform ? ` · ${release.platform}` : ''}</p>
      : releaseId ? !loadError && <p role="status">正在读取选定的发布包…</p> : <label>操作<select ref={firstField} required value={type} onChange={event => chooseCommand(event.target.value)}>
        <option value="">选择操作</option>{allowed.map(name => <option key={name} value={name}>{commandLabels[name]}</option>)}
      </select></label>}
    {targets.length > 0 && (release && type === 'app.update'
      ? <p>目标 · {target}</p>
      : <label>目标<select ref={release ? firstField : undefined} required value={target} onChange={event => { setTarget(event.target.value); setPackageId('') }}>
        <option value="">选择目标</option>{targets.map(value => <option key={value}>{value}</option>)}</select></label>)}
    {resourceUpdate && !release && <label>{type === 'app.update' ? '软件包' : '资源包'}<select required value={packageId} onChange={event => setPackageId(event.target.value)}>
      <option value="">{catalog === null ? '正在读取发布包…' : packages.length ? '选择发布包' : '暂无匹配的已上传发布包'}</option>
      {packages.map(pkg => <option key={pkg.id} value={pkg.id}>{pkg.name} · {pkg.version}{pkg.platform ? ` · ${pkg.platform}` : ''}</option>)}</select></label>}
    {type === 'print.submit' && <label>打印方式<select value={reprint ? 'reprint' : 'submit'} onChange={event => { setReprint(event.target.value === 'reprint'); setPrintId('') }}><option value="submit">首次打印</option><option value="reprint">重印</option></select></label>}
    {(type === 'print.cancel' || type === 'print.submit') && <label>{type === 'print.cancel' ? '打印作业 ID' : reprint ? '原打印命令 ID' : '订单 ID'}<input required maxLength={reprint || type === 'print.cancel' ? 512 : 128} value={printId} onChange={event => setPrintId(event.target.value)} /></label>}
    {type === 'print.submit' && reprint && <label>重印原因<input required maxLength={512} value={reason} onChange={event => setReason(event.target.value)} /></label>}
    {loadError && <p className="inline-error" role="alert">{loadError} <button type="button" onClick={() => setRevision(value => value + 1)}>重试</button></p>}
    <div><ActionButton className="primary-button" type="submit" disabled={!maySend}>核对并下发</ActionButton></div>
  </form>
}
