import assert from 'node:assert/strict'
import test from 'node:test'
import { createConfigurationDraftPayload, createConfigurationPublishPayload, normalizeConfigurationReport } from '../src/configuration'

test('normalizes operator-shaped publication reports and legacy fallback', () => {
    const report = normalizeConfigurationReport({
      source: 'device',
      drafts: [{ id: 'draft-a', operator_id: 'operator-a', tenant_id: 'legacy-operator', location_id: null, revision: 2, reason: 'baseline', config: { currency: 'CNY' } }],
      versions: [{ id: 'version-a', source: 'device', config: { currency: 'CNY' } }],
      bindings: [{ id: 'binding-a', scope_key: 'default', version_id: 'version-a' }],
      deployments: [{ id: 'deployment-a', status: 'applied' }],
      devices: [{ id: 'device-a', name: 'Booth A', location: 'shop-a' }],
    })

    assert.equal(report.source, 'device')
    assert.equal(report.drafts[0].revision, 2)
    assert.equal(report.drafts[0].operator_id, 'operator-a')
    assert.deepEqual(report.drafts[0].config, { currency: 'CNY' })
    assert.equal(report.devices[0].location, 'shop-a')
})

test('falls back to tenant_id for old publication responses', () => {
  const report = normalizeConfigurationReport({ drafts: [{ id: 'draft-a', tenant_id: 'operator-a' }] })
  assert.equal(report.drafts[0].operator_id, 'operator-a')
})

test('keeps the draft revision and publish CAS fields explicit', () => {
    assert.deepEqual(createConfigurationDraftPayload({ operatorId: 'operator-a', locationId: '', source: 'device', configText: '{"currency":"CNY"}', reason: 'baseline', revision: 2 }), {
      operator_id: 'operator-a', source: 'device', config: { currency: 'CNY' }, reason: 'baseline', revision: 2,
    })
    assert.deepEqual(createConfigurationPublishPayload(2, null), { revision: 2 })
    assert.deepEqual(createConfigurationPublishPayload(2, 'version-a'), { revision: 2, expected_version_id: 'version-a' })
})
