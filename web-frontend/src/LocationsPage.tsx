import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { summarizeLocations, type LocationSummary } from './locations'
import { normalizeStationsResponse } from './stations'

type LocationsPageProps = { client: ApiClient; canRead: boolean }

export function LocationsPage({ client, canRead }: LocationsPageProps) {
  const [locations, setLocations] = useState<LocationSummary[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    if (!canRead) {
      setLoading(false)
      return
    }
    let cancelled = false
    setLoading(true)
    setError('')
    client.get<unknown>('/api/v1/operator/stations').then(response => {
      if (!cancelled) setLocations(summarizeLocations(normalizeStationsResponse(response)))
    }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError ? cause.message : '位置列表暂不可用，请稍后重试')
    }).finally(() => {
      if (!cancelled) setLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client])

  if (!canRead) return <section className="page-panel" aria-labelledby="locations-title"><div className="section-heading"><div><p className="eyebrow">A PLACE FOR EVERY BOOTH</p><h2 id="locations-title">位置</h2></div></div><p className="empty-state">当前角色没有位置查看权限。</p></section>

  return <section className="page-panel" aria-labelledby="locations-title" aria-busy={loading}>
    <header className="page-heading"><div><p className="eyebrow">A PLACE FOR EVERY BOOTH</p><h2 id="locations-title">位置</h2><p className="page-description">按设备登记的位置标签查看门店状态和设备数量。</p></div><a className="secondary-button" href="/devices">查看全部设备</a></header>
    <p className="inline-info">当前 Go 数据模型保存设备的位置标签；地址、地图坐标和位置 CRUD 将在位置实体迁移完成后启用。</p>
    {error && <p className="inline-error" role="alert">{error}</p>}
    {loading ? <div className="operator-table-skeleton skeleton" aria-label="正在加载位置列表" /> : locations.length === 0 ? <p className="empty-state">还没有设备位置。先登记设备并填写位置。</p> : <div className="table-scroll"><table className="legacy-table"><caption>位置和设备状态</caption><thead><tr><th scope="col">位置</th><th scope="col">设备总数</th><th scope="col">在线</th><th scope="col">离线</th><th scope="col">告警</th><th scope="col">设备</th></tr></thead><tbody>{locations.map(location => <tr key={location.name}><th scope="row">{location.name}</th><td>{location.total}</td><td><span className="status-badge online">{location.online}</span></td><td>{location.offline}</td><td>{location.attention}</td><td><a className="text-button" href="/devices">查看设备</a></td></tr>)}</tbody></table></div>}
  </section>
}
