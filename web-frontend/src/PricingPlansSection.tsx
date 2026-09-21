import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { createOperatorSettingsPayload, createOperatorSettingsQuery, normalizeOperatorSettings, parsePricePlansText, pricePlansText, type OperatorSettings } from './settings'

import { collectAllPages, paginatedPath } from './pagination'
import { normalizeStationsResponse, stationScopeQuery, type Station } from './stations'
import { useOperatorScope } from './OperatorScopeContext'

type PricingPlansSectionProps = { client: ApiClient; canManage: boolean; isPlatformAdmin: boolean }

export function PricingPlansSection({ client, canManage, isPlatformAdmin }: PricingPlansSectionProps) {
  const { operatorId } = useOperatorScope()
  const settingsPath = `/api/v1/operator/settings${createOperatorSettingsQuery(isPlatformAdmin ? operatorId : undefined)}`
  const [settings, setSettings] = useState<OperatorSettings | null>(null)
  const [draft, setDraft] = useState('{}')
  const [loading, setLoading] = useState(!isPlatformAdmin && canManage)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const [devices, setDevices] = useState<Station[]>([])
  const [targets, setTargets] = useState<string[]>([])
  const [plan, setPlan] = useState('')
  const [sending, setSending] = useState(false)
  const [results, setResults] = useState<Array<{ id: string; name: string; message: string }>>([])
  const dirty = settings !== null && draft !== pricePlansText(settings.price_plans)

  useEffect(() => {
    if (!canManage || isPlatformAdmin && !operatorId) return
    let cancelled = false
    const path = `/api/v1/operator/stations${stationScopeQuery(isPlatformAdmin, operatorId)}`
    collectAllPages((page, size) => client.get<unknown>(paginatedPath(path, page, size)), normalizeStationsResponse).then(items => {
      if (!cancelled) setDevices(items)
    }).catch(() => { if (!cancelled) setError('设备列表加载失败，请刷新后重试。') })
    return () => { cancelled = true }
  }, [canManage, client, isPlatformAdmin, operatorId])

  const dispatch = async () => {
    if (!settings || dirty || saving || sending || !Object.hasOwn(settings.price_plans, plan) || targets.length === 0) return
    const selected = devices.filter(device => targets.includes(device.id))
    setSending(true)
    setResults([])
    for (const device of selected) {
      let message = '已发送，设备生效状态待确认'
      try {
        // The saved-plan resolver uses config_scope; the v3 encoder consumes scope.
        await client.post(`/api/v1/operator/stations/${encodeURIComponent(device.id)}/command`, {
          type: 'config_update', payload: { config_scope: 'pricing', scope: 'pricing', active_plan: plan },
        })
      } catch (cause) { message = cause instanceof ApiError ? `发送失败：${cause.message}` : '发送结果未知，请核对设备状态后再重试' }
      setResults(current => [...current, { id: device.id, name: device.name, message }])
    }
    setSending(false)
  }

  useEffect(() => {
    if (!canManage || isPlatformAdmin && !operatorId) {
      setLoading(false)
      return
    }
    setLoading(true)
    let cancelled = false
    client.get<unknown>(settingsPath).then(response => {
      if (cancelled) return
      const next = normalizeOperatorSettings(response)
      setSettings(next)
      setDraft(pricePlansText(next.price_plans))
    }).catch(cause => {
      if (!cancelled) setError(cause instanceof ApiError ? cause.message : '价格方案暂不可用，请稍后重试。')
    }).finally(() => { if (!cancelled) setLoading(false) })
    return () => { cancelled = true }
  }, [canManage, client, isPlatformAdmin, operatorId, settingsPath])

  const save = async () => {
    if (!settings) return
    setSaving(true)
    setSaved(false)
    setError('')
    try {
      const pricePlans = parsePricePlansText(draft)
      await client.put(settingsPath, createOperatorSettingsPayload(settings, pricePlans))
      setSettings(current => current ? { ...current, price_plans: pricePlans } : current)
      setDraft(pricePlansText(pricePlans))
      setSaved(true)
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : cause instanceof Error ? cause.message : '价格方案保存失败，请稍后重试。')
    } finally {
      setSaving(false)
    }
  }

  if (!canManage) return null
  if (isPlatformAdmin && !operatorId) return <section className="page-panel pricing-plans-page" aria-labelledby="pricing-plans-title"><div className="section-heading"><div><p className="eyebrow">PRICING</p><h2 id="pricing-plans-title">价格方案</h2></div></div><p className="inline-info">请先在左上角选择一个运营商，再编辑其价格方案。</p></section>

  return <section className="page-panel pricing-plans-page" aria-labelledby="pricing-plans-title" aria-busy={loading || saving}><div className="page-heading"><div><p className="eyebrow">PRICING</p><h2 id="pricing-plans-title">价格方案</h2><p className="page-description">保存价格方案后，选择方案和目标设备下发。</p></div></div><p className="inline-info">价格使用货币单位；折扣率是 0–1 之间的小数。修改配置不会直接激活设备，启用前仍会校验方案。</p>{error && <p className="inline-error" role="alert">{error}</p>}{saved && <p className="save-status" role="status">价格方案已保存。</p>}{loading ? <div className="settings-skeleton skeleton" aria-label="正在加载价格方案" /> : <div className="price-plan-editor"><label htmlFor="configuration-price-plans">Price plans JSON<textarea id="configuration-price-plans" rows={14} value={draft} disabled={sending} onChange={event => setDraft(event.target.value)} placeholder={'{\n  "standard": {\n    "note": "默认方案",\n    "currencies": { "CNY": { "price": 5, "discount_rules": [] } }\n  }\n}'} /></label><div className="form-actions"><ActionButton className="primary-button" type="button" onClick={() => void save()} disabled={saving || sending || !settings}>{saving ? '保存中…' : '保存价格方案'}</ActionButton></div>
      <section className="detail-card" aria-labelledby="pricing-dispatch-title"><h3 id="pricing-dispatch-title">下发设备</h3>
        <p>仅下发已保存的方案。发送成功不代表设备已生效。</p>
        <label>价格方案<select value={plan} disabled={sending || saving} onChange={event => setPlan(event.target.value)}><option value="">选择方案</option>{Object.keys(settings?.price_plans ?? {}).map(name => <option key={name} value={name}>{name}</option>)}</select></label>
        <fieldset disabled={sending || saving}><legend>目标设备（已选 {targets.length} 台）</legend>{devices.length === 0 ? <p className="empty-state">当前范围没有可选设备。</p> : devices.map(device => <label key={device.id}><input type="checkbox" checked={targets.includes(device.id)} onChange={event => setTargets(current => event.target.checked ? [...current, device.id] : current.filter(id => id !== device.id))} />{device.name} · {device.location || device.id}</label>)}</fieldset>
        {dirty && <p className="inline-info">请先保存方案修改，再下发设备。</p>}
        <ActionButton type="button" className="primary-button" disabled={sending || saving || dirty || !settings || !Object.hasOwn(settings.price_plans, plan) || targets.length === 0} onClick={() => void dispatch()}>{sending ? '发送中…' : '下发'}</ActionButton>
        <ul aria-live="polite">{results.map(result => <li key={result.id}>{result.name}：{result.message}</li>)}</ul>
      </section></div>}</section>
}
