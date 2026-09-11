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
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function text(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

export function normalizeOperatorSettings(payload: unknown): OperatorSettings {
  if (!isRecord(payload)) return { id: '', name: '', description: '', site_title: '', brand_color: '', logo_url: '', favicon_url: '', support_email: '', website_url: '' }
  return {
    id: text(payload.id).trim(), name: text(payload.name), description: text(payload.description), site_title: text(payload.site_title),
    brand_color: text(payload.brand_color), logo_url: text(payload.logo_url), favicon_url: text(payload.favicon_url), support_email: text(payload.support_email), website_url: text(payload.website_url),
  }
}

export function createOperatorSettingsPayload(settings: OperatorSettings): Omit<OperatorSettings, 'id'> {
  return {
    name: settings.name.trim(), description: settings.description.trim(), site_title: settings.site_title.trim(), brand_color: settings.brand_color.trim(),
    logo_url: settings.logo_url.trim(), favicon_url: settings.favicon_url.trim(), support_email: settings.support_email.trim(), website_url: settings.website_url.trim(),
  }
}
