export type DashboardOverview = {
  total_images: number
  total_albums: number
  total_stations?: number
  active_orders: number
  total_storage: number
  storage_quota: number
  net_revenue: number
}

export type DashboardResponse = {
  overview: DashboardOverview
  recent_activity?: Array<{
    action?: string
    status?: string
    created_at?: string
  }>
}

export type DashboardCard = {
  key: string
  label: string
  value: string
}

const numberFormatter = new Intl.NumberFormat('zh-CN')
const currencyFormatter = new Intl.NumberFormat('zh-CN', { style: 'currency', currency: 'CNY' })

export function storageUsagePercent(totalStorage: number, storageQuota: number): number | null {
  if (!Number.isFinite(storageQuota) || storageQuota <= 0) return null
  const used = Number.isFinite(totalStorage) ? totalStorage : 0
  return Math.min(100, Math.max(0, Math.round((used / storageQuota) * 100)))
}

export function dashboardCards(overview: DashboardOverview): DashboardCard[] {
  const storage = storageUsagePercent(overview.total_storage, overview.storage_quota)
  return [
    { key: 'total_images', label: '图片', value: numberFormatter.format(overview.total_images) },
    { key: 'total_albums', label: '相册', value: numberFormatter.format(overview.total_albums) },
    { key: 'total_stations', label: '设备', value: numberFormatter.format(overview.total_stations ?? 0) },
    { key: 'active_orders', label: '进行中订单', value: numberFormatter.format(overview.active_orders) },
    { key: 'net_revenue', label: '净收入', value: currencyFormatter.format(overview.net_revenue) },
    { key: 'storage', label: '存储使用', value: storage === null ? '未知' : `${storage}%` },
  ]
}
