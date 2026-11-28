import { isRetiredAdminPath } from './routes'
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
  settings: ['admin'],
  'service-health': ['super_admin'],
  members: ['admin', 'super_admin'],
  platform: ['super_admin'],
  audit: ['super_admin'],
  permissions: ['admin'],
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
  item('service-health', '/service-health'),
  item('members', '/members'),
  item('platform', '/platform'),
  item('audit', '/audit'),
  item('permissions', '/permissions'),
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

export function pathAllowedForRole(path: string, role: string | undefined): boolean {
  const pathname = path.split(/[?#]/, 1)[0] || '/'
  if (pathname === '/login' || pathname.startsWith('/login/')) return true

  if (isRetiredAdminPath(pathname)) return false
  const navigationKey = navigationKeyForPath(pathname)
  return navigationRoles[navigationKey]?.includes(role?.trim() ?? '') === true
}

function navigationKeyForPath(pathname: string): string {
  if (pathname === '/storage-settings') return 'service-health'
  if (pathname === '/dealer' || pathname.startsWith('/dealer/')) return 'dashboard'
  if (pathname === '/orders' || pathname.startsWith('/orders/') || pathname === '/bookings' || pathname.startsWith('/bookings/')) return 'orders'
  if (pathname === '/photo-delivery' || pathname.startsWith('/photo-delivery/') || pathname === '/photos' || pathname.startsWith('/photos/') || pathname === '/images' || pathname.startsWith('/images/')) return 'photos'
  if (pathname === '/users' || pathname.startsWith('/users/')) return 'members'
  if (pathname === '/settings' || pathname.startsWith('/settings/')) return 'settings'
  if (pathname === '/permissions' || pathname.startsWith('/permissions/')) return 'permissions'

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
