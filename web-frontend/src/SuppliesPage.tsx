import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, type ApiClient } from './api'
import { normalizeSuppliesResponse, suppliesConfidenceLabel, suppliesStatusLabel, type SuppliesResponse, type SupplyDevice, type SupplyHistory, type SupplyProfile } from './supplies'
import { normalizeOperatorsResponse, type Operator } from './operators'
import { useModalDialog } from './useModalDialog'
import { WorkspaceTabs } from './WorkspaceTabs'

type SuppliesPageProps = { client: ApiClient; canRead: boolean; canManage: boolean; isPlatformAdmin: boolean; deviceId?: string }
const empty: SuppliesResponse = { source: 'device', locations: [], devices: [], inventory: [], profiles: [], history: [], models: [], summary: { total: 0, low: 0, uncertain: 0, unknown: 0 }, workspace: { devices: { total: 0, page: 1, page_size: 25, pages: 0 }, stock: { total: 0, page: 1, page_size: 25, pages: 0 }, history: { total: 0, page: 1, page_size: 25, pages: 0 }, models: { total: 0, page: 1, page_size: 25, pages: 0 } }, view: 'devices', page: 1, page_size: 25, contractNote: '' }

function date(value: string | null): string { return value ? new Date(value).toLocaleString() : '时间未知' }
function message(cause: unknown, fallback: string): string { return cause instanceof ApiError ? cause.message : fallback }

export function SuppliesPage({ client, canRead, canManage, isPlatformAdmin, deviceId }: SuppliesPageProps) {
  const [data, setData] = useState(empty)
  const initialOperatorId = typeof window === 'undefined' ? '' : new URLSearchParams(window.location.search).get('operator_id')?.trim() ?? ''
  const [operators, setOperators] = useState<Operator[]>([])
  const [operatorId, setOperatorId] = useState(initialOperatorId)
  const [operatorLoading, setOperatorLoading] = useState(isPlatformAdmin && canRead)
  const source: 'device' = 'device'
  const [view, setView] = useState<'devices' | 'stock' | 'history' | 'models'>('devices')
  const [location, setLocation] = useState('')
  const [model, setModel] = useState('')
  const [status, setStatus] = useState('all')
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(25)
  const [historyAction, setHistoryAction] = useState('')
  const [selected, setSelected] = useState<SupplyDevice | null>(null)
  const [historyDetail, setHistoryDetail] = useState<SupplyHistory | null>(null)
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const [reason, setReason] = useState('')
  const [paper, setPaper] = useState('')
  const [ribbon, setRibbon] = useState('')
  const [paperDelta, setPaperDelta] = useState('')
  const [ribbonDelta, setRibbonDelta] = useState('')
  const [stockTarget, setStockTarget] = useState<{ locationId: string; model: string; revision: number } | null>(null)
  const [profile, setProfile] = useState<SupplyProfile | null>(null)
  const historyModal = useModalDialog(Boolean(historyDetail), () => setHistoryDetail(null))
  const loadModal = useModalDialog(Boolean(selected), () => { if (!saving) setSelected(null) })
  const stockModal = useModalDialog(Boolean(stockTarget), () => { if (!saving) setStockTarget(null) })
  const profileModal = useModalDialog(Boolean(profile), () => { if (!saving) setProfile(null) })

  useEffect(() => {
    if (!canRead || !isPlatformAdmin) {
      setOperatorLoading(false)
      return
    }
    let cancelled = false
    setOperatorLoading(true)
    client.get<unknown>('/api/v1/operator/distributors').then(response => {
      if (cancelled) return
      const values = normalizeOperatorsResponse(response)
      setOperators(values)
      setOperatorId(current => {
        if (current && values.some(item => item.id === current)) return current
        return deviceId ? '' : values[0]?.id ?? ''
      })
    }).catch(cause => {
      if (!cancelled) setError(message(cause, '运营商列表暂不可用，请稍后重试'))
    }).finally(() => {
      if (!cancelled) setOperatorLoading(false)
    })
    return () => { cancelled = true }
  }, [canRead, client, deviceId, isPlatformAdmin])

  const load = () => {
    if (!canRead || isPlatformAdmin && !operatorId && !deviceId) { setLoading(false); return }
    setLoading(true); setError('')
    const params = new URLSearchParams({ source, view, page: String(page), page_size: String(pageSize) })
    if (isPlatformAdmin && operatorId) params.set('tenant_id', operatorId)
    if (location) params.set('location_id', location)
    if (model) params.set('model', model)
    if (deviceId) params.set('device_id', deviceId)
    if (query.trim()) params.set('q', query.trim())
    if (view === 'devices' && status !== 'all') params.set('status', status)
    if (view === 'history' && historyAction) params.set('history_action', historyAction)
    client.get<unknown>(`/api/v1/operator/supplies?${params}`).then(value => {
      const next = normalizeSuppliesResponse(value)
      setData(next)
      if (isPlatformAdmin && deviceId && !operatorId) {
        const deviceOperatorId = next.devices.find(item => item.device_id === deviceId)?.operator_id
        if (deviceOperatorId) setOperatorId(deviceOperatorId)
      }
    }).catch(cause => setError(message(cause, '耗材数据暂不可用，请稍后重试'))).finally(() => setLoading(false))
  }

  useEffect(() => { load() }, [canRead, client, deviceId, historyAction, isPlatformAdmin, location, model, operatorId, page, pageSize, query, source, status, view])
  const models = data.models
  const devices = data.devices
  const pageMeta = data.workspace[view]
  const changeView = (next: typeof view) => { setView(next); setPage(1) }
  const changeFilter = (setter: (value: string) => void, value: string) => { setter(value); setPage(1) }

  useEffect(() => {
    if (!loading && pageMeta.pages > 0 && page > pageMeta.pages) setPage(pageMeta.pages)
  }, [loading, page, pageMeta.pages])
  const selectedInventory = stockTarget ? data.inventory.find(item => item.location_id === stockTarget.locationId && item.model === stockTarget.model) : null

  const submitLoad = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); if (!selected) return
    const action = ((event.nativeEvent as SubmitEvent).submitter?.getAttribute('data-action') || 'inspect') as 'inspect' | 'replace'
    setSaving(true); setError(''); setNotice('')
    try {
      await client.post(`/api/v1/operator/supplies/devices/${encodeURIComponent(selected.device_id)}/${action}`, { source, paper: Number(paper), ribbon: Number(ribbon), reason, expected_revision: selected.load_revision })
      setNotice(action === 'replace' ? '耗材已更换，位置库存已同步扣减。' : '人工盘点已记录。'); setPaper(''); setRibbon(''); setReason(''); setSelected(null); load()
    } catch (cause) { setError(message(cause, '耗材记录保存失败，请检查版本和库存后重试')) } finally { setSaving(false) }
  }

  const adjustStock = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); if (!stockTarget) return
    setSaving(true); setError(''); setNotice('')
    try {
      await client.post('/api/v1/operator/supplies/stock', { ...(isPlatformAdmin && operatorId ? { tenant_id: operatorId } : {}), location_id: stockTarget.locationId, model: stockTarget.model, source, paper_delta: Number(paperDelta), ribbon_delta: Number(ribbonDelta), reason, expected_revision: stockTarget.revision })
      setNotice('位置库存已调整。'); setPaperDelta(''); setRibbonDelta(''); setReason(''); setStockTarget(null); load()
    } catch (cause) { setError(message(cause, '库存调整失败，请检查版本和数量后重试')) } finally { setSaving(false) }
  }

  const saveProfile = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault(); if (!profile) return
    const form = new FormData(event.currentTarget)
    setSaving(true); setError(''); setNotice('')
    try {
      await client.post('/api/v1/operator/supplies/profiles', { ...(isPlatformAdmin && operatorId ? { tenant_id: operatorId } : {}), model: profile.model, source, paper_capacity: Number(form.get('paper_capacity')), ribbon_capacity: Number(form.get('ribbon_capacity')), paper_per_copy: Number(form.get('paper_per_copy')), ribbon_per_copy: Number(form.get('ribbon_per_copy')), low_threshold_percent: Number(form.get('low_threshold_percent')), reason: String(form.get('reason') || ''), expected_revision: profile.revision })
      setNotice('机型容量配置已保存。'); setProfile(null); load()
    } catch (cause) { setError(message(cause, '机型配置保存失败，请重试')) } finally { setSaving(false) }
  }

  if (!canRead) return <section className="page-panel" aria-labelledby="supplies-title"><div className="section-heading"><div><p className="eyebrow">DEALER OPERATIONS</p><h2 id="supplies-title">耗材</h2></div></div><p className="empty-state">当前角色没有耗材查看权限。</p></section>
  return <section className="page-panel supplies-page" aria-labelledby="supplies-title" aria-busy={loading || operatorLoading}>
    <header className="page-heading"><div><p className="eyebrow">DEALER OPERATIONS</p><h2 id="supplies-title">耗材</h2><p className="page-description">监控设备耗材、管理位置库存并查看记录。缺失或不完整的设备观测保持为未知。</p></div><button type="button" className="secondary-button" onClick={load} disabled={loading}>刷新</button></header>
    {error && <p className="inline-error" role="alert">{error}</p>}{notice && <p className="save-status" role="status">{notice}</p>}
    {isPlatformAdmin && <label className="configuration-scope" htmlFor="supplies-operator">运营商<select id="supplies-operator" value={operatorId} onChange={event => { setOperatorId(event.target.value); setPage(1); setSelected(null); setStockTarget(null); setProfile(null) }} disabled={operatorLoading} required><option value="">请选择运营商</option>{operators.map(operator => <option value={operator.id} key={operator.id}>{operator.name}</option>)}</select></label>}
    {isPlatformAdmin && !operatorId && !deviceId ? <p className="empty-state">请选择运营商后查看耗材。</p> : <>
    <div className="migration-note">{data.contractNote || '设备观测来自 Go 后端的 canonical device records；系统不会根据缺失字段推测剩余数量。'}</div>
    <WorkspaceTabs id="supplies" label="耗材工作区" active={view} onChange={changeView} tabs={[{ id: 'devices', label: '设备', count: data.workspace.devices.total }, { id: 'stock', label: '库存', count: data.workspace.stock.total }, { id: 'history', label: '历史', count: data.workspace.history.total }, { id: 'models', label: '机型', count: data.workspace.models.total }]} />
    <section id={`supplies-panel-${view}`} className="workspace-tab-panel" role="tabpanel" aria-labelledby={`supplies-tab-${view}`} aria-label={{ devices: '设备', stock: '库存', history: '历史', models: '机型' }[view]}>
    <div className="device-filters supplies-filters"><label htmlFor="supplies-search">搜索设备、位置或机型<input id="supplies-search" className="filter-select" value={query} onChange={event => changeFilter(setQuery, event.target.value)} placeholder="输入关键词" /></label><label htmlFor="supplies-location">位置<select id="supplies-location" className="filter-select" value={location} onChange={event => changeFilter(setLocation, event.target.value)}><option value="">全部位置</option>{data.locations.map(item => <option value={item.id} key={item.id}>{item.name}</option>)}</select></label><label htmlFor="supplies-model">机型<select id="supplies-model" className="filter-select" value={model} onChange={event => changeFilter(setModel, event.target.value)}><option value="">全部机型</option>{models.map(item => <option value={item} key={item}>{item}</option>)}</select></label>{view === 'devices' && <label htmlFor="supplies-status">状态<select id="supplies-status" className="filter-select" value={status} onChange={event => changeFilter(setStatus, event.target.value)}><option value="all">全部状态</option><option value="low">库存偏低</option><option value="uncertain">需要复核</option><option value="unknown">未知</option><option value="healthy">阈值内</option></select></label>}{view === 'history' && <label htmlFor="supplies-history-action">动作<select id="supplies-history-action" className="filter-select" value={historyAction} onChange={event => changeFilter(setHistoryAction, event.target.value)}><option value="">全部动作</option><option value="configure">配置</option><option value="stock">库存</option><option value="inspect">盘点</option><option value="replace">更换</option></select></label>}<label htmlFor="supplies-page-size">每页<select id="supplies-page-size" className="filter-select" value={pageSize} onChange={event => { setPageSize(Number(event.target.value)); setPage(1) }}><option value={10}>10</option><option value={25}>25</option><option value={50}>50</option></select></label></div>
    {view === 'devices' && <div className="workspace-summary" aria-label="耗材状态摘要"><span>设备 {data.summary.total}</span><span>偏低 {data.summary.low}</span><span>需复核 {data.summary.uncertain}</span><span>未知 {data.summary.unknown}</span></div>}
    {loading ? <div className="device-table-skeleton skeleton" aria-label="正在加载耗材数据" /> : view === 'devices' ? <div className="supplies-grid">{devices.length === 0 ? <p className="empty-state">当前范围没有设备耗材记录。</p> : devices.map(item => <article className="supply-card" key={item.device_id}><div className="section-heading"><div><h3>{item.device_name || item.device_id}</h3><p>{item.location_name || '未设置位置'} · {item.model || '未知机型'}</p></div><span className={`status-badge ${item.low || item.confidence === 'uncertain' ? 'attention' : item.available_copies === null ? 'unknown' : 'online'}`}>{suppliesStatusLabel(item)}</span></div><dl className="service-facts"><div><dt>可打印份数</dt><dd>{item.available_copies === null ? '未知' : item.available_copies}</dd></div><div><dt>纸张 / 色带</dt><dd>{item.paper_remaining ?? '未知'} / {item.ribbon_remaining ?? '未知'}</dd></div><div><dt>观测可信度</dt><dd>{suppliesConfidenceLabel(item.confidence)} · {item.provenance}</dd></div><div><dt>最近记录</dt><dd>{date(item.observed_at)}</dd></div></dl>{canManage && <button type="button" className="secondary-button" onClick={event => { loadModal.rememberTrigger(event.currentTarget); setSelected(item); setPaper(String(item.paper_remaining ?? '')); setRibbon(String(item.ribbon_remaining ?? '')) }}>查看 / 记录耗材</button>}</article>)}</div> : view === 'stock' ? <div className="detail-card"><div className="section-heading"><div><h3>位置库存</h3><p>正数记录到货，负数用于修正盘点；库存不能变为负数。</p></div></div><div className="table-scroll"><table className="legacy-table"><thead><tr><th>位置 / 机型</th><th>纸张</th><th>色带打印次数</th><th>操作</th></tr></thead><tbody>{data.inventory.map(item => <tr key={item.id || `${item.location_id}-${item.model}`}><th>{item.location_id}<small>{item.model}</small></th><td>{item.paper}</td><td>{item.ribbon}</td><td>{canManage && <button type="button" className="secondary-button" onClick={event => { stockModal.rememberTrigger(event.currentTarget); setStockTarget({ locationId: item.location_id, model: item.model, revision: item.revision }) }}>调整库存</button>}</td></tr>)}{data.inventory.length === 0 && <tr><td colSpan={4}>当前范围没有库存记录。</td></tr>}</tbody></table></div></div> : view === 'models' ? <div className="detail-card"><div className="section-heading"><div><h3>机型容量</h3><p>配置每份照片消耗量，系统只用完整观测计算可打印份数。</p></div></div><div className="table-scroll"><table className="legacy-table"><thead><tr><th>机型</th><th>纸张容量 / 每份</th><th>色带容量 / 每份</th><th>低库存阈值</th><th>操作</th></tr></thead><tbody>{data.profiles.map(item => <tr key={item.id || `${item.model}-${item.source}`}><th>{item.model}<small>{item.source}</small></th><td>{item.paper_capacity} / {item.paper_per_copy}</td><td>{item.ribbon_capacity} / {item.ribbon_per_copy}</td><td>{item.low_threshold_percent}%</td><td>{canManage && <button type="button" className="secondary-button" onClick={event => { profileModal.rememberTrigger(event.currentTarget); setProfile(item) }}>编辑</button>}</td></tr>)}{canManage && <tr><td colSpan={5}><button type="button" className="primary-button" onClick={event => { profileModal.rememberTrigger(event.currentTarget); setProfile({ id: '', operator_id: '', model: '', source, paper_capacity: 0, ribbon_capacity: 0, paper_per_copy: 1, ribbon_per_copy: 1, low_threshold_percent: 10, revision: 0 }) }}>配置新机型</button></td></tr>}</tbody></table></div></div> : <div className="detail-card"><div className="section-heading"><div><h3>耗材历史</h3><p>所有配置、库存和盘点变更均保留原因与版本。</p></div></div><div className="table-scroll"><table className="legacy-table"><thead><tr><th>时间</th><th>动作</th><th>位置 / 机型</th><th>原因</th><th>详情</th></tr></thead><tbody>{data.history.map(item => <tr key={item.id}><td>{date(item.created_at)}</td><td>{item.action}</td><td>{item.location_id || '—'}<small>{item.model}</small></td><td>{item.reason}</td><td><button type="button" className="text-button" onClick={event => { historyModal.rememberTrigger(event.currentTarget); setHistoryDetail(item) }}>查看</button></td></tr>)}{data.history.length === 0 && <tr><td colSpan={5}>当前范围没有历史记录。</td></tr>}</tbody></table></div></div>}
    {!loading && <nav className="workspace-pagination" aria-label="耗材分页"><button type="button" className="secondary-button" disabled={page <= 1 || pageMeta.pages === 0} onClick={() => setPage(value => Math.max(1, value - 1))}>上一页</button><span>第 {pageMeta.pages === 0 ? 0 : pageMeta.page} / {pageMeta.pages} 页，共 {pageMeta.total} 条</span><button type="button" className="secondary-button" disabled={pageMeta.pages === 0 || page >= pageMeta.pages} onClick={() => setPage(value => Math.min(pageMeta.pages, value + 1))}>下一页</button></nav>}
    </section>
    {historyDetail && <div className="dialog-backdrop" role="presentation"><dialog ref={historyModal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="supply-history-title"><div className="dialog-heading"><h3 id="supply-history-title">耗材历史详情</h3><button type="button" className="text-button" onClick={() => setHistoryDetail(null)} aria-label="关闭耗材历史详情">×</button></div><dl className="service-facts"><div><dt>时间</dt><dd>{date(historyDetail.created_at)}</dd></div><div><dt>动作</dt><dd>{historyDetail.action}</dd></div><div><dt>位置 / 设备</dt><dd>{historyDetail.location_id || '—'} / {historyDetail.device_id || '—'}</dd></div><div><dt>机型</dt><dd>{historyDetail.model}</dd></div><div><dt>原因</dt><dd>{historyDetail.reason || '—'}</dd></div></dl><pre className="supply-history-json">{JSON.stringify({ before: historyDetail.before, after: historyDetail.after }, null, 2)}</pre></dialog></div>}
    {selected && <div className="dialog-backdrop" role="presentation"><dialog ref={loadModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="supply-load-title" aria-busy={saving}><div className="dialog-heading"><h3 id="supply-load-title">{selected.device_name || selected.device_id} · 记录耗材</h3><button type="button" className="text-button" onClick={() => setSelected(null)} disabled={saving} aria-label="关闭耗材记录窗口">×</button></div><p>检查会记录当前数量；更换会从对应位置库存扣减相同数量，并执行版本校验。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="operation-form" onSubmit={event => void submitLoad(event)}><label>纸张张数<input type="number" min="0" value={paper} onChange={event => setPaper(event.target.value)} required /></label><label>色带打印次数<input type="number" min="0" value={ribbon} onChange={event => setRibbon(event.target.value)} required /></label><label>原因<textarea value={reason} onChange={event => setReason(event.target.value)} maxLength={1000} required /></label><div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setSelected(null)} disabled={saving}>取消</button><button type="submit" data-action="inspect" className="secondary-button" disabled={saving}>记录盘点</button><button type="submit" data-action="replace" className="primary-button" disabled={saving}>更换并扣减库存</button></div></form></dialog></div>}
    {stockTarget && <div className="dialog-backdrop" role="presentation"><dialog ref={stockModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="stock-title" aria-busy={saving}><div className="dialog-heading"><h3 id="stock-title">调整位置库存</h3><button type="button" className="text-button" onClick={() => setStockTarget(null)} disabled={saving} aria-label="关闭库存调整窗口">×</button></div><p>{stockTarget.locationId} · {stockTarget.model}。版本 {stockTarget.revision}。</p>{error && <p className="inline-error" role="alert">{error}</p>}<form className="operation-form" onSubmit={adjustStock}><label>纸张变化<input type="number" step="1" value={paperDelta} onChange={event => setPaperDelta(event.target.value)} required /></label><label>色带变化<input type="number" step="1" value={ribbonDelta} onChange={event => setRibbonDelta(event.target.value)} required /></label><label>原因<textarea value={reason} onChange={event => setReason(event.target.value)} maxLength={1000} required /></label><div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setStockTarget(null)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>保存库存调整</button></div></form>{selectedInventory && <p className="inline-info">当前库存：纸张 {selectedInventory.paper}，色带 {selectedInventory.ribbon}</p>}</dialog></div>}
    {profile && <div className="dialog-backdrop" role="presentation"><dialog ref={profileModal.dialogRef} className="inline-dialog" aria-modal="true" aria-labelledby="profile-title" aria-busy={saving}><div className="dialog-heading"><h3 id="profile-title">配置机型容量</h3><button type="button" className="text-button" onClick={() => setProfile(null)} disabled={saving} aria-label="关闭机型容量窗口">×</button></div>{error && <p className="inline-error" role="alert">{error}</p>}<form className="operation-form" onSubmit={saveProfile}><label>机型<input value={profile.model} onChange={event => setProfile({ ...profile, model: event.target.value })} maxLength={100} required /></label><label>纸张容量<input name="paper_capacity" type="number" min="1" defaultValue={profile.paper_capacity} required /></label><label>色带容量<input name="ribbon_capacity" type="number" min="1" defaultValue={profile.ribbon_capacity} required /></label><label>每份纸张<input name="paper_per_copy" type="number" min="1" defaultValue={profile.paper_per_copy} required /></label><label>每份色带<input name="ribbon_per_copy" type="number" min="1" defaultValue={profile.ribbon_per_copy} required /></label><label>低库存阈值 %<input name="low_threshold_percent" type="number" min="0" max="100" defaultValue={profile.low_threshold_percent} required /></label><label>原因<textarea name="reason" maxLength={1000} required /></label><div className="dialog-actions"><button type="button" className="secondary-button" onClick={() => setProfile(null)} disabled={saving}>取消</button><button type="submit" className="primary-button" disabled={saving}>保存容量配置</button></div></form></dialog></div>}
    </>}
  </section>
}
