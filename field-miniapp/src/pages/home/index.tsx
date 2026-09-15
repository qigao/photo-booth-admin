import { useEffect, useState } from 'react'
import Taro from '@tarojs/taro'
import { Button } from '@tarojs/components'
import { api, Device, statusLabel, Ticket, SupplyRecord, logout, token } from '../../api'
import { Shell, useAction, go } from '../../ui'

export default function Home() {
  const [devices, setDevices] = useState<Device[]>([]), [tickets, setTickets] = useState<Ticket[]>([]), [supplies, setSupplies] = useState<SupplyRecord[]>([]), [page, setPage] = useState(1), [error, setError] = useState('')
  const action = useAction()
  const load = async (nextPage = page) => { setError(''); try { const [ops, supply] = await Promise.all([api<{ stations?: Device[]; tickets?: Ticket[] }>('/operations?page=' + nextPage + '&page_size=10'), api<{ devices?: Device[]; history?: SupplyRecord[] }>('/supplies?page=' + nextPage + '&page_size=10')]); setDevices(ops.stations || supply.devices || []); setTickets(ops.tickets || []); setSupplies(supply.history || []) } catch (e) { setError(e instanceof Error ? e.message : '加载失败') } }
  useEffect(() => { if (!token()) { void Taro.reLaunch({ url: '/pages/login/index' }); return }; void load(1) }, [])
  return <Shell title='现场运维' subtitle='设备状态、耗材和维修工单' error={error} showHomeAction={false}>
    <div className='toolbar'><Button className='secondary' onClick={() => void load()}>刷新</Button><Button className='secondary' onClick={() => action.run(async () => { await logout(); await Taro.reLaunch({ url: '/pages/login/index' }) })}>退出登录</Button></div>
    <section className='section'><div className='section-title'><span>设备</span><span className='muted'>{devices.length} 台</span></div>{devices.length ? <div className='device-grid'>{devices.map(d => { const id = d.id || d.device_id || ''; const name = d.name || d.device_name || d.serial_number || d.device_serial || id; return <div className='card device-card' key={id} onClick={() => go('/pages/device/index?id=' + id)}><div className='row'><strong>{name}</strong><span className={'badge ' + (d.status === 'online' ? 'ok' : 'warn')}>{statusLabel(d.status || 'unknown')}</span></div><div className='muted'>{d.location || d.location_name || '未设置位置'}</div><div className='small'>纸张：{d.paper_status ?? d.paper_remaining ?? '未知'} · 色带：{d.ribbon_status ?? d.ribbon_remaining ?? '未知'}</div></div> })}</div> : <div className='empty'>暂无可管理设备</div>}</section>
    <section className='section'><div className='section-title'><span>维修工单</span><Button className='primary small-button' onClick={() => go('/pages/ticket/index')}>新建</Button></div>{tickets.length ? tickets.map(t => <div className='card list-row' key={t.id} onClick={() => go('/pages/ticket/index?id=' + t.id)}><div><strong>{t.title}</strong><div className='muted'>{t.device_name || t.device_id || '未关联设备'}</div></div><span className='badge'>{statusLabel(t.status)}</span></div>) : <div className='empty'>暂无维修工单</div>}</section>
    <section className='section'><div className='section-title'><span>最近耗材记录</span><span className='muted'>{supplies.length} 条</span></div>{supplies.length ? supplies.slice(0, 5).map(s => <div className='card list-row' key={s.id}><div><strong>{s.action === 'replace' ? '换纸/色带' : '检查耗材'}</strong><div className='muted'>{s.reason || '无备注'}</div></div><span className='small'>{s.created_at ? new Date(s.created_at).toLocaleString() : ''}</span></div>) : <div className='empty'>暂无耗材记录</div>}</section>
    <div className='pagination'><Button disabled={page <= 1} onClick={() => { setPage(page - 1); void load(page - 1) }}>上一页</Button><span>第 {page} 页</span><Button onClick={() => { setPage(page + 1); void load(page + 1) }}>下一页</Button></div>
  </Shell>
}
