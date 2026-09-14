import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createDealerOverviewDetailQuery, createDealerOverviewQuery, dealerOverviewTrendDescription, dealerOverviewUpdatedAtLabel, hasTrendActivity, normalizeDealerOverview } from '../src/dealerOverview'

test('builds a scoped backend overview query without exposing a source selector', () => {
  assert.equal(createDealerOverviewQuery({ period: 'week', currency: 'USD', operatorId: 'dealer two', locationId: 'shop/2' }), 'period=week&currency=USD&operator_id=dealer+two&location_id=shop%2F2')
  assert.equal(createDealerOverviewQuery({ period: 'day', currency: 'CNY' }), 'period=day&currency=CNY')
})

test('builds detail links that preserve the selected overview scope', () => {
  const overview = normalizeDealerOverview({ period: 'day', currency: 'USD', source: 'channel', from: '2026-09-12T16:00:00Z', to: '2026-09-13T16:00:00Z' })
  assert.equal(createDealerOverviewDetailQuery(overview, 'orders', { operatorId: 'dealer-b', locationId: 'shop/2' }), 'tenant_id=dealer-b&location_id=shop%2F2&start_at=2026-09-12T16%3A00%3A00Z&end_at=2026-09-13T16%3A00%3A00Z&currency=USD&source=channel')
  assert.equal(createDealerOverviewDetailQuery(overview, 'settlements', { operatorId: 'dealer-b', locationId: 'shop/2' }), 'operator_id=dealer-b&location_id=shop%2F2&start_at=2026-09-12T16%3A00%3A00Z&end_at=2026-09-13T16%3A00%3A00Z&currency=USD&source=channel')
  assert.equal(createDealerOverviewDetailQuery(overview, 'operations', { operatorId: 'dealer-b', locationId: 'shop/2' }), 'operator_id=dealer-b&location_id=shop%2F2')
})

test('normalizes backend-owned period, source, finance and operator comparisons', () => {
  const result = normalizeDealerOverview({
    period: 'week', currency: 'CNY', source: 'simulation',
    finance: { gross_minor: 2500, refund_minor: 500, net_minor: 2000, paid_orders: 2, refunded_orders: 1, average_order_minor: 1250, refund_rate: 0.5, earning_devices: 1, revenue_per_earning_device_minor: 2500 },
    devices: { online: 3, offline: 1, blocked: 1, unknown: 2, total: 7, serviceable: 3, known: 5, serviceable_rate: 0.6 },
    trend: [{ label: '09/07', gross_minor: 2500, refund_minor: 500 }],
    comparison_level: 'operator',
    comparisons: [{ id: 'operator-a', name: '华南', gross_minor: 2500, refund_minor: 500, net_minor: 2000, paid_orders: 2, earning_devices: 1, serviceable: 2, known: 3 }],
    locations: [{ location_id: 'shop-a', name: 'Shop A', gross_minor: 2500, refund_minor: 500, net_minor: 2000, paid_orders: 2, refunded_orders: 1, average_order_minor: 1250, refund_rate: 0.5, earning_devices: 1, revenue_per_earning_device_minor: 2500, serviceable: 2, known: 3, serviceable_rate: 0.6667 }],
  })
  assert.equal(result.period, 'week')
  assert.equal(result.source, 'simulation')
  assert.equal(result.finance.netMinor, 2000)
  assert.deepEqual(result.devices, { online: 3, offline: 1, blocked: 1, unknown: 2, total: 7, serviceable: 3, known: 5, serviceableRate: 0.6 })
  assert.equal(result.locations[0].name, 'Shop A')
  assert.equal(result.locations[0].serviceable, 2)
  assert.equal(result.comparisonLevel, 'operator')
  assert.equal(result.comparisons[0].name, '华南')
  assert.equal(result.comparisons[0].grossMinor, 2500)
  assert.equal(result.trend[0].grossMinor, 2500)
})

test('uses safe empty defaults for malformed overview data', () => {
  const result = normalizeDealerOverview({ period: 'quarter', finance: { gross_minor: -1 }, trend: [{ label: 4 }] })
  assert.equal(result.period, 'day')
  assert.equal(result.source, 'unknown')
  assert.equal(result.finance.grossMinor, 0)
  assert.equal(result.devices.total, 0)
  assert.equal(result.comparisonLevel, 'device')
  assert.deepEqual(result.comparisons, [])
  assert.deepEqual(result.trend, [])
})

test('formats the backend snapshot time in the declared Shanghai timezone', () => {
  assert.match(dealerOverviewUpdatedAtLabel('2026-09-14T00:30:00Z'), /2026\/09\/14.*08:30.*上海时间/)
  assert.equal(dealerOverviewUpdatedAtLabel('not-a-time'), '更新时间未知')
})

test('distinguishes an empty generated timeline from real trend activity', () => {
  assert.equal(hasTrendActivity(normalizeDealerOverview(null)), false)
  assert.equal(hasTrendActivity(normalizeDealerOverview({ trend: [{ label: '09/14', gross_minor: 0, refund_minor: 0 }] })), false)
  assert.equal(hasTrendActivity(normalizeDealerOverview({ trend: [{ label: '09/14', gross_minor: 1, refund_minor: 0 }] })), true)
})

test('explains the readable bucket density for each revenue period', () => {
  assert.equal(dealerOverviewTrendDescription('day'), '今天按 4 小时时段比较确认收入与退款，共 6 组。')
  assert.equal(dealerOverviewTrendDescription('week'), '本周按天比较确认收入与退款，共 7 组。')
  assert.equal(dealerOverviewTrendDescription('month'), '本月按月内每 7 天区间汇总确认收入与退款，最后一组可能不足 7 天。')
})
