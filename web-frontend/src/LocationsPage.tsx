import { DeviceModelSelect } from './DeviceModelSelect'
import { ActionButton } from './ActionButton'
import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react'
import L from 'leaflet'
import 'leaflet/dist/leaflet.css'
import { ApiError, type ApiClient } from './api'
import { summarizeLocations, type LocationSummary } from './locations'
import { locationMarkerSignature, locationMarkers, stationActivityRecords, stationScopeQuery, normalizeStationsResponse, type Station } from './stations'
import { Pagination } from './PaginationControl'
import { collectAllPages, paginatedPath } from './pagination'
import { useOperatorScope } from './OperatorScopeContext'
import { useModalDialog } from './useModalDialog'
import type { RealtimeMessage } from './realtime'

type LocationsPageProps = { client: ApiClient; canRead: boolean; canManage: boolean; isPlatformAdmin: boolean; events?: RealtimeMessage[] }
type LocationDialog = { mode: 'add' | 'edit' | 'delete'; station?: Station }
type LocationForm = { name: string; serial: string; model: string; location: string; latitude: string; longitude: string }

const defaultCenter = { latitude: 31.2304, longitude: 121.4737 }

function formForStation(station?: Station, coordinates = defaultCenter): LocationForm {
  return {
    name: station?.name ?? '',
    serial: station?.id ?? '',
    model: station?.type ?? 'booth',
    location: station?.location ?? '',
    latitude: String(station?.latitude ?? coordinates.latitude),
    longitude: String(station?.longitude ?? coordinates.longitude),
  }
}

function stationPayload(form: LocationForm): Record<string, unknown> | null {
  const latitude = Number(form.latitude)
  const longitude = Number(form.longitude)
  if (!form.name.trim() || !form.serial.trim() || !Number.isFinite(latitude) || latitude < -90 || latitude > 90 || !Number.isFinite(longitude) || longitude < -180 || longitude > 180) return null
  return { name: form.name.trim(), serial: form.serial.trim(), type: form.model.trim() || 'booth', location: form.location.trim(), latitude, longitude }
}

type StationMapProps = { stations: Station[]; events?: RealtimeMessage[]; canManage: boolean; onAddAt: (latitude: number, longitude: number) => void; onSelect: (station: Station) => void }

export function StationMap({ stations, events = [], canManage, onAddAt, onSelect }: StationMapProps) {
  const mapNode = useRef<HTMLDivElement | null>(null)
  const map = useRef<L.Map | null>(null)
  const markers = useRef<L.LayerGroup | null>(null)
  const fittedCoordinates = useRef('')
  const addAt = useRef(onAddAt)
  const select = useRef(onSelect)
  addAt.current = onAddAt
  select.current = onSelect

  useEffect(() => {
    if (!mapNode.current || map.current) return
    const instance = L.map(mapNode.current, { zoomControl: true, attributionControl: true }).setView([defaultCenter.latitude, defaultCenter.longitude], 11)
    L.tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', { maxZoom: 19, attribution: '© OpenStreetMap contributors' }).addTo(instance)
    markers.current = L.layerGroup().addTo(instance)
    instance.on('click', event => { if (canManage) addAt.current(event.latlng.lat, event.latlng.lng) })
    map.current = instance
    return () => {
      instance.remove()
      map.current = null
      markers.current = null
      fittedCoordinates.current = ''
    }
  }, [canManage])

  useEffect(() => {
    const instance = map.current
    const layer = markers.current
    if (!instance || !layer) return
    layer.clearLayers()
    const points = locationMarkers(stations)
    const activityByDevice = new Map(stationActivityRecords(stations, events).map(record => [record.deviceId, record]))
    for (const point of points) {
      const station = stations.find(value => value.id === point.id)
      if (!station) continue
      const activity = activityByDevice.get(station.id)
      const state = activity?.status ?? { label: '未连接', tone: 'unknown' as const }
      const marker = L.marker([point.latitude, point.longitude], {
        icon: L.divIcon({ className: 'location-marker-wrap', html: `<span class="location-marker ${state.tone}" aria-hidden="true"></span>`, iconSize: [20, 20], iconAnchor: [10, 10] }),
        title: point.name,
      })
      const tooltip = document.createElement('span')
      tooltip.textContent = `${point.name} · ${state.label}${activity?.message ? ` · MQTT：${activity.message}` : ''}`
      marker.bindTooltip(tooltip)
      marker.on('click', () => select.current(station))
      marker.addTo(layer)
    }
    const coordinateSignature = locationMarkerSignature(points)
    if (coordinateSignature !== fittedCoordinates.current) {
      if (points.length > 1) instance.fitBounds(L.latLngBounds(points.map(point => L.latLng(point.latitude, point.longitude))), { padding: [30, 30] })
      else if (points.length === 1) instance.setView([points[0].latitude, points[0].longitude], 13)
      fittedCoordinates.current = coordinateSignature
    }
  }, [events, stations])

  return <div className="location-map" ref={mapNode} role="application" aria-label={canManage ? '位置地图。点击地图添加设备，点击标记编辑设备位置。' : '位置地图。点击标记查看设备。'} />
}

export function LocationsPage({ client, canRead, canManage, isPlatformAdmin, events = [] }: LocationsPageProps) {
  const [stations, setStations] = useState<Station[]>([])
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(20)
  const { operatorId } = useOperatorScope()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [dialog, setDialog] = useState<LocationDialog | null>(null)
  const [form, setForm] = useState<LocationForm>(() => formForStation())
  const [dialogError, setDialogError] = useState('')
  const [working, setWorking] = useState(false)
  const locationModal = useModalDialog(dialog !== null, () => { if (!working) closeDialog() })

  const load = useCallback(async () => {
    if (!canRead) { setLoading(false); return }
    setLoading(true)
    setError('')
    try {
      const basePath = `/api/v1/operator/stations${stationScopeQuery(isPlatformAdmin, operatorId)}`
      setStations(await collectAllPages((stationPage, size) => client.get<unknown>(paginatedPath(basePath, stationPage, size)), normalizeStationsResponse))
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '位置列表暂不可用，请稍后重试')
    } finally {
      setLoading(false)
    }
  }, [canRead, client, isPlatformAdmin, operatorId])

  useEffect(() => { void load() }, [load])

  const locations = useMemo<LocationSummary[]>(() => summarizeLocations(stations), [stations])
  const visibleLocations = useMemo(() => locations.slice((page - 1) * pageSize, page * pageSize), [locations, page, pageSize])
  const openAdd = (latitude: number, longitude: number) => {
    locationModal.triggerRef.current = null
    setDialogError('')
    setForm(formForStation(undefined, { latitude, longitude }))
    setDialog({ mode: 'add' })
  }
  const openEdit = (station: Station, trigger?: HTMLButtonElement) => {
    locationModal.triggerRef.current = trigger ?? null
    setDialogError('')
    setForm(formForStation(station))
    setDialog({ mode: 'edit', station })
  }
  const openDelete = () => {
    if (dialog?.station) setDialog({ mode: 'delete', station: dialog.station })
  }
  const closeDialog = () => {
    if (working) return
    setDialog(null)
    setDialogError('')
  }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!dialog) return
    const payload = stationPayload(form)
    if (!payload) { setDialogError('请填写设备名称、序列号以及有效的经纬度。'); return }
    setWorking(true)
    setDialogError('')
    try {
      if (dialog.mode === 'add') await client.post('/api/v1/operator/stations', { ...payload, ...(isPlatformAdmin && operatorId ? { tenant_id: operatorId } : {}) })
      else if (dialog.mode === 'edit' && dialog.station) await client.put(`/api/v1/operator/stations/${encodeURIComponent(dialog.station.id)}`, payload)
      setDialog(null)
      await load()
    } catch (cause) {
      setDialogError(cause instanceof ApiError ? cause.message : '位置保存失败，请稍后重试。')
    } finally {
      setWorking(false)
    }
  }

  const remove = async () => {
    if (!dialog?.station) return
    setWorking(true)
    setDialogError('')
    try {
      await client.delete(`/api/v1/operator/stations/${encodeURIComponent(dialog.station.id)}`)
      setDialog(null)
      await load()
    } catch (cause) {
      setDialogError(cause instanceof ApiError ? cause.message : '设备删除失败，请稍后重试。')
    } finally {
      setWorking(false)
    }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="locations-title"><div className="section-heading"><div><p className="eyebrow">A PLACE FOR EVERY BOOTH</p><h2 id="locations-title">位置</h2></div></div><p className="empty-state">当前角色没有位置查看权限。</p></section>

  const devicePath = isPlatformAdmin && operatorId ? `/devices?operator_id=${encodeURIComponent(operatorId)}` : '/devices'
  return <section className="page-panel locations-page" aria-labelledby="locations-title" aria-busy={loading}>
    <header className="page-heading"><div><p className="eyebrow">A PLACE FOR EVERY BOOTH</p><h2 id="locations-title">位置</h2><p className="page-description">地图显示已登记坐标；管理角色可点击地图登记设备，点击标记编辑位置或删除设备。</p></div><a className="secondary-button" href={devicePath}>查看全部设备</a></header>
    <p className="inline-info">地图使用 OpenStreetMap 底图。没有坐标的设备仍会保留在下方表格中，地图不会猜测位置。</p>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="operator-table-skeleton skeleton" aria-label="正在加载位置列表" /> : <><section className="location-map-panel" aria-labelledby="location-map-title"><div className="section-heading"><div><h3 id="location-map-title">位置地图</h3><p>点击空白地图打开登记窗口，点击标记打开编辑窗口。</p></div><span>{locationMarkers(stations).length} 个坐标</span></div><StationMap stations={stations} events={events} canManage={canManage && (!isPlatformAdmin || Boolean(operatorId))} onAddAt={openAdd} onSelect={openEdit} /></section>{locations.length === 0 ? <p className="empty-state">还没有设备位置。点击地图登记第一台设备。</p> : <div className="table-scroll"><table className="legacy-table"><caption>位置和设备状态</caption><thead><tr><th scope="col">位置</th><th scope="col">设备总数</th><th scope="col">在线</th><th scope="col">离线</th><th scope="col">告警</th><th scope="col">设备</th>{canManage && <th scope="col">管理</th>}</tr></thead><tbody>{visibleLocations.map(location => <tr key={location.name}><th scope="row">{location.name}</th><td>{location.total}</td><td><span className="status-badge online">{location.online}</span></td><td>{location.offline}</td><td>{location.attention}</td><td><a className="text-button" href={devicePath}>查看设备</a></td>{canManage && <td><ActionButton className="text-button" type="button" onClick={event => { const station = stations.find(value => (value.location?.trim() || '未设置位置') === location.name); if (station) openEdit(station, event.currentTarget) }}>编辑设备</ActionButton></td>}</tr>)}</tbody></table></div>}</>}
    <Pagination label="位置列表分页" page={page} pageSize={pageSize} total={locations.length} loading={loading} onPageChange={setPage} onPageSizeChange={value => { setPage(1); setPageSize(value) }} />
    {dialog && <div className="dialog-backdrop" role="presentation"><dialog ref={locationModal.dialogRef} className="inline-dialog location-dialog" aria-modal="true" aria-labelledby="location-dialog-title"><div className="dialog-heading"><h3 id="location-dialog-title">{dialog.mode === 'add' ? '在地图登记设备' : dialog.mode === 'edit' ? '编辑设备位置' : '删除设备'}</h3><ActionButton className="text-button" type="button" onClick={closeDialog} disabled={working} aria-label="关闭位置操作">×</ActionButton></div>{dialog.mode === 'delete' ? <><p>确认删除「{dialog.station?.name}」？删除会撤销 MQTT 凭据，保留历史审计；如果这是该位置最后一台设备，位置也会从地图消失。</p>{dialogError && <p className="inline-error" role="alert">{dialogError}</p>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={() => setDialog({ mode: 'edit', station: dialog.station })} disabled={working}>返回编辑</ActionButton><ActionButton className="primary-button danger-button" type="button" onClick={() => void remove()} disabled={working}>{working ? '删除中…' : '确认删除设备'}</ActionButton></div></> : <form className="settings-form compact-form" onSubmit={submit}><p>{dialog.mode === 'add' ? '地图点击位置已填入坐标，请补充设备信息后保存。' : '更新地址或坐标不会改变设备 MQTT 凭据和历史记录。'}</p><label>设备名称<input required maxLength={100} value={form.name} onChange={event => setForm(current => ({ ...current, name: event.target.value }))} autoFocus /></label><label>序列号<input required maxLength={64} value={form.serial} onChange={event => setForm(current => ({ ...current, serial: event.target.value }))} /></label><label>型号<DeviceModelSelect client={client} value={form.model} allowCurrent={dialog.mode === "edit"} onChange={model => setForm(current => ({ ...current, model }))} /></label><label className="field-wide">地址 / 位置名称<input maxLength={200} value={form.location} onChange={event => setForm(current => ({ ...current, location: event.target.value }))} placeholder="例如：上海市静安区南京西路" /></label><div className="coordinate-fields"><label>纬度<input required inputMode="decimal" value={form.latitude} onChange={event => setForm(current => ({ ...current, latitude: event.target.value }))} /></label><label>经度<input required inputMode="decimal" value={form.longitude} onChange={event => setForm(current => ({ ...current, longitude: event.target.value }))} /></label></div>{dialogError && <p className="inline-error" role="alert">{dialogError}</p>}<div className="dialog-actions"><ActionButton className="secondary-button" type="button" onClick={closeDialog} disabled={working}>取消</ActionButton>{dialog.mode === 'edit' && <ActionButton className="secondary-button danger-text" type="button" onClick={openDelete} disabled={working}>删除设备</ActionButton>}<ActionButton className="primary-button" type="submit" disabled={working}>{working ? '保存中…' : dialog.mode === 'add' ? '登记设备' : '保存位置'}</ActionButton></div></form>}</dialog></div>}
  </section>
}
