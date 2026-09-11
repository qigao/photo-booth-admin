import assert from 'node:assert/strict'
import { test } from 'node:test'
import { normalizeAnalyticsResponse } from '../src/analytics'

test('normalizes Go analytics distributions and recent activity', () => {
  assert.deepEqual(normalizeAnalyticsResponse({
    trends: [{ month: '2026-09', count: 4 }, { month: '', count: 2 }, { month: 'bad', count: -1 }],
    formats: [{ name: 'jpg', value: 3 }, { name: '', value: 2 }],
    income_distribution: [{ name: 'Store A', value: 12.5 }],
    recent_activity: [{ action: 'login', status: 'success', created_at: '2026-09-11T08:00:00Z' }, { action: '', status: 'denied' }],
  }), {
    trends: [{ month: '2026-09', count: 4 }],
    formats: [{ name: 'jpg', value: 3 }],
    income: [{ name: 'Store A', value: 12.5 }],
    recentActivity: [{ action: 'login', status: 'success', created_at: '2026-09-11T08:00:00Z' }],
  })
})
