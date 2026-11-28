import { StationLocationSelect } from './StationLocationSelect'
import { DeviceModelSelect } from './DeviceModelSelect'
import { ActionButton } from './ActionButton'
import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { deviceStatus, filterLegacyDevices, normalizeLegacyDevicesResponse, type DeviceFilters, type LegacyDevice } from './devices'
import { operatorPath } from './operators'
import { PlatformOperatorSelect, usePlatformOperators } from './PlatformOperatorSelect'
import { useOperatorScope } from './OperatorScopeContext'
import { stationScopeQuery } from './stations'
import { Pagination } from './PaginationControl'
import { paginatedPath, paginationMeta } from './pagination'
import { useModalDialog } from './useModalDialog'
import { useLatestRequest } from './useLatestRequest'
import { DeviceRowCommand } from './DeviceRowCommand'

type DevicesPageProps = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean; platformOperatorId: string; releaseId?: string; releaseModel?: string; planId?: string; onSelectOperator: (id: string) => void }

const emptyFilters: DeviceFilters = { q: '', locationId: '', credentialStatus: '' }

export function DevicesPage({ client, canManage, isPlatformAdmin, platformOperatorId, releaseId = '', releaseModel = '', planId = '', onSelectOperator }: DevicesPageProps) {
  const [devices, setDevices] = useState<LegacyDevice[]>([])
  const [deviceCommands, setDeviceCommands] = useState(new Map<string, Pick<LegacyDevice, 'latestOperation' | 'commandOptions'>>())
  const [deviceStates, setDeviceStates] = useState<Map<string, ReturnType<typeof deviceStatus>>>(new Map())
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const [total, setTotal] = useState(0)
  const { operatorId: sessionOperatorId } = useOperatorScope()
  const operatorId = isPlatformAdmin ? platformOperatorId : sessionOperatorId
  const directory = usePlatformOperators(client, isPlatformAdmin)
  const operatorNames = useMemo(() => new Map(directory.operators.map(operator => [operator.id, operator.name])), [directory.operators])
  const [filters, setFilters] = useState<DeviceFilters>(emptyFilters)
  const [loadingList, setLoading] = useState(true)
  const [resultOperatorId, setResultOperatorId] = useState(operatorId)
  const loading = loadingList || resultOperatorId !== operatorId
  const [error, setError] = useState('')
  const [registerOpen, setRegisterOpen] = useState(false)
  const [registering, setRegistering] = useState(false)
  const [registerError, setRegisterError] = useState('')
  const [notice, setNotice] = useState('')
  const [registeredDevice, setRegisteredDevice] = useState('')
  const [storageSyncEnabled, setStorageSyncEnabled] = useState<boolean | null>(null)
  const [form, setForm] = useState({ name: '', serial: '', model: 'booth', location: '' })
  const startRequest = useLatestRequest()
  const registrationModal = useModalDialog(registerOpen, () => { if (!registering) setRegisterOpen(false) })

  const query = new URLSearchParams(stationScopeQuery(isPlatformAdmin, operatorId))
  if (releaseModel) query.set('model', releaseModel)
  query.set('latest_operation', '1')
  if (canManage) query.set('command_options', '1')
  const path = paginatedPath(`/api/v1/operator/stations${query.size ? `?${query}` : ''}`, page, pageSize)

  const load = () => {
    const isCurrent = startRequest()
    setLoading(true)
    setError('')
    client.get<unknown>(path).then(response => {
      if (!isCurrent()) return
      const values = normalizeLegacyDevicesResponse(response)
      setStorageSyncEnabled(typeof response === 'object' && response !== null && 'storage_sync_enabled' in response && typeof response.storage_sync_enabled === 'boolean' ? response.storage_sync_enabled : null)
      setDevices(values)
      setDeviceCommands(new Map(values.map(device => [device.id, device])))
      setDeviceStates(new Map(values.map(device => [device.id, deviceStatus(device)])))
      setTotal(paginationMeta(response, values.length).total)
    }).catch(cause => {
      if (!isCurrent()) return
      setDevices([])
      setDeviceCommands(new Map())
      setDeviceStates(new Map())
      setTotal(0)
      setError(cause instanceof ApiError && cause.status === 403 ? '当前角色没有设备查看权限。' : '设备列表暂不可用，请稍后重试。')
    }).finally(() => {
      if (!isCurrent()) return
      setResultOperatorId(operatorId)
      setLoading(false)
    })
  }

  useEffect(() => {
    load()
  }, [client, operatorId, path, startRequest])

  useEffect(() => {
    if (loading || !devices.length) return
    const request = new AbortController()
    let reading = false
    const timer = window.setInterval(async () => {
      if (reading || document.visibilityState !== 'visible') return
      reading = true
      try {
        const response = await client.get<unknown>(path, AbortSignal.any([request.signal, AbortSignal.timeout(8000)]))
        if (request.signal.aborted) return
        const values = normalizeLegacyDevicesResponse(response)
        const statuses = new Map(values.map(device => [device.id, deviceStatus(device)]))
        const commands = new Map(values.map(device => [device.id, device]))
        setDeviceCommands(current => {
          const next = new Map(current)
          for (const device of devices) {
            const nextDevice = commands.get(device.id)
            if (nextDevice) next.set(device.id, nextDevice)
          }
          return next
        })
        setDeviceStates(current => {
          const next = new Map(current)
          let changed = false
          for (const device of devices) {
            const status = statuses.get(device.id)
            if (status && current.get(device.id)?.label !== status.label) {
              next.set(device.id, status)
              changed = true
            }
          }
          return changed ? next : current
        })
      } catch {
        if (!request.signal.aborted) setDeviceStates(current => {
          if ([...current.values()].every(status => status.tone === 'unknown' && status.label === '状态暂不可用')) return current
          return new Map(devices.map(device => [device.id, { tone: 'unknown', label: '状态暂不可用' }]))
        })
      } finally { reading = false }
    }, 10000)
    return () => { request.abort(); window.clearInterval(timer) }
  }, [client, devices, loading, path])

  const locations = useMemo(() => Array.from(new Map(devices.filter(device => device.locationName).map(device => [device.locationId || device.locationName, { id: device.locationId, name: device.locationName }])).values()), [devices])
  const visibleDevices = useMemo(() => filterLegacyDevices(devices, filters), [devices, filters])

  const submitRegistration = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setRegistering(true)
    setRegisterError('')
    setNotice('')
    setRegisteredDevice('')
    try {
      await client.post('/api/v1/operator/stations', { name: form.name.trim(), type: form.model, location: form.location.trim(), serial: form.serial.trim(), ...(isPlatformAdmin && operatorId ? { tenant_id: operatorId } : {}) })
      setNotice(storageSyncEnabled === true ? '设备已注册，MQTT 与照片存储凭据已同步。' : storageSyncEnabled === false ? '设备已注册，MQTT 凭据已同步；照片存储账号同步尚未启用。' : '设备已注册。请查看设备凭据状态。')
      setRegisterOpen(false)
      setForm({ name: '', serial: '', model: 'booth', location: '' })
      load()
    } catch (cause) {
      const id = cause instanceof ApiError ? cause.data?.station_id : undefined
      if (cause instanceof ApiError && cause.status === 502 && typeof id === 'string' && id) {
        setRegisteredDevice(id)
        setNotice('设备已创建，凭据同步失败。请在设备资料中重试 MQTT 同步。')
        setRegisterOpen(false)
        setForm({ name: '', serial: '', model: 'booth', location: '' })
        load()
      } else {
        setRegisterError(cause instanceof ApiError && cause.status === 502 ? '注册结果暂无法确认。请先刷新设备列表核对序列号。'
          : cause instanceof ApiError ? cause.message : '设备注册失败，请稍后重试。')
      }
    } finally {
      setRegistering(false)
    }
  }

  const deviceLink = (device: LegacyDevice, suffix = '') => operatorPath(
    `/devices/${encodeURIComponent(device.id)}${suffix}`,
    isPlatformAdmin ? device.operatorId || operatorId : '',
  )
  return <section className="page-panel devices-page" aria-labelledby="devices-title" aria-busy={loading}>
    <header className="page-heading"><h2 id="devices-title">设备</h2>{canManage && <ActionButton ref={registrationModal.triggerRef} className="primary-button" type="button" onClick={() => { setRegisterError(''); setRegisterOpen(true) }} disabled={isPlatformAdmin && !operatorId} title={isPlatformAdmin && !operatorId ? '请先在左上角选择一个运营商' : undefined}>注册设备</ActionButton>}</header>
    {releaseId && <p className="inline-info">选择{releaseModel ? `型号为 ${releaseModel} 的` : ''}目标设备，随后核对版本并确认下发。</p>}
    {planId && <p className="inline-info">选择目标设备后核对定价方案。</p>}
    <p className="sr-only">设备状态图标每 10 秒更新。</p>
    {notice && <p className="inline-info" role="status">{notice}{registeredDevice &&
      <> <a href={operatorPath(`/devices/${encodeURIComponent(registeredDevice)}`, isPlatformAdmin ? operatorId : '') + '#device-mqtt'}>打开设备的 MQTT 设置</a></>}</p>}
    {canManage && storageSyncEnabled === false && <p className="inline-error" role="status">照片存储账号同步未启用：注册设备仅同步 MQTT，RustFS 上传账号尚未同步。</p>}
    {canManage && isPlatformAdmin && !operatorId && <p className="inline-info">请先在左侧选择运营商，再注册设备。</p>}
    <div className="device-filters" role="search">
      {isPlatformAdmin && <PlatformOperatorSelect value={operatorId} directory={directory} onChange={id => { setPage(1); onSelectOperator(id) }} />}
      <label className="sr-only" htmlFor="device-search">搜索设备</label><input id="device-search" className="filter-input" type="search" placeholder="搜索名称、序列号或型号…" value={filters.q} onChange={event => setFilters(current => ({ ...current, q: event.target.value }))} />
      <label className="sr-only" htmlFor="device-location">按位置筛选</label><select id="device-location" className="filter-select" value={filters.locationId} onChange={event => setFilters(current => ({ ...current, locationId: event.target.value }))}><option value="">全部位置</option>{locations.map(location => <option key={location.id || location.name} value={location.id || location.name}>{location.name}</option>)}</select>
      <label className="sr-only" htmlFor="device-credential">按凭据状态筛选</label><select id="device-credential" className="filter-select" value={filters.credentialStatus} onChange={event => setFilters(current => ({ ...current, credentialStatus: event.target.value }))}><option value="">全部凭据状态</option><option value="not-issued">未签发</option><option value="active">已同步</option><option value="pending">待同步</option><option value="error">同步失败</option><option value="revoked">已吊销</option></select>
      <ActionButton className="secondary-button" type="button" onClick={load} disabled={loading}>刷新</ActionButton>
    </div>
    {resultOperatorId === operatorId && error && <p className="inline-error" role="alert">{error}</p>}
    {loading
      ? <div className="device-table-skeleton skeleton" aria-label="正在加载设备" />
      : visibleDevices.length === 0
        ? <p className="empty-state">没有符合当前筛选条件的设备。</p>
        : <div className="table-scroll"><table className="legacy-table">
          <caption className="sr-only">设备列表</caption>
          <thead><tr><th scope="col">设备</th>{isPlatformAdmin && <th scope="col">运营商</th>}
            <th scope="col">位置</th><th scope="col">状态</th><th scope="col">凭据</th>
            <th scope="col">操作</th>
          </tr></thead>
          <tbody>{visibleDevices.map(device => {
            const state = deviceStates.get(device.id) ?? deviceStatus(device)
            const stateGlyph = { online: '●', offline: '○', attention: '!', unknown: '?' }[state.tone]
            const credential = { active: '已同步', error: '同步失败', pending: '待同步',
              revoked: '已吊销', 'not-issued': '未签发' }[device.credentialStatus]
            return <tr key={device.id}>
              <th scope="row"><a className="device-link" href={deviceLink(device)}>{device.name}</a>
                <small>{device.model} · {device.serial}</small></th>
              {isPlatformAdmin && <td>{operatorNames.get(device.operatorId ?? '') || device.operatorId || '—'}</td>}
              <td>{device.locationName || '未指定'}</td>
              <td><span className={`device-state-icon ${state.tone}`} title={state.label}><span aria-hidden="true">{stateGlyph}</span><span className="sr-only">{state.label}</span></span></td>
              <td>{credential}{device.syncError && <small className="inline-error">{device.syncError}</small>}</td>
              <td><div className="table-actions">
                <DeviceRowCommand client={client} deviceId={device.id} deviceName={device.name}
                  canManage={canManage && (!releaseModel || releaseModel === device.model)}
                  latest={deviceCommands.get(device.id)?.latestOperation} options={deviceCommands.get(device.id)?.commandOptions}
                  releaseId={releaseId} planId={planId} />
                <a className="text-button" href={deviceLink(device, '/maintenance')} aria-label={`机器状态 ${device.name}`}>机器状态</a>
                <a className="text-button" href={deviceLink(device, '/data')}>设备数据</a>
              </div></td>
            </tr>
          })}</tbody>
        </table></div>}
    <Pagination label="设备列表分页" page={page} pageSize={pageSize} total={total} loading={loading} onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />
    {registerOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={registrationModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="register-device-title" aria-busy={registering}><div className="dialog-heading"><h3 id="register-device-title">注册设备</h3><ActionButton className="text-button" type="button" onClick={() => setRegisterOpen(false)} disabled={registering} aria-label="关闭设备注册窗口">×</ActionButton></div><p>每个序列号只能对应一台实体设备。</p><form className="settings-form compact-form" onSubmit={submitRegistration}><label>设备名称<input required maxLength={100} value={form.name} onChange={event => setForm(current => ({ ...current, name: event.target.value }))} pattern="[A-Za-z0-9_.:@~\-]+" title="仅支持英文字母、数字和 _ . : @ ~ -" placeholder="lobby-camera-01" /></label><label>序列号<input required maxLength={64} pattern="[A-Za-z0-9][A-Za-z0-9._-]*" value={form.serial} onChange={event => setForm(current => ({ ...current, serial: event.target.value }))} placeholder="PB-001" /></label><label>型号<DeviceModelSelect client={client} value={form.model} onChange={model => setForm(current => ({ ...current, model }))} /></label><StationLocationSelect client={client} value={form.location} onChange={location => setForm(current => ({ ...current, location }))} operatorId={isPlatformAdmin ? operatorId : undefined} disabled={registering} />{registerError && <p className="inline-error" role="alert">{registerError}</p>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setRegisterOpen(false)} disabled={registering}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={registering}>{registering ? '注册中…' : '注册设备'}</ActionButton></div></form></dialog></div>}
  </section>
}
