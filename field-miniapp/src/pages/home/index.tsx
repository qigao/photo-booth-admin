import { useEffect, useState } from 'react'
import Taro from '@tarojs/taro'
import { Button, Map, Text, View } from '@tarojs/components'
import { api, Device, statusLabel, Ticket, SupplyRecord, logout, token } from '../../api'
import { Shell, useAction, go } from '../../ui'
import markerIcon from '../../assets/device-marker.svg'

export default function Home() {
  const [devices, setDevices] = useState<Device[]>([]), [tickets, setTickets] = useState<Ticket[]>([]), [supplies, setSupplies] = useState<SupplyRecord[]>([]), [page, setPage] = useState(1), [error, setError] = useState('')
  const action = useAction()
  const scanCamera = () => action.run(async () => {
    const result = await Taro.scanCode({ scanType: ['qrCode'] })
    const raw = (result.result || '').trim()
    if (!raw) throw new Error('未读取到相机二维码')
    let id = raw
    const queryMatch = raw.match(/[?&](?:station_id|device_id|camera_id|id)=([^&#]+)/i)
    if (queryMatch?.[1]) id = decodeURIComponent(queryMatch[1])
    else {
      const parts = raw.split(/[/?#]/).filter(Boolean)
      if (parts.length >= 2 && (parts[parts.length - 2] === 'camera' || parts[parts.length - 2] === 'station')) id = parts[parts.length - 1]
      else if (raw.includes(':')) id = raw.split(':').slice(1).join(':').replace(/^\/\//, '').split('/').pop() || id
    }
    if (!id.trim()) throw new Error('相机二维码不包含设备标识')
    go('/pages/device/index?id=' + encodeURIComponent(id.trim()))
  })
  const locatedDevices = devices.map((d, index) => ({ d, index, latitude: Number(d.latitude), longitude: Number(d.longitude) })).filter(item => Number.isFinite(item.latitude) && Number.isFinite(item.longitude))
  const center = locatedDevices[0] || { latitude: 39.9042, longitude: 116.4074 }
  const markers = locatedDevices.map(({ d, index, latitude, longitude }) => ({ id: index + 1, latitude, longitude, title: d.name || d.device_name || d.serial || d.device_id || '设备', iconPath: markerIcon, width: 28, height: 28, callout: { content: d.name || d.device_name || d.serial || d.device_id || '设备', display: 'BYCLICK', padding: 6, bgColor: '#ffffff', color: '#1d2129', fontSize: 13, borderWidth: 0, borderRadius: 4, anchorX: 0, anchorY: 0, textAlign: 'center' } })) as any
  const load = async (nextPage = page) => { setError(''); try { const [ops, supply] = await Promise.all([api<{ stations?: Device[]; tickets?: Ticket[] }>('/operations?page=' + nextPage + '&page_size=10'), api<{ devices?: Device[]; history?: SupplyRecord[] }>('/supplies?page=' + nextPage + '&page_size=10')]); setDevices(ops.stations || supply.devices || []); setTickets(ops.tickets || []); setSupplies(supply.history || []) } catch (e) { setError(e instanceof Error ? e.message : '加载失败') } }
  useEffect(() => { if (!token()) { void Taro.reLaunch({ url: '/pages/login/index' }); return }; void load(1) }, [])
  return <Shell title='现场运维' subtitle='设备状态、耗材和维修工单' error={error} showHomeAction={false}>
    <View className='toolbar'><Button className='secondary' onClick={() => void load()}>刷新</Button><Button className='secondary' loading={action.busy} onClick={scanCamera}>扫码相机</Button><Button className='secondary' onClick={() => action.run(async () => { await logout(); await Taro.reLaunch({ url: '/pages/login/index' }) })}>退出登录</Button></View>
    <View className='section'><View className='section-title'><Text>设备地图</Text><Text className='muted'>{locatedDevices.length}/{devices.length} 台有坐标</Text></View><View className='map-card'>{locatedDevices.length ? <Map longitude={center.longitude} latitude={center.latitude} scale={5} markers={markers} includePoints={locatedDevices.map(({ latitude, longitude }) => ({ latitude, longitude }))} onMarkerTap={e => { const selected = locatedDevices[Number(e.detail.markerId) - 1]; if (selected) go('/pages/device/index?id=' + (selected.d.id || selected.d.device_id || '')) }} onError={() => {}} /> : <View className='map-empty'>暂无设备坐标，地图将在设备上报经纬度后显示标记</View>}</View></View>
    <View className='section'><View className='section-title'><Text>设备</Text><Text className='muted'>{devices.length} 台</Text></View>{devices.length ? <View className='device-grid'>{devices.map(d => { const id = d.id || d.device_id || ''; const name = d.name || d.device_name || d.serial_number || d.device_serial || id; return <View className='card device-card' key={id} onClick={() => go('/pages/device/index?id=' + id)}><View className='row'><Text>{name}</Text><Text className={'badge ' + (d.status === 'online' ? 'ok' : 'warn')}>{statusLabel(d.status || 'unknown')}</Text></View><View className='muted'>{d.location || d.location_name || '未设置位置'}</View><View className='small'>纸张：{d.paper_status ?? d.paper_remaining ?? '未知'} · 色带：{d.ribbon_status ?? d.ribbon_remaining ?? '未知'}</View></View> })}</View> : <View className='empty'>暂无可管理设备</View>}</View>
    <View className='section'><View className='section-title'><Text>维修工单</Text><Button className='primary small-button' onClick={() => go('/pages/ticket/index')}>新建</Button></View>{tickets.length ? tickets.map(t => <View className='card list-row' key={t.id} onClick={() => go('/pages/ticket/index?id=' + t.id)}><View><Text>{t.title}</Text><View className='muted'>{t.device_name || t.device_id || '未关联设备'}</View></View><Text className='badge'>{statusLabel(t.status)}</Text></View>) : <View className='empty'>暂无维修工单</View>}</View>
    <View className='section'><View className='section-title'><Text>最近耗材记录</Text><Text className='muted'>{supplies.length} 条</Text></View>{supplies.length ? supplies.slice(0, 5).map(s => <View className='card list-row' key={s.id}><View><Text>{s.action === 'replace' ? '换纸/色带' : '检查耗材'}</Text><View className='muted'>{s.reason || '无备注'}</View></View><Text className='small'>{s.created_at ? new Date(s.created_at).toLocaleString() : ''}</Text></View>) : <View className='empty'>暂无耗材记录</View>}</View>
    <View className='pagination'><Button disabled={page <= 1} onClick={() => { setPage(page - 1); void load(page - 1) }}>上一页</Button><Text>第 {page} 页</Text><Button onClick={() => { setPage(page + 1); void load(page + 1) }}>下一页</Button></View>
  </Shell>
}
