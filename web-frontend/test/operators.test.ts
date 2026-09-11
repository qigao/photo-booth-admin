import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createOperatorPayload, normalizeOperatorsResponse, type OperatorForm } from '../src/operators'

test('normalizeOperatorsResponse prefers operator records and preserves management counts', () => {
  assert.deepEqual(normalizeOperatorsResponse({
    operators: [{
      id: 'operator-1', name: 'Frame Studio', slug: 'frame-studio', region_id: 'shanghai', group_id: 'bund',
      billing_plan: 'starter', subscription_status: 'active', user_count: 3, station_count: 2,
    }],
    tenants: [{ id: 'legacy-tenant', name: 'Should not win', slug: 'legacy' }],
  }), [{
    id: 'operator-1', name: 'Frame Studio', slug: 'frame-studio', region_id: 'shanghai', group_id: 'bund',
    description: '', billing_plan: 'starter', subscription_status: 'active', user_count: 3, station_count: 2,
  }])
})

test('normalizeOperatorsResponse accepts the legacy tenants response during rollout', () => {
  assert.deepEqual(normalizeOperatorsResponse({ tenants: [{ id: 'operator-2', name: 'Old API', slug: 'old-api' }] }), [{
    id: 'operator-2', name: 'Old API', slug: 'old-api', region_id: '', group_id: '', description: '',
    billing_plan: '', subscription_status: '', user_count: 0, station_count: 0,
  }])
})

test('createOperatorPayload sends username-only owner credentials', () => {
  const form: OperatorForm = {
    name: '  Frame Studio ', slug: ' frame-studio ', regionId: ' shanghai ', groupId: ' bund ',
    description: '  Main operator ', billingPlan: ' starter ', subscriptionStatus: ' active ',
    ownerUsername: '  owner ', ownerPassword: 'secret123',
  }
  assert.deepEqual(createOperatorPayload(form), {
    name: 'Frame Studio', slug: 'frame-studio', region_id: 'shanghai', group_id: 'bund', description: 'Main operator',
    billing_plan: 'starter', subscription_status: 'active', owner_username: 'owner', owner_password: 'secret123',
  })
})
