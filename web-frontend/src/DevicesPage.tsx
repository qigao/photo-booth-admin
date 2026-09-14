import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { deviceManagementDialogCopy, deviceStatus, filterLegacyDevices, normalizeLegacyDevicesResponse, type DeviceFilters, type LegacyDevice } from './devices'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { stationScopeQuery } from './stations'
import { useModalDialog } from './useModalDialog'

type DevicesPageProps = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean; onCommand: (deviceId: string, type: string) => Promise<void> }

const emptyFilters: DeviceFilters = { q: '', locationId: '', credentialStatus: '' }

export function DevicesPage({ client, canManage, isPlatformAdmin, onCommand }: DevicesPageProps) {
  const [devices, setDevices] = useState<LegacyDevice[]>([])
  const initialOperatorId = typeof window === 'undefined' ? '' : new URLSearchParams(window.location.search).get('operator_id')?.trim() ?? ''
  const [operators, setOperators] = useState<Operator[]>([])
  const [operatorId, setOperatorId] = useState(initialOperatorId)
  const [operatorLoading, setOperatorLoading] = useState(isPlatformAdmin)
  const [filters, setFilters] = useState<DeviceFilters>(emptyFilters)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [registerOpen, setRegisterOpen] = useState(false)
  const [registering, setRegistering] = useState(false)
  const [registerError, setRegisterError] = useState('')
  const [form, setForm] = useState({ name: '', serial: '', model: 'booth', location: '' })
  const [commandTarget, setCommandTarget] = useState<{ device: LegacyDevice; kind: 'status' | 'restart' } | null>(null)
  const [commanding, setCommanding] = useState(false)
  const registrationModal = useModalDialog(registerOpen, () => { if (!registering) setRegisterOpen(false) })
  const commandModal = useModalDialog(Boolean(commandTarget), () => { if (!commanding) setCommandTarget(null) })

  useEffect(() => {
    if (!isPlatformAdmin) { setOperatorLoading(false); return }
    let cancelled = false
    setOperatorLoading(true)
    client.get<unknown>('/api/v1/operator/distributors').then(response => {
      if (cancelled) return
      const values = normalizeOperatorsResponse(response)
      setOperators(values)
      setOperatorId(current => current && values.some(operator => operator.id === current) ? current : values[0]?.id ?? '')
    }).catch(cause => { if (!cancelled) setError(cause instanceof ApiError ? cause.message : '运营商列表暂不可用，请稍后重试') }).finally(() => { if (!cancelled) setOperatorLoading(false) })
    return () => { cancelled = true }
  }, [client, isPlatformAdmin])

  const load = () => {
    if (isPlatformAdmin && !operatorId) { setDevices([]); setLoading(false); return }
    setLoading(true)
    setError('')
    client.get<unknown>(`/api/v1/operator/stations${stationScopeQuery(isPlatformAdmin, operatorId)}`).then(response => setDevices(normalizeLegacyDevicesResponse(response))).catch(cause => {
      setError(cause instanceof ApiError && cause.status === 403 ? '当前角色没有设备查看权限。' : '设备列表暂不可用，请稍后重试。')
    }).finally(() => setLoading(false))
  }

  useEffect(() => {
    load()
    const timer = window.setInterval(load, 10000)
    return () => window.clearInterval(timer)
  }, [client, isPlatformAdmin, operatorId])

  const locations = useMemo(() => Array.from(new Map(devices.filter(device => device.locationName).map(device => [device.locationId || device.locationName, { id: device.locationId, name: device.locationName }])).values()), [devices])
  const visibleDevices = useMemo(() => filterLegacyDevices(devices, filters), [devices, filters])

  const submitRegistration = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setRegistering(true)
    setRegisterError('')
    try {
      await client.post('/api/v1/operator/stations', { name: form.name.trim(), type: form.model, location: form.location.trim(), serial: form.serial.trim(), ...(isPlatformAdmin && operatorId ? { tenant_id: operatorId } : {}) })
      setRegisterOpen(false)
      setForm({ name: '', serial: '', model: 'booth', location: '' })
      load()
    } catch (cause) {
      setRegisterError(cause instanceof ApiError ? cause.message : '设备注册失败，请稍后重试。')
    } finally {
      setRegistering(false)
    }
  }

  const submitCommand = async () => {
    if (!commandTarget) return
    setCommanding(true)
    setError('')
    try {
      await onCommand(commandTarget.device.id, commandTarget.kind === 'status' ? 'status_app' : 'restart_app')
      setCommandTarget(null)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '设备命令发送失败，请稍后重试。')
    } finally {
      setCommanding(false)
    }
  }

  const deviceLink = (deviceId: string, suffix = '') => `/devices/${encodeURIComponent(deviceId)}${suffix}${isPlatformAdmin && operatorId ? `?operator_id=${encodeURIComponent(operatorId)}` : ''}`
  return <section className="page-panel devices-page" aria-labelledby="devices-title" aria-busy={loading || operatorLoading}>
    <header className="page-heading"><div><p className="eyebrow">设备运行</p><h2 id="devices-title">设备</h2><p className="page-description">按门店查看实体拍照设备、在线状态和诊断信息。</p></div>{canManage && <button ref={registrationModal.triggerRef} className="primary-button" type="button" onClick={() => { setRegisterError(''); setRegisterOpen(true) }}>注册设备</button>}</header>
    {isPlatformAdmin && <label className="configuration-scope" htmlFor="devices-operator">运营商<select id="devices-operator" value={operatorId} onChange={event => { setOperatorId(event.target.value); setDevices([]); setRegisterOpen(false) }} disabled={operatorLoading} required><option value="">请选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
    <p className="inline-info">打开设备可查看实时状态与诊断信息；设备列表每 10 秒自动刷新。</p>
    <div className="device-filters" role="search">
      <label className="sr-only" htmlFor="device-search">搜索设备</label><input id="device-search" className="filter-input" type="search" placeholder="搜索名称、序列号或型号…" value={filters.q} onChange={event => setFilters(current => ({ ...current, q: event.target.value }))} />
      <label className="sr-only" htmlFor="device-location">按门店筛选</label><select id="device-location" className="filter-select" value={filters.locationId} onChange={event => setFilters(current => ({ ...current, locationId: event.target.value }))}><option value="">全部门店</option>{locations.map(location => <option key={location.id || location.name} value={location.id || location.name}>{location.name}</option>)}</select>
      <label className="sr-only" htmlFor="device-credential">按凭据状态筛选</label><select id="device-credential" className="filter-select" value={filters.credentialStatus} onChange={event => setFilters(current => ({ ...current, credentialStatus: event.target.value }))}><option value="">全部凭据状态</option><option value="not-issued">未签发</option><option value="active">已签发</option><option value="revoked">已吊销</option></select>
      <button className="secondary-button" type="button" onClick={load} disabled={loading}>刷新</button>
    </div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {isPlatformAdmin && !operatorId ? <p className="empty-state">请选择运营商后查看和管理设备。</p> : loading ? <div className="device-table-skeleton skeleton" aria-label="正在加载设备" /> : visibleDevices.length === 0 ? <p className="empty-state">没有符合当前筛选条件的设备。</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">设备列表</caption><thead><tr><th scope="col">设备</th><th scope="col">门店</th><th scope="col">状态</th><th scope="col">凭据</th><th scope="col">最后在线</th><th scope="col">操作</th></tr></thead><tbody>{visibleDevices.map(device => { const state = deviceStatus(device); return <tr key={device.id}><th scope="row"><a className="device-link" href={deviceLink(device.id)}>{device.name}</a><small>{device.model} · {device.serial}</small></th><td>{device.locationName || '未指定'}</td><td><span className={`status-badge ${state.tone}`}>{state.label}</span></td><td>{device.credentialStatus === 'active' ? '已签发' : device.credentialStatus === 'revoked' ? '已吊销' : '未签发'}</td><td>{device.lastSeen ? new Date(device.lastSeen).toLocaleString() : '暂无心跳'}</td><td><div className="table-actions"><button className="text-button" type="button" onClick={event => { commandModal.rememberTrigger(event.currentTarget); setCommandTarget({ device, kind: 'status' }) }}>状态检查</button>{canManage && <><a className="text-button" href={deviceLink(device.id, '/print-settings')}>打印设置</a><button className="text-button danger-text" type="button" onClick={event => { commandModal.rememberTrigger(event.currentTarget); setCommandTarget({ device, kind: 'restart' }) }}>重启</button></>}</div></td></tr> })}</tbody></table></div>}
    {registerOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={registrationModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="register-device-title" aria-busy={registering}><div className="dialog-heading"><h3 id="register-device-title">注册设备</h3><button className="text-button" type="button" onClick={() => setRegisterOpen(false)} disabled={registering} aria-label="关闭设备注册窗口">×</button></div><p>每个序列号只能对应一台实体设备。</p><form className="settings-form compact-form" onSubmit={submitRegistration}><label>设备名称<input required maxLength={100} value={form.name} onChange={event => setForm(current => ({ ...current, name: event.target.value }))} placeholder="大堂拍照机" /></label><label>序列号<input required maxLength={64} pattern="[A-Za-z0-9][A-Za-z0-9._-]*" value={form.serial} onChange={event => setForm(current => ({ ...current, serial: event.target.value }))} placeholder="PB-001" /></label><label>型号<select value={form.model} onChange={event => setForm(current => ({ ...current, model: event.target.value }))}><option value="booth">Booth</option><option value="mini">Mini</option><option value="pro">Pro</option></select></label><label>门店<input maxLength={100} value={form.location} onChange={event => setForm(current => ({ ...current, location: event.target.value }))} placeholder="一楼大堂" /></label>{registerError && <p className="inline-error" role="alert">{registerError}</p>}<div className="dialog-actions"><button className="secondary-button" type="button" onClick={() => setRegisterOpen(false)} disabled={registering}>取消</button><button className="primary-button" type="submit" disabled={registering}>{registering ? '注册中…' : '注册设备'}</button></div></form></dialog></div>}
    {commandTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={commandModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="device-command-title" aria-busy={commanding}><div className="dialog-heading"><h3 id="device-command-title">{deviceManagementDialogCopy(commandTarget.kind).title}</h3><button className="text-button" type="button" onClick={() => setCommandTarget(null)} disabled={commanding} aria-label="关闭设备命令窗口">×</button></div><p>{commandTarget.device.name} · {deviceManagementDialogCopy(commandTarget.kind).description}</p>{error && <p className="inline-error" role="alert">{error}</p>}<div className="dialog-actions"><button className="secondary-button" type="button" onClick={() => setCommandTarget(null)} disabled={commanding}>取消</button><button className="primary-button" type="button" onClick={() => void submitCommand()} disabled={commanding}>{commanding ? '发送中…' : deviceManagementDialogCopy(commandTarget.kind).confirmLabel}</button></div></dialog></div>}
  </section>
}
