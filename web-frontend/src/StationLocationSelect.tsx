import { useEffect, useId, useState } from 'react'
import type { ApiClient } from './api'

type Props = {
  client: ApiClient
  value: string
  onChange: (location: string) => void
  operatorId?: string
  disabled?: boolean
  maxLength?: number
}

export function StationLocationSelect({ client, value, onChange, operatorId, disabled, maxLength = 100 }: Props) {
  const labelId = useId()
  const [locations, setLocations] = useState<string[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState(false)
  const [adding, setAdding] = useState(false)

  useEffect(() => {
    let active = true
    setLocations([])
    setLoading(true)
    setError(false)
    const scope = operatorId ? `?tenant_id=${encodeURIComponent(operatorId)}` : ''
    client.get<{ locations: string[] }>(`/api/v1/operator/stations/locations${scope}`)
      .then(result => { if (active) setLocations(result.locations) })
      .catch(() => { if (active) setError(true) })
      .finally(() => { if (active) setLoading(false) })
    return () => { active = false }
  }, [client, operatorId])

  const options = value && !adding && !locations.includes(value) ? [value, ...locations] : locations
  return <>
    <label><span id={labelId}>位置</span><select aria-labelledby={labelId} disabled={disabled || loading}
      value={adding ? 'new' : value ? `location:${value}` : ''} onChange={event => {
      const selection = event.target.value
      setAdding(selection === 'new')
      onChange(selection.startsWith('location:') ? selection.slice('location:'.length) : '')
    }}>
      <option value="">{loading ? '正在加载位置…' : '未设置'}</option>
      {options.map(location => <option value={`location:${location}`} key={location}>{location}</option>)}
      <option value="new">输入新位置…</option>
    </select></label>
    {adding && <label>新位置名称<input required maxLength={maxLength} disabled={disabled} value={value} onChange={event => onChange(event.target.value)} /></label>}
    {error && <p className="inline-error" role="alert">已有位置加载失败。</p>}
  </>
}
