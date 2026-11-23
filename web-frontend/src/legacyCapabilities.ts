export type LegacyCapabilityGroup = '设备运行' | '订单交付' | '客户成员' | '配置财务' | '平台功能' | '消息事件'

export type LegacyCapability = {
  key: string
  label: string
  group: LegacyCapabilityGroup
  sourceRoute: string
  apiOwner: 'go-backend'
}

// This list is intentionally derived from the legacy admin's new design. It
// keeps the React shell from silently shrinking the product surface while Go
// APIs are migrated underneath it.
export const legacyCapabilities: readonly LegacyCapability[] = [
  { key: 'dealer-home', label: '经销商首页', group: '平台功能', sourceRoute: '/dealer', apiOwner: 'go-backend' },
  { key: 'devices', label: '设备管理', group: '设备运行', sourceRoute: '/devices', apiOwner: 'go-backend' },
  { key: 'device-models', label: '设备型号', group: '设备运行', sourceRoute: '/device-models', apiOwner: 'go-backend' },
  { key: 'software-packages', label: '软件包', group: '设备运行', sourceRoute: '/software-packages', apiOwner: 'go-backend' },
  { key: 'mqtt-settings', label: 'MQTT 服务器', group: '配置财务', sourceRoute: '/mqtt-settings', apiOwner: 'go-backend' },
  { key: 'locations', label: '位置管理', group: '设备运行', sourceRoute: '/locations', apiOwner: 'go-backend' },
  { key: 'device-lifecycle', label: '设备生命周期', group: '设备运行', sourceRoute: '/devices/:id/lifecycle', apiOwner: 'go-backend' },
  { key: 'mqtt-activity', label: '消息记录', group: '消息事件', sourceRoute: '/mqtt/activity', apiOwner: 'go-backend' },
  { key: 'orders', label: '订单管理', group: '订单交付', sourceRoute: '/bookings', apiOwner: 'go-backend' },
  { key: 'customer-print-settings', label: '客户打印', group: '订单交付', sourceRoute: '/devices/:id/print-settings', apiOwner: 'go-backend' },
  { key: 'service', label: '服务中心', group: '客户成员', sourceRoute: '/service', apiOwner: 'go-backend' },
  { key: 'events', label: '事件分析', group: '消息事件', sourceRoute: '/events', apiOwner: 'go-backend' },
  { key: 'operations', label: '运维工单', group: '客户成员', sourceRoute: '/operations', apiOwner: 'go-backend' },
  { key: 'supplies', label: '耗材管理', group: '设备运行', sourceRoute: '/supplies', apiOwner: 'go-backend' },
  { key: 'acl-settings', label: '访问规则', group: '配置财务', sourceRoute: '/acl-settings', apiOwner: 'go-backend' },
  { key: 'storage-settings', label: '存储设置', group: '配置财务', sourceRoute: '/storage-settings', apiOwner: 'go-backend' },
  { key: 'payment-settings', label: '支付设定', group: '配置财务', sourceRoute: '/payment-settings', apiOwner: 'go-backend' },
  { key: 'configuration', label: '配置发布', group: '配置财务', sourceRoute: '/configuration', apiOwner: 'go-backend' },
  { key: 'settlements', label: '财务结算', group: '配置财务', sourceRoute: '/settlements', apiOwner: 'go-backend' },
  { key: 'members', label: '成员管理', group: '客户成员', sourceRoute: '/members', apiOwner: 'go-backend' },
  { key: 'audit', label: '审计日志', group: '平台功能', sourceRoute: '/audit', apiOwner: 'go-backend' },
  { key: 'platform', label: '平台管理', group: '平台功能', sourceRoute: '/platform', apiOwner: 'go-backend' },
  { key: 'field-bindings', label: '现场用户', group: '平台功能', sourceRoute: '/field-bindings', apiOwner: 'go-backend' },
  { key: 'alert-rules', label: '告警规则', group: '平台功能', sourceRoute: '/alert-rules', apiOwner: 'go-backend' },
  { key: 'permissions', label: '权限管理', group: '平台功能', sourceRoute: '/permissions', apiOwner: 'go-backend' },
  { key: 'analytics', label: '经营分析', group: '订单交付', sourceRoute: '/analytics', apiOwner: 'go-backend' },
]

export function legacyCapability(key: string): LegacyCapability | undefined {
  return legacyCapabilities.find(capability => capability.key === key)
}
