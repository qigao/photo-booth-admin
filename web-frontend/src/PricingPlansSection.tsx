import { ActionButton } from './ActionButton'
import { useEffect, useState } from 'react'
import { ApiError, type ApiClient } from './api'
import { createOperatorSettingsPayload, createOperatorSettingsQuery, normalizeOperatorSettings, parsePricePlansText, pricePlansText, type OperatorSettings } from './settings'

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

  return <section className="page-panel pricing-plans-page" aria-labelledby="pricing-plans-title" aria-busy={loading || saving}><div className="page-heading"><div><p className="eyebrow">PRICING</p><h2 id="pricing-plans-title">价格方案</h2><p className="page-description">这里保存的价格将用于设备支付请求。</p></div></div><p className="inline-info">价格使用货币单位；折扣率是 0–1 之间的小数。修改配置不会直接激活设备，启用前仍会校验方案。</p>{error && <p className="inline-error" role="alert">{error}</p>}{saved && <p className="save-status" role="status">价格方案已保存。</p>}{loading ? <div className="settings-skeleton skeleton" aria-label="正在加载价格方案" /> : <div className="price-plan-editor"><label htmlFor="configuration-price-plans">Price plans JSON<textarea id="configuration-price-plans" rows={14} value={draft} onChange={event => setDraft(event.target.value)} placeholder={'{\n  "standard": {\n    "note": "默认方案",\n    "currencies": { "CNY": { "price": 5, "discount_rules": [] } }\n  }\n}'} /></label><div className="form-actions"><ActionButton className="primary-button" type="button" onClick={() => void save()} disabled={saving || !settings}>{saving ? '保存中…' : '保存价格方案'}</ActionButton></div></div>}</section>
}
