export type PrintMode = 'immediate' | 'deferred'

export type LegacyPrintSettings = {
  mode: PrintMode
  copies: number
  enabledPrinter: boolean
  revision: number
}

export type PrintSettingsPayload = {
  mode: PrintMode
  copies: number
  enabledPrinter: boolean
  expectedRevision: number
}

const defaults: LegacyPrintSettings = { mode: 'immediate', copies: 2, enabledPrinter: false, revision: 0 }

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

export function normalizePrintSettings(payload: unknown): LegacyPrintSettings {
  const source = isRecord(payload) && isRecord(payload.settings) ? payload.settings : isRecord(payload) ? payload : {}
  const mode = source.mode === 'deferred' ? 'deferred' : 'immediate'
  const copies = typeof source.copies === 'number' && Number.isInteger(source.copies) && source.copies >= 1 && source.copies <= 20 ? source.copies : defaults.copies
  const revision = typeof source.revision === 'number' && Number.isInteger(source.revision) && source.revision >= 0 ? source.revision : defaults.revision
  return { mode, copies, enabledPrinter: source.enabledPrinter === true, revision }
}

export function createPrintSettingsPayload(settings: LegacyPrintSettings): PrintSettingsPayload {
  return { mode: settings.mode, copies: settings.copies, enabledPrinter: settings.enabledPrinter, expectedRevision: settings.revision }
}
