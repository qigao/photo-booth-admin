import { useEffect, useState, type FormEvent } from 'react'
import { ActionButton } from './ActionButton'
import { ApiError, type ApiClient } from './api'
import { createOperatorSettingsPayload, createOperatorSettingsQuery, normalizeOperatorSettings, type OperatorSettings } from './settings'
import { collectAllPages, paginatedPath } from './pagination'
import { normalizeStationsResponse, stationScopeQuery, type Station } from './stations'
import { useOperatorScope } from './OperatorScopeContext'
import { useModalDialog } from './useModalDialog'
import { buildDevicePriceRule, devicePricingCommand, updateDevicePricePlan } from './devicePricing'

type Props = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean }
type DiscountInput = { quantity: string; rate: string }
type CurrencyInput = { currency: string; price: string; discounts: DiscountInput[]; rounding: string; unit: string }
const emptyCurrency = (): CurrencyInput => ({ currency: 'CNY', price: '', discounts: [], rounding: 'none', unit: '1' })

export function PricingPlansSection({ client, canManage, isPlatformAdmin }: Props) {
  const { operatorId } = useOperatorScope()
  const settingsPath = `/api/v1/operator/settings${createOperatorSettingsQuery(isPlatformAdmin ? operatorId : undefined)}`
  const [settings, setSettings] = useState<OperatorSettings | null>(null)
  const [devices, setDevices] = useState<Station[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [editing, setEditing] = useState<string | null>(null)
  const [planId, setPlanId] = useState('')
  const [planName, setPlanName] = useState('')
  const [currencies, setCurrencies] = useState<CurrencyInput[]>([])
  const [selectedPlans, setSelectedPlans] = useState<Record<string, string>>({})
  const [working, setWorking] = useState(false)
  const [results, setResults] = useState<Record<string, string>>({})
  const modal = useModalDialog(editing !== null, () => { if (!working) setEditing(null) })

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

  const openPlan = (id: string) => {
    const plan = settings?.price_plans[id]
    setError(''); setPlanId(id); setPlanName(plan?.note ?? '')
    setCurrencies(plan ? Object.entries(plan.currencies).map(([currency, rule]) => ({ currency, price: String(rule.price), discounts: rule.discount_rules.map(item => ({ quantity: String(item.min_quantity), rate: String(item.discount_rate) })), rounding: rule.rounding?.mode ?? 'none', unit: String(rule.rounding?.unit ?? 1) })) : [emptyCurrency()])
    setEditing(id)
  }
  const changeCurrency = (index: number, update: Partial<CurrencyInput>) => setCurrencies(items => items.map((item, i) => i === index ? { ...item, ...update } : item))

  const save = async (event: FormEvent) => {
    event.preventDefault()
    if (editing === null || working) return
    setError(''); setWorking(true)
    try {
      const id = planId.trim()
      if (!id || !planName.trim()) throw new Error('请填写方案标识和名称')
      if (currencies.length === 0) throw new Error('至少添加一种币种')
      const latest = normalizeOperatorSettings(await client.get<unknown>(settingsPath))
      if (editing === '' && Object.hasOwn(latest.price_plans, id)) throw new Error('方案标识已存在，请使用其他标识')
      let next = { note: planName.trim(), currencies: {} } as import('./settings').PricePlan
      const seen = new Set<string>()
      for (const item of currencies) {
        if (seen.has(item.currency)) throw new Error('币种不能重复')
        seen.add(item.currency)
        const rule = buildDevicePriceRule(Number(item.price), item.discounts.map(discount => ({ min_quantity: Number(discount.quantity), discount_rate: Number(discount.rate) })), item.rounding, Number(item.unit))
        next = updateDevicePricePlan(next, item.currency, rule, planName)
      }
      const plans = { ...latest.price_plans, [id]: next }
      await client.put(settingsPath, createOperatorSettingsPayload(latest, plans))
      setSettings({ ...latest, price_plans: plans })
      setEditing(null)
    } catch (cause) { setError(cause instanceof Error ? cause.message : '保存失败') }
    finally { setWorking(false) }
  }

  const dispatch = async (device: Station) => {
    const id = selectedPlans[device.id]
    if (working || !id || !settings || !Object.hasOwn(settings.price_plans, id)) return
    setWorking(true)
    let message = `${settings.price_plans[id].note || id}：后台已受理，等待设备回执`
    try { await client.post(`/api/v1/operator/stations/${encodeURIComponent(device.id)}/command`, devicePricingCommand(id)) }
    catch (cause) { message = cause instanceof ApiError ? `下发失败：${cause.message}` : '发送结果未知，请核对设备状态后重试' }
    finally { setResults(current => ({ ...current, [device.id]: message })); setWorking(false) }
  }

  if (!canManage) return null
  const plans = Object.entries(settings?.price_plans ?? {})
  return <section className="page-panel" aria-labelledby="pricing-plans-title" aria-busy={loading || working}>
    <header className="page-heading"><h2 id="pricing-plans-title">定价发布</h2><ActionButton type="button" className="primary-button" disabled={working || loading || !settings} onClick={event => { modal.rememberTrigger(event.currentTarget); openPlan('') }}>新增方案</ActionButton></header>
    {error && editing === null && <p role="alert" className="inline-error">{error}</p>}
    {isPlatformAdmin && !operatorId ? <p>请先在左侧选择运营商。</p> : loading ? <p role="status">正在加载价格方案…</p> : <>
      <h3>预定义方案</h3><div className="table-scroll"><table className="legacy-table"><caption className="sr-only">预定义价格方案</caption><thead><tr><th scope="col">方案</th><th scope="col">币种 / 单价</th><th scope="col">数量折扣</th><th scope="col">取整</th><th scope="col">操作</th></tr></thead><tbody>{plans.map(([id, plan]) => <tr key={id}><th scope="row">{plan.note || id}<small>{id}</small></th><td>{Object.entries(plan.currencies).map(([code, rule]) => <div key={code}>{code} {rule.price}</div>)}</td><td>{Object.entries(plan.currencies).map(([code, rule]) => <div key={code}>{code}：{rule.discount_rules.length ? rule.discount_rules.map(item => `满 ${item.min_quantity} 张 × ${item.discount_rate}`).join('；') : '原价'}</div>)}</td><td>{Object.entries(plan.currencies).map(([code, rule]) => <div key={code}>{code}：{rule.rounding?.mode === 'floor' ? `向下取整 / ${rule.rounding.unit}` : '不取整'}</div>)}</td><td><ActionButton type="button" className="text-button" disabled={working} onClick={event => { modal.rememberTrigger(event.currentTarget); openPlan(id) }}>编辑</ActionButton></td></tr>)}</tbody></table>{plans.length === 0 && <p className="empty-state">尚无预定义方案，请先新增并保存。</p>}</div>
      <h3>设备下发</h3>
      <div className="table-scroll"><table className="legacy-table">
        <caption className="sr-only">选择设备价格方案</caption>
        <thead><tr><th scope="col">设备</th><th scope="col">选择方案</th><th scope="col">本次提交</th><th scope="col">操作</th></tr></thead>
        <tbody>{devices.map(device => <tr key={device.id}>
          <th scope="row">{device.name}<small>{device.location || device.id}</small></th>
          <td><select aria-label={`${device.name}的价格方案`} disabled={working || plans.length === 0} value={selectedPlans[device.id] ?? ''}
            onChange={event => setSelectedPlans(current => ({ ...current, [device.id]: event.target.value }))}>
            <option value="">选择预定义方案</option>
            {plans.map(([id, plan]) => <option key={id} value={id}>{plan.note || id} · {id}</option>)}
          </select></td>
          <td><span role="status">{results[device.id] || '—'}</span></td>
          <td><div className="table-actions">
            <ActionButton type="button" className="primary-button" disabled={working || !selectedPlans[device.id]} onClick={() => void dispatch(device)}>下发</ActionButton>
            <a className="text-button" href={`/devices/${encodeURIComponent(device.id)}/maintenance#station-operations-title`}>查看回执</a>
          </div></td>
        </tr>)}</tbody>
      </table>{devices.length === 0 && <p className="empty-state">当前运营商没有设备。</p>}</div>
    </>}
    {editing !== null && <div className="dialog-backdrop"><dialog ref={modal.dialogRef} className="inline-dialog dialog-wide pricing-plan-dialog" aria-modal="true" aria-labelledby="price-plan-title"><div className="dialog-heading"><h3 id="price-plan-title">{editing ? '编辑预定义方案' : '新增预定义方案'}</h3><ActionButton type="button" className="text-button" disabled={working} onClick={() => setEditing(null)} aria-label="关闭方案编辑">×</ActionButton></div>
      {error && <p role="alert" className="inline-error">{error}</p>}
      <form onSubmit={save} className="settings-form compact-form"><fieldset disabled={working} className="pricing-plan-fields"><legend className="sr-only">方案内容</legend><div className="dialog-task-grid"><label>方案标识<input required value={planId} disabled={editing !== ''} onChange={event => setPlanId(event.target.value)} placeholder="standard" /></label><label>方案名称<input required value={planName} onChange={event => setPlanName(event.target.value)} placeholder="标准方案" /></label></div>
        <div className="table-scroll"><table className="legacy-table pricing-editor-table"><caption>币种与价格</caption><thead><tr><th scope="col">币种</th><th scope="col">单价</th><th scope="col">取整方式</th><th scope="col">取整单位</th><th scope="col">操作</th></tr></thead><tbody>{currencies.map((item, index) => <tr key={index}><td><input aria-label={`第 ${index + 1} 行币种`} required pattern="[A-Z]{3}" maxLength={3} value={item.currency} onChange={event => changeCurrency(index, { currency: event.target.value.toUpperCase() })} /></td><td><input aria-label={`第 ${index + 1} 行单价`} required type="number" min="0.000001" step="any" value={item.price} onChange={event => changeCurrency(index, { price: event.target.value })} /></td><td><select aria-label={`第 ${index + 1} 行取整方式`} value={item.rounding} onChange={event => changeCurrency(index, { rounding: event.target.value })}><option value="none">不取整</option><option value="floor">向下取整</option></select></td><td><input aria-label={`第 ${index + 1} 行取整单位`} required={item.rounding === 'floor'} disabled={item.rounding !== 'floor'} type="number" min="0.000001" step="any" value={item.unit} onChange={event => changeCurrency(index, { unit: event.target.value })} /></td><td><ActionButton type="button" className="text-button" disabled={currencies.length === 1} aria-label={`删除第 ${index + 1} 行币种`} onClick={() => setCurrencies(items => items.filter((_, i) => i !== index))}>删除</ActionButton></td></tr>)}</tbody></table></div>
        <ActionButton type="button" className="secondary-button" aria-label="新增币种" onClick={() => setCurrencies(items => [...items, { ...emptyCurrency(), currency: '' }])}>新增</ActionButton>
        <p className="muted">折扣系数 1 为原价，0.9 为九折；按达到的最高数量门槛计价。</p>
        {currencies.map((item, index) => <section key={index}><div className="section-heading"><h4>{item.currency || `第 ${index + 1} 行`} 数量折扣</h4><ActionButton type="button" className="secondary-button" aria-label={`新增第 ${index + 1} 行币种折扣`} onClick={() => changeCurrency(index, { discounts: [...item.discounts, { quantity: '', rate: '' }] })}>新增</ActionButton></div><div className="table-scroll"><table className="legacy-table pricing-editor-table"><caption className="sr-only">{item.currency}折扣条件</caption><thead><tr><th scope="col">最低数量（张）</th><th scope="col">折扣系数</th><th scope="col">操作</th></tr></thead><tbody>{item.discounts.map((rule, ri) => <tr key={ri}><td><input aria-label={`${item.currency}第 ${ri + 1} 档最低数量`} required type="number" min="1" step="1" value={rule.quantity} onChange={event => changeCurrency(index, { discounts: item.discounts.map((r, i) => i === ri ? { ...r, quantity: event.target.value } : r) })} /></td><td><input aria-label={`${item.currency}第 ${ri + 1} 档折扣系数`} required type="number" min="0.000001" max="1" step="any" value={rule.rate} onChange={event => changeCurrency(index, { discounts: item.discounts.map((r, i) => i === ri ? { ...r, rate: event.target.value } : r) })} /></td><td><ActionButton type="button" className="text-button" aria-label={`删除${item.currency}第 ${ri + 1} 档折扣`} onClick={() => changeCurrency(index, { discounts: item.discounts.filter((_, i) => i !== ri) })}>删除</ActionButton></td></tr>)}</tbody></table>{item.discounts.length === 0 && <p className="empty-state">未设置折扣，按原价计费。</p>}</div></section>)}
      </fieldset><div className="dialog-actions"><ActionButton type="button" className="secondary-button" disabled={working} onClick={() => setEditing(null)}>取消</ActionButton><ActionButton type="submit" className="primary-button" disabled={working}>{working ? '保存中…' : '保存'}</ActionButton></div></form>
    </dialog></div>}
  </section>
}
