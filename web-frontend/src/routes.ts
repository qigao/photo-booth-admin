export type AppRoute =
  | 'login' | 'dashboard' | 'dealer' | 'analytics' | 'settlements' | 'orders'
  | 'service-health' | 'members' | 'platform' | 'audit' | 'permissions'
  | 'users' | 'settings' | 'retired'

const retiredPrefixes = [
  '/devices', '/device-models', '/device-management', '/software-packages', '/locations',
  '/mqtt', '/mqtt-settings', '/acl-settings', '/events', '/field-bindings', '/alert-rules',
  '/payment-settings', '/configuration', '/operations', '/service', '/supplies',
]

export function isRetiredAdminPath(path: string): boolean {
  const pathname = path.split(/[?#]/, 1)[0]
  return retiredPrefixes.some(prefix => pathname === prefix || pathname.startsWith(prefix + '/'))
}

export function routeForPath(path: string): AppRoute {
  path = path.split(/[?#]/, 1)[0] || '/'
  if (isRetiredAdminPath(path)) return 'retired'
  if (path === '/login' || path.startsWith('/login/')) return 'login'
  if (path === '/dealer' || path.startsWith('/dealer/')) return 'dealer'
  if (path === '/settlements' || path.startsWith('/settlements/')) return 'settlements'
  if (path === '/service-health' || path === '/storage-settings') return 'service-health'
  if (path === '/orders' || path.startsWith('/orders/') || path === '/bookings' || path.startsWith('/bookings/')) return 'orders'
  if (path === '/members' || path.startsWith('/members/')) return 'members'
  if (path === '/platform' || path.startsWith('/platform/')) return 'platform'
  if (path === '/audit' || path.startsWith('/audit/')) return 'audit'
  if (path === '/permissions' || path.startsWith('/permissions/')) return 'permissions'
  if (path === '/users' || path.startsWith('/users/')) return 'users'
  if (path === '/settings' || path.startsWith('/settings/')) return 'settings'
  if (path === '/analytics' || path.startsWith('/analytics/')) return 'analytics'
  return 'dashboard'
}

export function nestedDeviceId(path: string): string {
  return nestedPathId(path, 'devices')
}

export function deviceReleasePath(path: string, packageId: string, model = ''): string {
  const query = new URLSearchParams({ package_id: packageId })
  if (model) query.set('model', model)
  return `${path}?${query}`
}

export function nestedOrderId(path: string): string {
  const parts = path.split('/').filter(Boolean)
  if (parts[0] !== 'orders' && parts[0] !== 'bookings') return ''
  return decodePathPart(parts[1])
}

function nestedPathId(path: string, root: string): string {
  const parts = path.split('/').filter(Boolean)
  if (parts[0] !== root) return ''
  return decodePathPart(parts[1])
}

function decodePathPart(value: string | undefined): string {
  if (!value) return ''
  try {
    return decodeURIComponent(value)
  } catch {
    return ''
  }
}


export function internalNavigationPath(href: string, currentHref: string): string | null {
  const current = new URL(currentHref)
  const destination = new URL(href, current)
  if (destination.origin !== current.origin || !['http:', 'https:'].includes(destination.protocol)) return null
  if (destination.pathname === current.pathname && destination.search === current.search && destination.hash) return null
  if (destination.pathname !== '/' && routeForPath(destination.pathname) === 'dashboard') return null
  return `${destination.pathname}${destination.search}${destination.hash}`
}
