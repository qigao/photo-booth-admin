import { StationLocationSelect } from './StationLocationSelect'
import { DeviceModelSelect } from './DeviceModelSelect'
import { ActionButton } from './ActionButton'
import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { deviceManagementDialogCopy, deviceStatus, filterLegacyDevices, normalizeLegacyDevicesResponse, type DeviceFilters, type LegacyDevice } from './devices'
import { operatorPath } from './operators'
import { PlatformOperatorSelect, usePlatformOperators } from './PlatformOperatorSelect'
import { useOperatorScope } from './OperatorScopeContext'
import { stationScopeQuery } from './stations'
import { Pagination } from './PaginationControl'
import { paginatedPath, paginationMeta } from './pagination'
import { useModalDialog } from './useModalDialog'
import { PrintSettingsPage } from './PrintSettingsPage'
import { useLatestRequest } from './useLatestRequest'

type DevicesPageProps = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean; platformOperatorId: string; onSelectOperator: (id: string) => void; onCommand: (deviceId: string, type: string) => Promise<void> }

const emptyFilters: DeviceFilters = { q: '', locationId: '', credentialStatus: '' }

export function DevicesPage({ client, canManage, isPlatformAdmin, platformOperatorId, onSelectOperator, onCommand }: DevicesPageProps) {
  const [devices, setDevices] = useState<LegacyDevice[]>([])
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
  const [storageSyncEnabled, setStorageSyncEnabled] = useState<boolean | null>(null)
  const [form, setForm] = useState({ name: '', serial: '', model: 'booth', location: '' })
  const [commandTarget, setCommandTarget] = useState<{ device: LegacyDevice; kind: 'status' | 'restart' } | null>(null)
  const [commanding, setCommanding] = useState(false)
  const [printSettingsTarget, setPrintSettingsTarget] = useState<LegacyDevice | null>(null)
  const [qrTarget, setQrTarget] = useState<LegacyDevice | null>(null)
  const [qrImage, setQrImage] = useState('')
  const startRequest = useLatestRequest()
  const qrModal = useModalDialog(Boolean(qrTarget), () => setQrTarget(null))
  useEffect(() => {
    if (!qrTarget) { setQrImage(''); return }
    let active = true
    let objectUrl = ''
    client.getBlob(`/api/v1/operator/stations/${encodeURIComponent(qrTarget.id)}/field-qr/image${isPlatformAdmin && operatorId ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''}`).then(blob => { if (active) { objectUrl = URL.createObjectURL(blob); setQrImage(objectUrl) } }).catch(() => { if (active) setQrImage('') })
    return () => { active = false; if (objectUrl) URL.revokeObjectURL(objectUrl) }
  }, [client, qrTarget, isPlatformAdmin, operatorId])
  const registrationModal = useModalDialog(registerOpen, () => { if (!registering) setRegisterOpen(false) })
  const commandModal = useModalDialog(Boolean(commandTarget), () => { if (!commanding) setCommandTarget(null) })

  const load = () => {
    const isCurrent = startRequest()
    setLoading(true)
    setError('')
    const path = paginatedPath(`/api/v1/operator/stations${stationScopeQuery(isPlatformAdmin, operatorId)}`, page, pageSize)
    client.get<unknown>(path).then(response => {
      if (!isCurrent()) return
      const values = normalizeLegacyDevicesResponse(response)
      setStorageSyncEnabled(typeof response === 'object' && response !== null && 'storage_sync_enabled' in response && typeof response.storage_sync_enabled === 'boolean' ? response.storage_sync_enabled : null)
      setDevices(values)
      setTotal(paginationMeta(response, values.length).total)
    }).catch(cause => {
      if (!isCurrent()) return
      setDevices([])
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
    const timer = window.setInterval(load, 10000)
    return () => window.clearInterval(timer)
  }, [client, isPlatformAdmin, operatorId, page, pageSize, startRequest])

  const locations = useMemo(() => Array.from(new Map(devices.filter(device => device.locationName).map(device => [device.locationId || device.locationName, { id: device.locationId, name: device.locationName }])).values()), [devices])
  const visibleDevices = useMemo(() => filterLegacyDevices(devices, filters), [devices, filters])

  const submitRegistration = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    setRegistering(true)
    setRegisterError('')
    setNotice('')
    try {
      await client.post('/api/v1/operator/stations', { name: form.name.trim(), type: form.model, location: form.location.trim(), serial: form.serial.trim(), ...(isPlatformAdmin && operatorId ? { tenant_id: operatorId } : {}) })
      setNotice(storageSyncEnabled === true ? '设备已注册，MQTT 与照片存储凭据已同步。' : storageSyncEnabled === false ? '设备已注册，MQTT 凭据已同步；照片存储账号同步尚未启用。' : '设备已注册。请查看设备凭据状态。')
      setRegisterOpen(false)
      setForm({ name: '', serial: '', model: 'booth', location: '' })
      load()
    } catch (cause) {
      setRegisterError(cause instanceof ApiError && cause.status === 502 ? '设备已创建，但凭据同步失败。请查看设备列表中的同步错误，不要重复注册。' : cause instanceof ApiError ? cause.message : '设备注册失败，请稍后重试。')
      load()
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

  const deviceLink = (device: LegacyDevice, suffix = '') => operatorPath(
    `/devices/${encodeURIComponent(device.id)}${suffix}`,
    isPlatformAdmin ? device.operatorId || operatorId : '',
  )
  return <section className="page-panel devices-page" aria-labelledby="devices-title" aria-busy={loading}>
    <header className="page-heading"><h2 id="devices-title">设备</h2>{canManage && <ActionButton ref={registrationModal.triggerRef} className="primary-button" type="button" onClick={() => { setRegisterError(''); setRegisterOpen(true) }} disabled={isPlatformAdmin && !operatorId} title={isPlatformAdmin && !operatorId ? '请先在左上角选择一个运营商' : undefined}>注册设备</ActionButton>}</header>
    <p className="sr-only">设备列表每 10 秒自动刷新。</p>
    {notice && <p className="inline-info" role="status">{notice}</p>}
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
            <th scope="col">最后在线</th><th scope="col">操作</th>
          </tr></thead>
          <tbody>{visibleDevices.map(device => {
            const state = deviceStatus(device)
            const credential = { active: '已同步', error: '同步失败', pending: '待同步',
              revoked: '已吊销', 'not-issued': '未签发' }[device.credentialStatus]
            return <tr key={device.id}>
              <th scope="row"><a className="device-link" href={deviceLink(device)}>{device.name}</a>
                <small>{device.model} · {device.serial}</small></th>
              {isPlatformAdmin && <td>{operatorNames.get(device.operatorId ?? '') || device.operatorId || '—'}</td>}
              <td>{device.locationName || '未指定'}</td>
              <td><span className={`status-badge ${state.tone}`}>{state.label}</span></td>
              <td>{credential}{device.syncError && <small className="inline-error">{device.syncError}</small>}</td>
              <td>{device.lastSeen ? new Date(device.lastSeen).toLocaleString() : '暂无心跳'}</td>
              <td><div className="table-actions">
                {isPlatformAdmin ? <a className="text-button" href={deviceLink(device, '/data')}>设备数据</a> : <>
                  <ActionButton className="text-button" type="button" onClick={event => {
                    commandModal.rememberTrigger(event.currentTarget)
                    setCommandTarget({ device, kind: 'status' })
                  }}>状态检查</ActionButton>
                  <ActionButton className="text-button" type="button" onClick={event => {
                    qrModal.rememberTrigger(event.currentTarget)
                    setQrTarget(device)
                  }}>现场二维码</ActionButton>
                </>}
                {canManage && <>
                  <ActionButton className="text-button" type="button" onClick={() => setPrintSettingsTarget(device)}>打印设置</ActionButton>
                  <ActionButton className="text-button danger-text" type="button" onClick={event => {
                    commandModal.rememberTrigger(event.currentTarget)
                    setCommandTarget({ device, kind: 'restart' })
                  }}>重启</ActionButton>
                </>}
              </div></td>
            </tr>
          })}</tbody>
        </table></div>}
    <Pagination label="设备列表分页" page={page} pageSize={pageSize} total={total} loading={loading} onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />
    {registerOpen && <div className="dialog-backdrop" role="presentation"><dialog ref={registrationModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="register-device-title" aria-busy={registering}><div className="dialog-heading"><h3 id="register-device-title">注册设备</h3><ActionButton className="text-button" type="button" onClick={() => setRegisterOpen(false)} disabled={registering} aria-label="关闭设备注册窗口">×</ActionButton></div><p>每个序列号只能对应一台实体设备。</p><form className="settings-form compact-form" onSubmit={submitRegistration}><label>设备名称<input required maxLength={100} value={form.name} onChange={event => setForm(current => ({ ...current, name: event.target.value }))} pattern="[A-Za-z0-9_.:@~\-]+" title="仅支持英文字母、数字和 _ . : @ ~ -" placeholder="lobby-camera-01" /></label><label>序列号<input required maxLength={64} pattern="[A-Za-z0-9][A-Za-z0-9._-]*" value={form.serial} onChange={event => setForm(current => ({ ...current, serial: event.target.value }))} placeholder="PB-001" /></label><label>型号<DeviceModelSelect client={client} value={form.model} onChange={model => setForm(current => ({ ...current, model }))} /></label><StationLocationSelect client={client} value={form.location} onChange={location => setForm(current => ({ ...current, location }))} operatorId={isPlatformAdmin ? operatorId : undefined} disabled={registering} />{registerError && <p className="inline-error" role="alert">{registerError}</p>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setRegisterOpen(false)} disabled={registering}>取消</ActionButton><ActionButton className="primary-button" type="submit" disabled={registering}>{registering ? '注册中…' : '注册设备'}</ActionButton></div></form></dialog></div>}
    {commandTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={commandModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="device-command-title" aria-busy={commanding}><div className="dialog-heading"><h3 id="device-command-title">{deviceManagementDialogCopy(commandTarget.kind).title}</h3><ActionButton className="text-button" type="button" onClick={() => setCommandTarget(null)} disabled={commanding} aria-label="关闭设备命令窗口">×</ActionButton></div><p>{commandTarget.device.name} · {deviceManagementDialogCopy(commandTarget.kind).description}</p>{error && <p className="inline-error" role="alert">{error}</p>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setCommandTarget(null)} disabled={commanding}>取消</ActionButton><ActionButton className="primary-button" type="button" onClick={() => void submitCommand()} disabled={commanding}>{commanding ? '发送中…' : deviceManagementDialogCopy(commandTarget.kind).confirmLabel}</ActionButton></div></dialog></div>}
    {printSettingsTarget && <PrintSettingsPage client={client} deviceId={printSettingsTarget.id} canManage={canManage} modal onClose={() => setPrintSettingsTarget(null)} onBack={() => setPrintSettingsTarget(null)} />}
    {qrTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={qrModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="device-qr-title"><div className="dialog-heading"><h3 id="device-qr-title">设备二维码</h3><ActionButton className="text-button" type="button" onClick={() => setQrTarget(null)} aria-label="关闭设备二维码">×</ActionButton></div>{qrImage ? <img src={qrImage} alt={`设备 ${qrTarget.name} 二维码`} style={{ width: 280, height: 280, display: 'block', margin: '0 auto' }} /> : <p>二维码加载中…</p>}<p className="qr-payload">{qrTarget.fieldQR || `frame://device?operator_id=${operatorId || '当前运营商'}&device_id=${qrTarget.id}`}</p><div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => window.print()}>打印二维码</ActionButton><ActionButton className="primary-button" type="button" onClick={() => setQrTarget(null)}>完成</ActionButton></div></dialog></div>}
  </section>
}
