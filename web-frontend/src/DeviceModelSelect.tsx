import { useEffect, useState } from 'react'
import type { ApiClient } from './api'
import type { DeviceModel } from './DeviceModelsPage'
export function DeviceModelSelect({client,value,onChange,allowCurrent=false}: {client:ApiClient;value:string;onChange:(value:string)=>void;allowCurrent?:boolean}) {
 const [items,setItems]=useState<DeviceModel[]>([]),[loading,setLoading]=useState(true),[error,setError]=useState('')
 useEffect(()=>{let active=true; client.get<{items:DeviceModel[]}>('/api/v1/operator/stations/models').then(response=>{if(active)setItems(response.items)}).catch(()=>{if(active)setError('设备型号加载失败，请关闭后重试。')}).finally(()=>{if(active)setLoading(false)});return()=>{active=false}},[client])
 const options=items.filter(item=>item.enabled || (allowCurrent && item.code===value))
 const legacy=allowCurrent && value && !items.some(item=>item.code===value)
 const selected=!loading && !error && (legacy || options.some(item=>item.code===value)) ? value : ''
 return <><select required value={selected} onChange={event=>onChange(event.target.value)} aria-label="设备型号"><option value="">{loading ? '正在加载型号…' : '请选择型号'}</option>{legacy && <option value={value}>{value}（已有型号）</option>}{options.map(item=><option key={item.code} value={item.code}>{item.name}{!item.enabled ? '（已停用）' : ''}</option>)}</select>{error && <span role="alert" className="inline-error">{error}</span>}</>
}
