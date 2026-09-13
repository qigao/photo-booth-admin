import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createDealerOverviewQuery, normalizeDealerOverview } from '../src/dealerOverview'

test('builds a scoped backend overview query without exposing a source selector', () => {
  assert.equal(createDealerOverviewQuery({ period: 'week', currency: 'USD', operatorId: 'dealer two', locationId: 'shop/2' }), 'period=week&currency=USD&operator_id=dealer+two&location_id=shop%2F2')
  assert.equal(createDealerOverviewQuery({ period: 'day', currency: 'CNY' }), 'period=day&currency=CNY')
})

test('normalizes backend-owned period, source, finance and device metrics', () => {
  const result = normalizeDealerOverview({
    period: 'week', currency: 'CNY', source: 'simulation',
    finance: { gross_minor: 2500, refund_minor: 500, net_minor: 2000, paid_orders: 2, refunded_orders: 1, average_order_minor: 1250, refund_rate: 0.5, earning_devices: 1, revenue_per_earning_device_minor: 2500 },
    devices: { online: 3, offline: 1, blocked: 1, unknown: 2, total: 7 },
    trend: [{ label: '09/07', gross_minor: 2500, refund_minor: 500 }],
    locations: [{ location_id: 'shop-a', name: 'Shop A', gross_minor: 2500, refund_minor: 500, net_minor: 2000, paid_orders: 2, refunded_orders: 1, average_order_minor: 1250, refund_rate: 0.5, earning_devices: 1, revenue_per_earning_device_minor: 2500 }],
  })
  assert.equal(result.period, 'week')
  assert.equal(result.source, 'simulation')
  assert.equal(result.finance.netMinor, 2000)
  assert.deepEqual(result.devices, { online: 3, offline: 1, blocked: 1, unknown: 2, total: 7 })
  assert.equal(result.locations[0].name, 'Shop A')
  assert.equal(result.trend[0].grossMinor, 2500)
})

test('uses safe empty defaults for malformed overview data', () => {
  const result = normalizeDealerOverview({ period: 'quarter', finance: { gross_minor: -1 }, trend: [{ label: 4 }] })
  assert.equal(result.period, 'day')
  assert.equal(result.source, 'unknown')
  assert.equal(result.finance.grossMinor, 0)
  assert.equal(result.devices.total, 0)
  assert.deepEqual(result.trend, [])
})
