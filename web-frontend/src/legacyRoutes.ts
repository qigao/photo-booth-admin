import type { LegacyCapabilityGroup } from './legacyCapabilities'
import { legacyCapabilities } from './legacyCapabilities'

export type LegacyNavigationItem = {
  key: string
  path: string
  label: string
  group: LegacyCapabilityGroup
  capability: string
}

const navigationRoles: Readonly<Record<string, readonly string[]>> = {
  dashboard: ['admin', 'accountant'],
  analytics: ['admin', 'accountant', 'super_admin'],
  settlements: ['admin', 'accountant'],
  orders: ['admin', 'printer_store', 'user'],
  configuration: ['admin'],
  'payment-settings': ['admin'],
  service: ['admin'],
  supplies: ['admin'],
  operations: ['admin'],
  devices: ['admin', 'super_admin'],
  'device-models': ['super_admin'],
  'software-packages': ['admin', 'super_admin'],
  'service-health': ['super_admin'],
  locations: ['admin'],
  members: ['admin', 'super_admin'],
  platform: ['super_admin'],
  audit: ['super_admin'],
  'field-bindings': ['admin'],
  permissions: ['admin'],
  'alert-rules': ['super_admin'],
  'mqtt-activity': ['admin'],
  events: ['admin'],
}

const item = (key: string, path: string, capability = key): LegacyNavigationItem => {
  const capabilityInfo = legacyCapabilities.find(value => value.key === capability)
  if (!capabilityInfo) throw new Error(`Unknown legacy capability: ${capability}`)
  return { key, path, label: capabilityInfo.label, group: capabilityInfo.group, capability }
}

// Preserve the current product navigation order. The
// React app can change its renderer without changing the admin's mental model.
export const legacyNavigation: readonly LegacyNavigationItem[] = [
  { key: 'dashboard', path: '/', label: '运营概览', group: '平台功能', capability: 'dealer-home' },
  item('analytics', '/analytics'),
  item('settlements', '/settlements'),
  item('orders', '/bookings'),
  item('configuration', '/configuration'),
  item('payment-settings', '/payment-settings'),
  item('service-health', '/service-health'),
  item('service', '/service'),
  item('supplies', '/supplies'),
  item('operations', '/operations'),
  item('devices', '/devices'),
  item('device-models', '/device-models'),
  item('software-packages', '/software-packages'),
  item('locations', '/locations'),
  item('members', '/members'),
  item('platform', '/platform'),
  item('audit', '/audit'),
  item('field-bindings', '/field-bindings'),
  item('permissions', '/permissions'),
  item('alert-rules', '/alert-rules'),
  item('mqtt-activity', '/mqtt/activity'),
  item('events', '/events'),
]

export function legacyNavigationForRole(role: string | undefined): LegacyNavigationItem[] {
  const normalizedRole = role?.trim() ?? ''
  if (!normalizedRole) return []
  return legacyNavigation.filter(item => navigationRoles[item.key]?.includes(normalizedRole) === true)
}

export function homePathForRole(role: string | undefined): '/' | '/bookings' | '/platform' {
  if (role === 'super_admin') return '/platform'
  return role === 'user' || role === 'printer_store' ? '/bookings' : '/'
}

export function showsDeviceOverviewForRole(role: string | undefined): boolean {
  return role === 'admin'
}

export function pathAllowedForRole(path: string, role: string | undefined): boolean {
  const pathname = path.split(/[?#]/, 1)[0] || '/'
  if (pathname === '/login' || pathname.startsWith('/login/')) return true

  const navigationKey = navigationKeyForPath(pathname)
  return navigationRoles[navigationKey]?.includes(role?.trim() ?? '') === true
}

function navigationKeyForPath(pathname: string): string {
  if (pathname === '/mqtt-settings' || pathname === '/storage-settings' || pathname === '/acl-settings') return 'service-health'
  if (pathname === '/dealer' || pathname.startsWith('/dealer/')) return 'dashboard'
  if (pathname === '/orders' || pathname.startsWith('/orders/') || pathname === '/bookings' || pathname.startsWith('/bookings/')) return 'orders'
  if (pathname === '/photo-delivery' || pathname.startsWith('/photo-delivery/') || pathname === '/photos' || pathname.startsWith('/photos/') || pathname === '/images' || pathname.startsWith('/images/')) return 'photos'
  if (pathname === '/users' || pathname.startsWith('/users/')) return 'members'
  if (pathname === '/settings' || pathname.startsWith('/settings/')) return 'configuration'
  if (pathname === '/events' || pathname.startsWith('/events/')) return 'events'
  if (pathname === '/permissions' || pathname.startsWith('/permissions/')) return 'permissions'
  if (pathname === '/mqtt/activity' || pathname.startsWith('/mqtt/activity/')) return 'mqtt-activity'
  if (pathname === '/device-management/packages' || pathname === '/software-packages') return 'software-packages'
  if (pathname === '/device-management/pricing' || pathname === '/configuration' || pathname.startsWith('/configuration/')) return 'configuration'
  if (pathname === '/device-models') return 'device-models'
  if (pathname === '/devices' || pathname.startsWith('/devices/')) return 'devices'

  const canonicalItem = legacyNavigation.find(item => pathname === item.path || (item.path !== '/' && pathname.startsWith(`${item.path}/`)))
  return canonicalItem?.key ?? 'dashboard'
}

export function legacyNavigationGroups(role: string | undefined): Array<{ group: LegacyCapabilityGroup; items: LegacyNavigationItem[] }> {
  const groups: Array<{ group: LegacyCapabilityGroup; items: LegacyNavigationItem[] }> = []
  for (const navigationItem of legacyNavigationForRole(role)) {
    const current = groups.find(value => value.group === navigationItem.group)
    if (current) current.items.push(navigationItem)
    else groups.push({ group: navigationItem.group, items: [navigationItem] })
  }
  return groups
}
