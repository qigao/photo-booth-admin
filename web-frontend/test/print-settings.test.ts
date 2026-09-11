import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createPrintSettingsPayload, normalizePrintSettings, type LegacyPrintSettings } from '../src/printSettings'

test('normalizes legacy print settings with safe defaults', () => {
  assert.deepEqual(normalizePrintSettings({ settings: { mode: 'deferred', copies: 3, enabledPrinter: true, revision: 4 } }), {
    mode: 'deferred', copies: 3, enabledPrinter: true, revision: 4,
  })
  assert.deepEqual(normalizePrintSettings({}), { mode: 'immediate', copies: 2, enabledPrinter: false, revision: 0 })
})

test('creates the revisioned legacy print settings update payload', () => {
  const settings: LegacyPrintSettings = { mode: 'deferred', copies: 3, enabledPrinter: true, revision: 4 }
  assert.deepEqual(createPrintSettingsPayload(settings), {
    mode: 'deferred', copies: 3, enabledPrinter: true, expectedRevision: 4,
  })
})
