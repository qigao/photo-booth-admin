import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { deviceManagementDialogCopy, deviceStatus, filterLegacyDevices, normalizeLegacyDevicesResponse, type DeviceFilters, type LegacyDevice } from './devices'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { stationScopeQuery } from './stations'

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
    <header className="page-heading"><div><p className="eyebrow">YOUR FLEET, IN FOCUS</p><h2 id="devices-title">Devices</h2><p className="page-description">Physical photo booths, organized by location.</p></div>{canManage && <button className="primary-button" type="button" onClick={() => { setRegisterError(''); setRegisterOpen(true) }}>Register device</button>}</header>
    {isPlatformAdmin && <label className="configuration-scope" htmlFor="devices-operator">运营商<select id="devices-operator" value={operatorId} onChange={event => { setOperatorId(event.target.value); setDevices([]); setRegisterOpen(false) }} disabled={operatorLoading} required><option value="">请选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
    <p className="inline-info">Open a device for live status and diagnostics. The device list refreshes every 10 seconds.</p>
    <div className="device-filters" role="search">
      <label className="sr-only" htmlFor="device-search">Search devices</label><input id="device-search" className="filter-input" type="search" placeholder="Search name, serial or model…" value={filters.q} onChange={event => setFilters(current => ({ ...current, q: event.target.value }))} />
      <label className="sr-only" htmlFor="device-location">Filter by location</label><select id="device-location" className="filter-select" value={filters.locationId} onChange={event => setFilters(current => ({ ...current, locationId: event.target.value }))}><option value="">All locations</option>{locations.map(location => <option key={location.id || location.name} value={location.id || location.name}>{location.name}</option>)}</select>
      <label className="sr-only" htmlFor="device-credential">Filter by credential</label><select id="device-credential" className="filter-select" value={filters.credentialStatus} onChange={event => setFilters(current => ({ ...current, credentialStatus: event.target.value }))}><option value="">All credentials</option><option value="not-issued">Not issued</option><option value="active">Issued</option><option value="revoked">Revoked</option></select>
      <button className="secondary-button" type="button" onClick={load} disabled={loading}>Refresh</button>
    </div>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {isPlatformAdmin && !operatorId ? <p className="empty-state">请选择运营商后查看和管理设备。</p> : loading ? <div className="device-table-skeleton skeleton" aria-label="Loading devices" /> : visibleDevices.length === 0 ? <p className="empty-state">No devices match these filters.</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">Device inventory</caption><thead><tr><th scope="col">Device</th><th scope="col">Location</th><th scope="col">Status</th><th scope="col">Credential</th><th scope="col">Last seen</th><th scope="col">Actions</th></tr></thead><tbody>{visibleDevices.map(device => { const state = deviceStatus(device); return <tr key={device.id}><th scope="row"><a className="device-link" href={deviceLink(device.id)}>{device.name}</a><small>{device.model} · {device.serial}</small></th><td>{device.locationName || 'Not specified'}</td><td><span className={`status-badge ${state.tone}`}>{state.label}</span></td><td>{device.credentialStatus === 'active' ? 'Issued' : device.credentialStatus === 'revoked' ? 'Revoked' : 'Not issued'}</td><td>{device.lastSeen ? new Date(device.lastSeen).toLocaleString() : 'No heartbeat'}</td><td><div className="table-actions"><button className="text-button" type="button" onClick={() => setCommandTarget({ device, kind: 'status' })}>Run check</button>{canManage && <><a className="text-button" href={deviceLink(device.id, '/print-settings')}>Print settings</a><button className="text-button danger-text" type="button" onClick={() => setCommandTarget({ device, kind: 'restart' })}>Restart</button></>}</div></td></tr> })}</tbody></table></div>}
    {registerOpen && <div className="dialog-backdrop" role="presentation"><dialog className="inline-dialog" open aria-labelledby="register-device-title"><div className="dialog-heading"><h3 id="register-device-title">Register device</h3><button className="text-button" type="button" onClick={() => setRegisterOpen(false)} aria-label="Close registration">×</button></div><p>A unique serial identifies one physical machine.</p><form className="settings-form compact-form" onSubmit={submitRegistration}><label>Device name<input required maxLength={100} value={form.name} onChange={event => setForm(current => ({ ...current, name: event.target.value }))} placeholder="Lobby photo booth" /></label><label>Serial number<input required maxLength={64} pattern="[A-Za-z0-9][A-Za-z0-9._-]*" value={form.serial} onChange={event => setForm(current => ({ ...current, serial: event.target.value }))} placeholder="PB-001" /></label><label>Model<select value={form.model} onChange={event => setForm(current => ({ ...current, model: event.target.value }))}><option value="booth">Booth</option><option value="mini">Mini</option><option value="pro">Pro</option></select></label><label>Location<input maxLength={100} value={form.location} onChange={event => setForm(current => ({ ...current, location: event.target.value }))} placeholder="Lobby" /></label>{registerError && <p className="inline-error" role="alert">{registerError}</p>}<div className="dialog-actions"><button className="secondary-button" type="button" onClick={() => setRegisterOpen(false)}>Cancel</button><button className="primary-button" type="submit" disabled={registering}>{registering ? 'Registering…' : 'Register device'}</button></div></form></dialog></div>}
    {commandTarget && <div className="dialog-backdrop" role="presentation"><dialog className="inline-dialog" open aria-modal="true" aria-labelledby="device-command-title"><div className="dialog-heading"><h3 id="device-command-title">{deviceManagementDialogCopy(commandTarget.kind).title}</h3><button className="text-button" type="button" onClick={() => setCommandTarget(null)} disabled={commanding} aria-label="Close device command">×</button></div><p>{commandTarget.device.name} · {deviceManagementDialogCopy(commandTarget.kind).description}</p><div className="dialog-actions"><button className="secondary-button" type="button" onClick={() => setCommandTarget(null)} disabled={commanding}>Cancel</button><button className="primary-button" type="button" onClick={() => void submitCommand()} disabled={commanding}>{commanding ? 'Sending…' : deviceManagementDialogCopy(commandTarget.kind).confirmLabel}</button></div></dialog></div>}
  </section>
}
