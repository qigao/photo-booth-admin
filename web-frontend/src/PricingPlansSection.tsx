import { useEffect, useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import { ApiError, type ApiClient } from './api'
import { createOperatorSettingsPayload, createOperatorSettingsQuery, normalizeOperatorSettings, type OperatorSettings } from './settings'
import { collectAllPages, paginatedPath } from './pagination'
import { normalizeStationsResponse, stationScopeQuery, type Station } from './stations'
import { useOperatorScope } from './OperatorScopeContext'
import { useModalDialog } from './useModalDialog'
import { buildDevicePriceRule, devicePricePlanId, devicePricingCommand, updateDevicePricePlan } from './devicePricing'

type Props = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean }
type DiscountInput = { quantity: string; rate: string }

export function PricingPlansSection({ client, canManage, isPlatformAdmin }: Props) {
  const { operatorId } = useOperatorScope()
  const settingsPath = `/api/v1/operator/settings${createOperatorSettingsQuery(isPlatformAdmin ? operatorId : undefined)}`
  const [settings, setSettings] = useState<OperatorSettings | null>(null)
  const [devices, setDevices] = useState<Station[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState<Station | null>(null)
  const [currency, setCurrency] = useState('CNY')
  const [price, setPrice] = useState('')
  const [discounts, setDiscounts] = useState<DiscountInput[]>([])
  const [rounding, setRounding] = useState('none')
  const [unit, setUnit] = useState('1')
  const [working, setWorking] = useState(false)
  const [results, setResults] = useState<Record<string, string>>({})
  const modal = useModalDialog(Boolean(editing), () => { if (!working) setEditing(null) })

  useEffect(() => {
    if (!canManage || isPlatformAdmin && !operatorId) { setLoading(false); return }
    let cancelled = false
    setLoading(true)
    const path = `/api/v1/operator/stations${stationScopeQuery(isPlatformAdmin, operatorId)}`
    Promise.all([client.get<unknown>(settingsPath), collectAllPages((page, size) => client.get<unknown>(paginatedPath(path, page, size)), normalizeStationsResponse)]).then(([response, stations]) => {
      if (!cancelled) { setSettings(normalizeOperatorSettings(response)); setDevices(stations) }
    }).catch(() => { if (!cancelled) setError('设备价格方案加载失败，请刷新后重试。') }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [canManage, client, isPlatformAdmin, operatorId, settingsPath])

  const loadCurrency = (device: Station, value: string) => {
    const rule = settings?.price_plans[devicePricePlanId(device.id)]?.currencies[value]
    setCurrency(value); setPrice(rule ? String(rule.price) : '')
    setDiscounts(rule?.discount_rules.map(item => ({ quantity: String(item.min_quantity), rate: String(item.discount_rate) })) ?? [])
    setRounding(rule?.rounding?.mode ?? 'none'); setUnit(String(rule?.rounding?.unit ?? 1))
  }

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (!editing || working) return
    setError(''); setWorking(true)
    try {
      const rule = buildDevicePriceRule(Number(price), discounts.map(item => ({ min_quantity: Number(item.quantity), discount_rate: Number(item.rate) })), rounding, Number(unit))
      const latest = normalizeOperatorSettings(await client.get<unknown>(settingsPath))
      const id = devicePricePlanId(editing.id)
      const plans = { ...latest.price_plans, [id]: updateDevicePricePlan(latest.price_plans[id], currency, rule, editing.name) }
      await client.put(settingsPath, createOperatorSettingsPayload(latest, plans))
      setSettings({ ...latest, price_plans: plans })
      setResults(current => ({ ...current, [editing.id]: '已保存，待下发' }))
      setEditing(null)
    } catch (cause) { setError(cause instanceof Error ? cause.message : '保存失败') }
    finally { setWorking(false) }
  }

  const dispatch = async (device: Station) => {
    if (working || !settings?.price_plans[devicePricePlanId(device.id)]) return
    setWorking(true)
    let message = '已发送，设备生效状态待确认'
    try { await client.post(`/api/v1/operator/stations/${encodeURIComponent(device.id)}/command`, devicePricingCommand(device.id)) }
    catch (cause) { message = cause instanceof ApiError ? `下发失败：${cause.message}` : '发送结果未知，请核对设备状态后重试' }
    finally { setResults(current => ({ ...current, [device.id]: message })); setWorking(false) }
  }

  if (!canManage) return null
  return <section className="page-panel" aria-labelledby="pricing-plans-title" aria-busy={loading || working}>
    <header className="page-heading"><div><h2 id="pricing-plans-title">设备定价</h2><p className="page-description">逐台设置币种、单价及数量折扣，保存后单独下发。</p></div></header>
    {error && !editing && <p role="alert" className="inline-error">{error}</p>}
    {isPlatformAdmin && !operatorId ? <p>请先在左侧选择运营商。</p> : loading ? <p role="status">正在加载设备价格方案…</p> : <div className="table-scroll"><table className="legacy-table"><caption className="sr-only">设备价格方案</caption><thead><tr><th>设备</th><th>已保存价格</th><th>下发状态</th><th>操作</th></tr></thead><tbody>{devices.map(device => {
      const plan = settings?.price_plans[devicePricePlanId(device.id)]
      return <tr key={device.id}><td>{device.name}<small>{device.location || device.id}</small></td><td>{plan ? Object.entries(plan.currencies).map(([code, rule]) => <div key={code}>{code} {rule.price} · {rule.discount_rules.length} 档折扣</div>) : '未配置独立方案'}</td><td role="status">{results[device.id] || '设备生效状态未知'}</td><td><div className="button-row"><ActionButton type="button" className="secondary-button" disabled={working || !settings} onClick={event => { modal.rememberTrigger(event.currentTarget); setError(''); loadCurrency(device, Object.keys(plan?.currencies ?? {})[0] ?? 'CNY'); setEditing(device) }}>编辑</ActionButton><ActionButton type="button" className="primary-button" disabled={working || !plan} onClick={() => void dispatch(device)}>下发</ActionButton></div></td></tr>
    })}</tbody></table>{devices.length === 0 && <p className="empty-state">当前运营商没有设备。</p>}</div>}
    {editing && <div className="dialog-backdrop"><dialog ref={modal.dialogRef} className="inline-dialog dialog-wide" aria-modal="true" aria-labelledby="device-price-title"><div className="dialog-heading"><h3 id="device-price-title">{editing.name} · 价格折扣</h3><ActionButton type="button" className="text-button" disabled={working} onClick={() => setEditing(null)} aria-label="关闭价格编辑">×</ActionButton></div>
      {error && <p role="alert" className="inline-error">{error}</p>}
      <form onSubmit={save} className="settings-form compact-form"><fieldset disabled={working}><legend>价格设置</legend><label>币种<input required pattern="[A-Z]{3}" maxLength={3} value={currency} onChange={event => loadCurrency(editing, event.target.value.toUpperCase())} /></label><label>单价<input required type="number" min="0.000001" step="any" value={price} onChange={event => setPrice(event.target.value)} /></label>
        <p>折扣系数 1 表示原价，0.9 表示九折。按达到的最高数量门槛计算；未设置首档时，1 张按原价。</p>
        {discounts.map((rule, index) => <div className="dialog-task-grid" key={index}><label>最低数量<input required type="number" min="1" step="1" value={rule.quantity} onChange={event => setDiscounts(items => items.map((item, i) => i === index ? { ...item, quantity: event.target.value } : item))} /></label><label>折扣系数<input required type="number" min="0.000001" max="1" step="any" value={rule.rate} onChange={event => setDiscounts(items => items.map((item, i) => i === index ? { ...item, rate: event.target.value } : item))} /></label><ActionButton type="button" className="text-button" aria-label={`删除第 ${index + 1} 档折扣`} onClick={() => setDiscounts(items => items.filter((_, i) => i !== index))}>删除</ActionButton></div>)}
        <ActionButton type="button" className="secondary-button" onClick={() => setDiscounts(items => [...items, { quantity: '', rate: '' }])}>新增</ActionButton>
        <label>取整方式<select value={rounding} onChange={event => setRounding(event.target.value)}><option value="none">不取整</option><option value="floor">向下取整</option></select></label>{rounding === 'floor' && <label>取整单位<input type="number" required min="0.000001" step="any" value={unit} onChange={event => setUnit(event.target.value)} /></label>}
      </fieldset><div className="dialog-actions"><ActionButton type="button" className="secondary-button" disabled={working} onClick={() => setEditing(null)}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={working}>{working ? '保存中…' : '保存'}</ActionButton></div></form>
    </dialog></div>}
  </section>
}
