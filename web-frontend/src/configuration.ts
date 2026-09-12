export type ConfigurationSource = 'device' | 'simulation'

export type ConfigurationDevice = {
  id: string
  name: string
  location?: string
  serial?: string
  status?: string
}

export type ConfigurationDraft = {
  id: string
  operator_id: string
  location_id: string | null
  scope_key: string
  source: ConfigurationSource
  config: Record<string, unknown>
  revision: number
  reason: string
  inherit: boolean
  created_at?: string
  updated_at?: string
}

export type ConfigurationVersion = {
  id: string
  operator_id?: string
  location_id?: string | null
  scope_key?: string
  source: ConfigurationSource
  config: Record<string, unknown>
  reason?: string
  created_at?: string
}

export type ConfigurationBinding = {
  id: string
  operator_id?: string
  location_id?: string | null
  scope_key: string
  source: ConfigurationSource
  version_id: string
  updated_at?: string
}

export type ConfigurationDeployment = {
  id: string
  operator_id?: string
  location_id?: string
  device_id: string
  source: ConfigurationSource
  version_id: string
  binding_version_id: string
  kind: string
  status: string
  operation_id?: string
  message?: string
  created_at?: string
}

export type ConfigurationReport = {
  source: ConfigurationSource
  drafts: ConfigurationDraft[]
  versions: ConfigurationVersion[]
  bindings: ConfigurationBinding[]
  deployments: ConfigurationDeployment[]
  devices: ConfigurationDevice[]
}

function objectValue(value: unknown): Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : {}
}

function stringValue(value: unknown, fallback = ''): string {
  return typeof value === 'string' ? value : fallback
}

function sourceValue(value: unknown): ConfigurationSource {
  return value === 'simulation' ? 'simulation' : 'device'
}

export function normalizeConfigurationReport(payload: unknown): ConfigurationReport {
  const root = objectValue(payload)
  const normalizeConfig = (value: unknown) => objectValue(value)
  const drafts = Array.isArray(root.drafts) ? root.drafts.map(value => {
    const item = objectValue(value)
    return {
      id: stringValue(item.id), operator_id: stringValue(item.operator_id || item.tenant_id), location_id: typeof item.location_id === 'string' && item.location_id ? item.location_id : null,
      scope_key: stringValue(item.scope_key, 'default'), source: sourceValue(item.source), config: normalizeConfig(item.config),
      revision: typeof item.revision === 'number' ? item.revision : 0, reason: stringValue(item.reason), inherit: item.inherit === true,
      created_at: stringValue(item.created_at) || undefined, updated_at: stringValue(item.updated_at) || undefined,
    }
  }) : []
  const versions = Array.isArray(root.versions) ? root.versions.map(value => {
    const item = objectValue(value)
    return { id: stringValue(item.id), operator_id: stringValue(item.operator_id || item.tenant_id) || undefined, location_id: typeof item.location_id === 'string' ? item.location_id : null, scope_key: stringValue(item.scope_key) || undefined, source: sourceValue(item.source), config: normalizeConfig(item.config), reason: stringValue(item.reason) || undefined, created_at: stringValue(item.created_at) || undefined }
  }) : []
  const bindings = Array.isArray(root.bindings) ? root.bindings.map(value => {
    const item = objectValue(value)
    return { id: stringValue(item.id), operator_id: stringValue(item.operator_id || item.tenant_id) || undefined, location_id: typeof item.location_id === 'string' ? item.location_id : null, scope_key: stringValue(item.scope_key, 'default'), source: sourceValue(item.source), version_id: stringValue(item.version_id), updated_at: stringValue(item.updated_at) || undefined }
  }) : []
  const deployments = Array.isArray(root.deployments) ? root.deployments.map(value => {
    const item = objectValue(value)
    return { id: stringValue(item.id), operator_id: stringValue(item.operator_id || item.tenant_id) || undefined, location_id: stringValue(item.location_id) || undefined, device_id: stringValue(item.device_id), source: sourceValue(item.source), version_id: stringValue(item.version_id), binding_version_id: stringValue(item.binding_version_id), kind: stringValue(item.kind), status: stringValue(item.status), operation_id: stringValue(item.operation_id) || undefined, message: stringValue(item.message) || undefined, created_at: stringValue(item.created_at) || undefined }
  }) : []
  const devices = Array.isArray(root.devices) ? root.devices.map(value => {
    const item = objectValue(value)
    return { id: stringValue(item.id), name: stringValue(item.name, stringValue(item.id)), location: stringValue(item.location) || undefined, serial: stringValue(item.serial) || undefined, status: stringValue(item.status) || undefined }
  }) : []
  return { source: sourceValue(root.source), drafts, versions, bindings, deployments, devices }
}

export function configurationText(config: Record<string, unknown>): string {
  return JSON.stringify(config, null, 2)
}

export function parseConfigurationText(text: string): Record<string, unknown> {
  const parsed: unknown = JSON.parse(text)
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) throw new Error('配置必须是 JSON 对象')
  return parsed as Record<string, unknown>
}

export function createConfigurationDraftPayload(input: { id?: string; operatorId?: string; locationId: string; source: ConfigurationSource; configText: string; reason: string; revision?: number; inherit?: boolean }): Record<string, unknown> {
  const payload: Record<string, unknown> = { source: input.source, config: parseConfigurationText(input.configText), reason: input.reason.trim() }
  if (input.id) payload.id = input.id
  if (input.operatorId?.trim()) payload.operator_id = input.operatorId.trim()
  if (input.locationId.trim()) payload.location_id = input.locationId.trim()
  if (input.revision !== undefined) payload.revision = input.revision
  if (input.inherit) payload.inherit = true
  return payload
}

export function createConfigurationPublishPayload(revision: number, expectedVersionID: string | null): Record<string, unknown> {
  return { revision, ...(expectedVersionID ? { expected_version_id: expectedVersionID } : {}) }
}
