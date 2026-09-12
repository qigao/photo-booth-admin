export type OperatorSettings = {
  id: string
  name: string
  description: string
  site_title: string
  brand_color: string
  logo_url: string
  favicon_url: string
  support_email: string
  website_url: string
  price_plans: Record<string, PricePlan>
}

export function createOperatorSettingsQuery(operatorId?: string): string {
  const value = operatorId?.trim()
  return value ? `?operator_id=${encodeURIComponent(value)}` : ''
}

export type PricePlan = {
  note: string
  currencies: Record<string, PriceRule>
}

export type PriceRule = {
  price: number
  discount_rules: Array<{ min_quantity: number; discount_rate: number }>
  rounding?: { mode: string; unit?: number }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function text(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function record(value: unknown): Record<string, unknown> | null {
  return isRecord(value) ? value : null
}

function normalizePricePlans(value: unknown): Record<string, PricePlan> {
  const source = record(value)
  if (!source) return {}
  const plans: Record<string, PricePlan> = {}
  for (const [planId, planValue] of Object.entries(source)) {
    const plan = record(planValue)
    const currencies = record(plan?.currencies)
    if (!plan || !currencies) continue
    const normalizedCurrencies: Record<string, PriceRule> = {}
    for (const [currency, currencyValue] of Object.entries(currencies)) {
      const rule = record(currencyValue)
      if (!rule || typeof rule.price !== 'number' || !Number.isFinite(rule.price)) continue
      const discounts = Array.isArray(rule.discount_rules) ? rule.discount_rules.flatMap(item => {
        const discount = record(item)
        if (!discount || typeof discount.min_quantity !== 'number' || typeof discount.discount_rate !== 'number') return []
        return [{ min_quantity: discount.min_quantity, discount_rate: discount.discount_rate }]
      }) : []
      const rounding = record(rule.rounding)
      normalizedCurrencies[currency] = {
        price: rule.price,
        discount_rules: discounts,
        ...(rounding && typeof rounding.mode === 'string' ? { rounding: { mode: rounding.mode, ...(typeof rounding.unit === 'number' ? { unit: rounding.unit } : {}) } } : {}),
      }
    }
    if (Object.keys(normalizedCurrencies).length > 0) plans[planId] = { note: text(plan.note), currencies: normalizedCurrencies }
  }
  return plans
}

export function pricePlansText(pricePlans: Record<string, PricePlan>): string {
  return JSON.stringify(pricePlans, null, 2)
}

export function parsePricePlansText(value: string): Record<string, PricePlan> {
  if (!value.trim() || value.trim() === '{}') return {}
  let parsed: unknown
  try { parsed = JSON.parse(value) } catch { throw new Error('价格方案必须是有效的 JSON 对象') }
  const normalized = normalizePricePlans(parsed)
  if (Object.keys(normalized).length === 0) throw new Error('至少需要一个包含货币价格的价格方案')
  return normalized
}

export function normalizeOperatorSettings(payload: unknown): OperatorSettings {
  if (!isRecord(payload)) return { id: '', name: '', description: '', site_title: '', brand_color: '', logo_url: '', favicon_url: '', website_url: '', support_email: '', price_plans: {} }
  return {
    id: text(payload.id).trim(), name: text(payload.name), description: text(payload.description), site_title: text(payload.site_title),
    brand_color: text(payload.brand_color), logo_url: text(payload.logo_url), favicon_url: text(payload.favicon_url), support_email: text(payload.support_email), website_url: text(payload.website_url), price_plans: normalizePricePlans(payload.price_plans),
  }
}

export function createOperatorSettingsPayload(settings: OperatorSettings, pricePlans = settings.price_plans): Omit<OperatorSettings, 'id' | 'price_plans'> & { price_plans?: Record<string, PricePlan> } {
  return {
    name: settings.name.trim(), description: settings.description.trim(), site_title: settings.site_title.trim(), brand_color: settings.brand_color.trim(),
    logo_url: settings.logo_url.trim(), favicon_url: settings.favicon_url.trim(), support_email: settings.support_email.trim(), website_url: settings.website_url.trim(), ...(Object.keys(pricePlans).length > 0 ? { price_plans: pricePlans } : {}),
  }
}
