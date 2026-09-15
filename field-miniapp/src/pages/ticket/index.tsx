import { useEffect, useState } from 'react'
import Taro, { useRouter } from '@tarojs/taro'
import { Button, Input, Textarea } from '@tarojs/components'
import { api, me, statusLabel, Ticket } from '../../api'
import { Shell, useAction, go } from '../../ui'

export default function TicketPage() {
  const { params } = useRouter(), [ticket, setTicket] = useState<Ticket | null>(null), [title, setTitle] = useState(''), [description, setDescription] = useState(''), [deviceId, setDeviceId] = useState(params.device_id || ''), [error, setError] = useState(''), action = useAction()
  const load = async () => { if (!params.id) return; try { setTicket(await api<Ticket>('/operations/tickets/' + params.id)) } catch (e) { setError(e instanceof Error ? e.message : '加载失败') } }
  useEffect(() => { void load() }, [params.id])
  const create = () => action.run(async () => { await api('/operations/tickets', 'POST', { device_id: deviceId || undefined, title: title.trim(), description: description.trim(), source: 'device' }); Taro.showToast({ title: '工单已创建', icon: 'success' }); await Taro.navigateBack() })
  const update = (status: string) => action.run(async () => { if (status === 'in_progress') { const user = await me(); await api('/operations/tickets/' + ticket!.id + '/assignee', 'PATCH', { user_id: user.id, reason: '现场人员接单' }) }; await api('/operations/tickets/' + ticket!.id + '/status', 'PATCH', { status, reason: '现场运维更新' }); await load() })
  return <Shell title={ticket ? '工单详情' : '新建维修工单'} subtitle={ticket ? ticket.title : '记录现场故障并跟踪处理'} error={error || action.error}><div className='card form'>{ticket ? <><div className='row'><span>状态</span><strong>{statusLabel(ticket.status)}</strong></div><div className='row'><span>设备</span><span>{ticket.device_name || ticket.device_id || '未关联'}</span></div><div className='description'>{ticket.description || '无描述'}</div><div className='toolbar'>{ticket.status === 'open' && <Button className='primary' onClick={() => update('in_progress')}>我来处理</Button>}{ticket.status === 'in_progress' && <Button className='primary' onClick={() => update('resolved')}>标记已解决</Button>}{ticket.status === 'resolved' && <Button className='primary' onClick={() => update('closed')}>关闭工单</Button>}</div></> : <><label>设备 ID<Input value={deviceId} onInput={e => setDeviceId(e.detail.value)} placeholder='扫码或输入设备 ID' /></label><label>问题标题<Input value={title} onInput={e => setTitle(e.detail.value)} placeholder='例如：打印机需要换纸' /></label><label>问题描述<Textarea value={description} onInput={e => setDescription(e.detail.value)} placeholder='描述现场情况、照片或错误码' /></label><Button className='primary full' loading={action.busy} onClick={create}>提交工单</Button></>}</div></Shell>
}
