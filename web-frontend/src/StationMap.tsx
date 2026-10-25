import { useEffect, useRef } from 'react'
import L from 'leaflet'
import 'leaflet/dist/leaflet.css'
import { locationMarkerSignature, locationMarkers, stationActivityRecords, type Station } from './stations'
import type { RealtimeMessage } from './realtime'

type StationMapProps = {
  stations: Station[]
  events?: RealtimeMessage[]
  canManage: boolean
  onAddAt: (latitude: number, longitude: number) => void
  onSelect: (station: Station) => void
}

export const stationMapDefaultCenter = { latitude: 31.2304, longitude: 121.4737 }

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
    const instance = L.map(mapNode.current, { zoomControl: true, attributionControl: true }).setView([stationMapDefaultCenter.latitude, stationMapDefaultCenter.longitude], 11)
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

  return <div className="location-map" ref={mapNode} aria-label={canManage ? '设备位置地图。也可使用页面上的登记设备按钮。' : '设备位置地图'} />
}
