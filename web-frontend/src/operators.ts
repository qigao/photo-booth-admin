export type Operator = {
  id: string
  name: string
  slug: string
  region_id: string
  group_id: string
  description: string
  billing_plan: string
  subscription_status: string
  user_count: number
  station_count: number
}

export type OperatorForm = {
  name: string
  slug: string
  regionId: string
  groupId: string
  description: string
  billingPlan: string
  subscriptionStatus: string
  ownerUsername: string
  ownerPassword: string
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function text(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

function count(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) ? value : 0
}

export function normalizeOperatorsResponse(payload: unknown): Operator[] {
  if (!isRecord(payload)) return []
  const values = Array.isArray(payload.operators) ? payload.operators : Array.isArray(payload.tenants) ? payload.tenants : []
  return values.flatMap(value => {
    if (!isRecord(value)) return []
    const id = text(value.id)
    const name = text(value.name)
    const slug = text(value.slug)
    if (!id || !name || !slug) return []
    return [{
      id, name, slug,
      region_id: text(value.region_id),
      group_id: text(value.group_id),
      description: text(value.description),
      billing_plan: text(value.billing_plan),
      subscription_status: text(value.subscription_status),
      user_count: count(value.user_count),
      station_count: count(value.station_count),
    }]
  })
}

export function createOperatorPayload(form: OperatorForm): Record<string, string> {
  const payload: Record<string, string> = {
    name: form.name.trim(), slug: form.slug.trim(), region_id: form.regionId.trim(), group_id: form.groupId.trim(),
    description: form.description.trim(), billing_plan: form.billingPlan.trim(), subscription_status: form.subscriptionStatus.trim(),
  }
  if (form.ownerUsername.trim()) payload.owner_username = form.ownerUsername.trim()
  if (form.ownerPassword) payload.owner_password = form.ownerPassword
  return payload
}

export function createEmptyOperatorForm(): OperatorForm {
  return {
    name: '', slug: '', regionId: '', groupId: '', description: '', billingPlan: 'starter', subscriptionStatus: 'active',
    ownerUsername: '', ownerPassword: '',
  }
}
