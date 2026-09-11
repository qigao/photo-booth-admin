import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createOperatorSettingsPayload, normalizeOperatorSettings, type OperatorSettings } from '../src/settings'

test('normalizes Go operator settings without exposing unrelated fields', () => {
  assert.deepEqual(normalizeOperatorSettings({ id: 'operator-1', name: 'Studio', brand_color: '#2f5d50', features: { gallery: true }, price_plans: { basic: {} } }), {
    id: 'operator-1', name: 'Studio', description: '', site_title: '', brand_color: '#2f5d50', logo_url: '', favicon_url: '', support_email: '', website_url: '',
  })
})

test('creates a trimmed operator settings update payload', () => {
  const settings: OperatorSettings = { id: 'operator-1', name: '  Studio ', description: '  Photos ', site_title: '  Site ', brand_color: ' #2f5d50 ', logo_url: '', favicon_url: '', support_email: ' help@example.test ', website_url: ' https://example.test ', }
  assert.deepEqual(createOperatorSettingsPayload(settings), {
    name: 'Studio', description: 'Photos', site_title: 'Site', brand_color: '#2f5d50', logo_url: '', favicon_url: '', support_email: 'help@example.test', website_url: 'https://example.test',
  })
})
