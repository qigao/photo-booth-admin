import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createOperatorSettingsPayload, createOperatorSettingsQuery, normalizeOperatorSettings, parsePricePlansText, type OperatorSettings } from '../src/settings'

test('creates an explicit operator scope query for platform settings', () => {
  assert.equal(createOperatorSettingsQuery(' operator-a '), '?operator_id=operator-a')
  assert.equal(createOperatorSettingsQuery(''), '')
})

test('normalizes Go operator settings without exposing unrelated fields', () => {
  assert.deepEqual(normalizeOperatorSettings({ id: 'operator-1', name: 'Studio', brand_color: '#2f5d50', features: { gallery: true }, price_plans: { basic: {} } }), {
    id: 'operator-1', name: 'Studio', description: '', site_title: '', brand_color: '#2f5d50', logo_url: '', favicon_url: '', support_email: '', website_url: '', price_plans: {},
  })
})

test('creates a trimmed operator settings update payload', () => {
  const settings: OperatorSettings = { id: 'operator-1', name: '  Studio ', description: '  Photos ', site_title: '  Site ', brand_color: ' #2f5d50 ', logo_url: '', favicon_url: '', support_email: ' help@example.test ', website_url: ' https://example.test ', price_plans: { standard: { note: 'Default', currencies: { CNY: { price: 5, discount_rules: [] } } } } }
  assert.deepEqual(createOperatorSettingsPayload(settings), {
    name: 'Studio', description: 'Photos', site_title: 'Site', brand_color: '#2f5d50', logo_url: '', favicon_url: '', support_email: 'help@example.test', website_url: 'https://example.test', price_plans: settings.price_plans,
  })
})

test('normalizes and parses Go price plans without accepting malformed entries', () => {
  const settings = normalizeOperatorSettings({ price_plans: { standard: { note: 'Default', currencies: { CNY: { price: 5, discount_rules: [{ min_quantity: 1, discount_rate: 1 }] } } }, broken: { currencies: { CNY: { price: '5' } } } } })
  assert.deepEqual(settings.price_plans, { standard: { note: 'Default', currencies: { CNY: { price: 5, discount_rules: [{ min_quantity: 1, discount_rate: 1 }] } } } })
  assert.deepEqual(parsePricePlansText(JSON.stringify(settings.price_plans)), settings.price_plans)
  assert.deepEqual(parsePricePlansText('{}'), {})
  assert.throws(() => parsePricePlansText('{"broken":{"currencies":{"CNY":{"price":"5"}}}}'), /至少需要一个/)
})
