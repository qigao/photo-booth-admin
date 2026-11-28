import { Button, Input, Picker, Text, View } from '@tarojs/components'
import Taro, { useDidHide, useDidShow } from '@tarojs/taro'
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../../api'
import { ApiError } from '../../http'
import { DeviceHistory } from './history'

const names: Record<string, string> = {
  'app.status': '查询应用', 'app.start': '启动应用', 'app.stop': '停止应用', 'app.restart': '重启应用',
  'app.update': '更新软件',
  'os.status': '查询 Windows', 'os.restart': '重启 Windows', 'os.shutdown': '关闭 Windows',
  'printer.status': '查询队列', 'printer.start': '恢复队列', 'printer.stop': '暂停队列',
  'printer.restart': '重启队列', 'print.cancel': '取消打印', 'print.submit': '提交打印',
  'printer.spooler.restart': '重启打印服务',
  'photo_templates.update': '更新模板', 'background.update': '更新背景', 'screensaver.update': '更新屏保',
}
const statuses: Record<string, string> = {
  online: '在线', offline: '离线', disabled: '禁用', unknown: '未知', pending: '后台已受理',
  sent: '等待设备', accepted: '设备已接受', succeeded: '执行成功', rejected: '设备拒绝', failed: '执行失败',
  uncertain: '待核对', awaiting_verification: '未收到结果，待核对',
}
type Operation = {
  operation_id: string; message_id: string; command_type: string; status: string; created_at: string
  result?: Record<string, string | number>
}
type Host = { cpu_usage_percent?: number; memory?: Capacity; delivery_disk?: Capacity }
type Capacity = { available_bytes: number; total_bytes: number }
type Snapshot = {
  status: string; last_seen?: string; host?: Host; commands: Record<string, string[]>; can_manage: boolean
  maintenance_enabled?: boolean; mqtt_ready?: boolean; capability_status?: 'not_reported' | 'reported' | 'invalid'
  operations: Operation[]; packages: { id: string; name: string; version: string; kind: string; target?: string; platform?: string }[]
  faults: { fault_id: string; component: string; code: string; state: string; observed_at: number }[]
}

function describe(operation: Operation) {
  return maintenanceStatus(operation.status, operation.result?.completion_basis)
}

function maintenanceStatus(status: string, basis?: unknown) {
  if (status === 'succeeded' && (basis === 'windows_restart_request' || basis === 'windows_shutdown_request')) return 'Windows 已接受请求'
  if (status === 'succeeded' && basis === 'spooler_submission') return '已提交至打印队列'
  return statuses[status] || status
}

function capacity(value?: Capacity) {
  return value ? `${(value.available_bytes / 2 ** 30).toFixed(1)} / ${(value.total_bytes / 2 ** 30).toFixed(1)} GiB 可用` : '未知'
}

export function DeviceMaintenance({ id, name, qr }: { id: string; name: string; qr?: string }) {
  const path = '/stations/' + encodeURIComponent(id) + '/maintenance'
  const [visible, setVisible] = useState(true)
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null)
  const [loadError, setLoadError] = useState('')
  const [commandError, setCommandError] = useState('')
  const [type, setType] = useState('')
  const [target, setTarget] = useState('')
  const [packageId, setPackageId] = useState('')
  const [printId, setPrintId] = useState('')
  const [reprint, setReprint] = useState(false)
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const pending = useRef(false)
  const retry = useRef<{ signature: string; key: string } | null>(null)
  const sequence = useRef(0)

  useDidShow(() => setVisible(true))
  useDidHide(() => setVisible(false))
  const refresh = useCallback(async () => {
    const request = ++sequence.current
    try {
      const next = await api<Snapshot>(path)
      if (sequence.current === request) { setSnapshot(next); setLoadError('') }
    } catch (error) {
      if (sequence.current !== request) return
      if (error instanceof ApiError && [401, 403, 404].includes(error.status)) setSnapshot(null)
      setLoadError(error instanceof Error ? error.message : '无法读取设备运维状态')
    }
  }, [path])

  useEffect(() => {
    if (!visible) return
    void refresh()
    const timer = setInterval(() => void refresh(), 10000)
    return () => { ++sequence.current; clearInterval(timer) }
  }, [refresh, visible])

  const commands = Object.keys(snapshot?.commands ?? {})
  const targets = snapshot?.commands[type] ?? []
  const packages = snapshot?.packages.filter(pkg => `${pkg.kind}.update` === type && (type !== 'app.update' || pkg.target === target)) ?? []
  const selectedPackage = packages.find(pkg => pkg.id === packageId)
  const unavailable = !snapshot ? '' : snapshot.status === 'disabled' ? '设备已停用或被阻止。'
    : snapshot.maintenance_enabled === false ? '远程运维未启用。'
    : snapshot.mqtt_ready === false ? '设备 MQTT 身份待同步。'
    : snapshot.capability_status === 'invalid' ? '设备最近一次运维能力报告无效。'
    : commands.length === 0 ? (snapshot.capability_status === 'reported' ? '此设备未开放运维命令。' : '尚未收到设备的运维能力报告。') : ''
  const maySend = !unavailable && commands.includes(type) && (targets.length ? targets.includes(target) : target === '')

  async function send() {
    if (!qr || !maySend || pending.current) return
    if (type.endsWith('.update') && !selectedPackage) { setCommandError('请选择匹配的发布包'); return }
    if ((type === 'print.cancel' || type === 'print.submit') && !printId.trim()) { setCommandError('请输入打印记录 ID'); return }
    if (type === 'print.submit' && reprint && !reason.trim()) { setCommandError('请输入重印原因'); return }
    pending.current = true
    setBusy(true)
    setCommandError('')
    try {
      const confirmation = await Taro.showModal({ title: type === 'print.submit' && reprint ? '重印' : names[type],
        content: [name, target, selectedPackage?.name, selectedPackage?.version].filter(Boolean).join(' · ') })
      if (!confirmation.confirm) return
      const body = { type, target, package_id: packageId, job_id: type === 'print.cancel' ? printId.trim() : '',
        order_id: type === 'print.submit' && !reprint ? printId.trim() : '', reprint_of: type === 'print.submit' && reprint ? printId.trim() : '',
        reason: type === 'print.submit' && reprint ? reason.trim() : '' }
      const signature = JSON.stringify(body)
      if (retry.current?.signature !== signature) {
        retry.current = { signature, key: `${Date.now()}-${Math.random().toString(36).slice(2)}` }
      }
      await api(path, 'POST', { ...body, qr, request_key: retry.current.key })
      retry.current = null
      setType(''); setTarget(''); setPackageId(''); setPrintId(''); setReason(''); setReprint(false)
      await refresh()
    } catch (error) {
      setCommandError(error instanceof Error ? error.message : '操作提交失败')
    } finally {
      pending.current = false
      setBusy(false)
    }
  }

  return <View className='section'>
    <View className='section-title'><Text>设备运维</Text></View>
    {loadError && <View className='page-error'><Text>{loadError}</Text><Button className='secondary' onClick={() => void refresh()}>重试</Button></View>}
    {snapshot && <>
      <View className='card detail'>
        <View className='row'><Text>在线状态</Text><Text>{statuses[snapshot.status]}</Text></View>
        <View className='row'><Text>最后在线</Text><Text>{snapshot.last_seen ? new Date(snapshot.last_seen).toLocaleString() : '暂无心跳'}</Text></View>
        <View className='row'><Text>CPU</Text><Text>{snapshot.host?.cpu_usage_percent == null ? '未知' : `${snapshot.host.cpu_usage_percent.toFixed(1)}%`}</Text></View>
        <View className='row'><Text>内存</Text><Text>{capacity(snapshot.host?.memory)}</Text></View>
        <View className='row'><Text>磁盘</Text><Text>{capacity(snapshot.host?.delivery_disk)}</Text></View>
      </View>
      {qr && snapshot.can_manage && unavailable && <View className='card detail'><Text>{unavailable}</Text></View>}
      {qr && snapshot.can_manage && !unavailable && <View className='card detail'>
        <Picker mode='selector' range={commands.map(command => names[command])} onChange={event => {
          const next = commands[Number(event.detail.value)] ?? ''
          setType(next); setTarget(snapshot.commands[next]?.[0] ?? ''); setPackageId(''); setPrintId(''); setReason(''); setReprint(false)
        }}><View className='row'><Text>运维操作</Text><Text>{names[type] || '选择操作'}</Text></View></Picker>
        {targets.length > 0 && <Picker mode='selector' range={targets} onChange={event => { setTarget(targets[Number(event.detail.value)] ?? ''); setPackageId('') }}>
          <View className='row'><Text>目标</Text><Text>{target}</Text></View>
        </Picker>}
        {type.endsWith('.update') && <Picker mode='selector' disabled={!packages.length} range={packages.map(pkg => [pkg.name, pkg.version, pkg.platform].filter(Boolean).join(' · '))} onChange={event => setPackageId(packages[Number(event.detail.value)]?.id ?? '')}>
          <View className='row'><Text>{type === 'app.update' ? '软件包' : '资源包'}</Text><Text>{selectedPackage?.name || (packages.length ? '选择发布包' : '暂无匹配的发布包')}</Text></View>
        </Picker>}
        {type === 'print.submit' && <Picker mode='selector' range={['首次打印', '重印']} onChange={event => { setReprint(Number(event.detail.value) === 1); setPrintId('') }}><View className='row'><Text>打印方式</Text><Text>{reprint ? '重印' : '首次打印'}</Text></View></Picker>}
        {(type === 'print.cancel' || type === 'print.submit') && <View className='form-field'><Text>{type === 'print.cancel' ? '打印作业 ID' : reprint ? '原打印命令 ID' : '订单 ID'}</Text><Input value={printId} maxlength={reprint || type === 'print.cancel' ? 512 : 128} onInput={event => setPrintId(event.detail.value)} /></View>}
        {type === 'print.submit' && reprint && <View className='form-field'><Text>重印原因</Text><Input value={reason} maxlength={512} onInput={event => setReason(event.detail.value)} /></View>}
        {commandError && <View className='page-error'>{commandError}</View>}
        {type && <Button className='primary' loading={busy} disabled={busy || !maySend || (type.endsWith('.update') && !selectedPackage)} onClick={() => void send()}>提交操作</Button>}
      </View>}
      <DeviceHistory path={path} visible={visible} commands={names} operationStatus={maintenanceStatus} />
      {snapshot.operations.length > 0 && <>
        <View className='section-title'><Text>操作记录</Text></View>
        {snapshot.operations.map(operation => <View key={operation.operation_id} className='card detail'>
          <View className='row'><Text>{names[operation.command_type]}</Text><Text>{describe(operation)}</Text></View>
          <Text className='muted' selectable>{operation.message_id}</Text>
          {Object.entries({ target: '目标', state: '状态', os_version: 'Windows 版本', boot_id: '启动标识', job_id: '作业 ID',
            job_count: '队列作业数', installed_version: '已安装版本', activation: '激活条件', error: '错误' }).map(([key, label]) => {
            const value = operation.result?.[key]
            return value == null ? null : <View className='row' key={key}><Text>{label}</Text><Text selectable>{value}</Text></View>
          })}
        </View>)}
      </>}
      {snapshot.faults.length > 0 && <>
        <View className='section-title'><Text>维护故障</Text></View>
        {snapshot.faults.map(fault => <View className='card list-row' key={`${fault.fault_id}:${fault.observed_at}:${fault.state}`}>
          <Text>{fault.component} · {fault.code}</Text><Text>{fault.state === 'cleared' ? '已恢复' : '故障'}</Text>
        </View>)}
      </>}
    </>}
  </View>
}
