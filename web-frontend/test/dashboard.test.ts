import assert from 'node:assert/strict'
import { test } from 'node:test'
import { dashboardCards, storageUsagePercent, type DashboardOverview } from '../src/dashboard'

const overview: DashboardOverview = {
  total_images: 1240,
  total_albums: 18,
  total_stations: 4,
  active_orders: 7,
  total_storage: 250,
  storage_quota: 1000,
  net_revenue: 12880.5,
}

test('dashboard cards expose the Go analytics overview in a stable order', () => {
  assert.deepEqual(dashboardCards(overview), [
    { key: 'total_images', label: '图片', value: '1,240' },
    { key: 'total_albums', label: '相册', value: '18' },
    { key: 'total_stations', label: '设备', value: '4' },
    { key: 'active_orders', label: '进行中订单', value: '7' },
    { key: 'net_revenue', label: '净收入', value: '¥12,880.50' },
    { key: 'storage', label: '存储使用', value: '25%' },
  ])
})

test('storage usage is bounded and reports an unknown quota safely', () => {
  assert.equal(storageUsagePercent(1200, 1000), 100)
  assert.equal(storageUsagePercent(-1, 1000), 0)
  assert.equal(storageUsagePercent(10, 0), null)
})
