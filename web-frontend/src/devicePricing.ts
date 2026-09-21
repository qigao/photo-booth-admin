import type { PricePlan, PriceRule } from './settings'

export function devicePricePlanId(deviceId: string): string {
  if (!deviceId.trim()) throw new Error('请选择设备')
  return `device/${encodeURIComponent(deviceId)}`
}

export function buildDevicePriceRule(price: number, rules: PriceRule['discount_rules'], mode: string, unit: number): PriceRule {
  if (!Number.isFinite(price) || price <= 0) throw new Error('单价必须大于 0')
  const quantities = new Set<number>()
  for (const rule of rules) {
    if (!Number.isSafeInteger(rule.min_quantity) || rule.min_quantity < 1 || quantities.has(rule.min_quantity)) throw new Error('最低数量必须是不同的正整数')
    if (!Number.isFinite(rule.discount_rate) || rule.discount_rate <= 0 || rule.discount_rate > 1) throw new Error('折扣系数必须大于 0 且不超过 1')
    quantities.add(rule.min_quantity)
  }
  if (!['none', 'floor'].includes(mode)) throw new Error('不支持的取整方式')
  if (mode === 'floor' && (!Number.isFinite(unit) || unit <= 0)) throw new Error('取整单位必须大于 0')
  const discounts = rules.map(rule => ({ ...rule }))
  if (!quantities.has(1)) discounts.push({ min_quantity: 1, discount_rate: 1 })
  return { price, discount_rules: discounts.sort((a, b) => a.min_quantity - b.min_quantity), ...(mode === 'floor' ? { rounding: { mode, unit } } : {}) }
}

export function updateDevicePricePlan(previous: PricePlan | undefined, currency: string, rule: PriceRule, name: string): PricePlan {
  if (!/^[A-Z]{3}$/.test(currency)) throw new Error('币种必须是三位大写代码，如 CNY')
  return { note: previous?.note || name, currencies: { ...previous?.currencies, [currency]: rule } }
}

export function devicePricingCommand(deviceId: string) {
  // Existing saved-plan resolution and v3 encoding consume these separate adapter fields.
  return { type: 'config_update', payload: { config_scope: 'pricing', scope: 'pricing', active_plan: devicePricePlanId(deviceId) } }
}
