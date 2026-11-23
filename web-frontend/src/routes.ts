export type AppRoute =
  | 'login' | 'dashboard' | 'dealer' | 'analytics' | 'settlements' | 'orders' | 'configuration' | 'payment-settings'
  | 'service' | 'supplies' | 'operations' | 'devices' | 'locations' | 'device-lifecycle' | 'device-data' | 'device-maintenance'
  | 'service-health' | 'software-packages' | 'device-models' | 'members' | 'platform' | 'audit' | 'events' | 'field-bindings' | 'permissions' | 'alert-rules'
  | 'customer-print-settings' | 'users' | 'settings' | 'mqtt-activity'

export function routeForPath(path: string): AppRoute {
  path = path.split(/[?#]/, 1)[0] || '/'
  if (path === '/login' || path.startsWith('/login/')) return 'login'
  if (path === '/dealer' || path.startsWith('/dealer/')) return 'dealer'
  if (path === '/settlements' || path.startsWith('/settlements/')) return 'settlements'
  if (path === '/service-health' || path === '/mqtt-settings' || path === '/storage-settings' || path === '/acl-settings') return 'service-health'
  if (path === '/software-packages' || path === '/device-management/packages') return 'software-packages'
  if (path === '/payment-settings' || path.startsWith('/payment-settings/')) return 'payment-settings'
  if (path === '/device-management/pricing' || path === '/configuration' || path.startsWith('/configuration/')) return 'configuration'
  if (path === '/service' || path.startsWith('/service/')) return 'service'
  if (path === '/supplies' || path.startsWith('/supplies/')) return 'supplies'
  if (path === '/operations' || path.startsWith('/operations/')) return 'operations'
  if (path === '/device-models') return 'device-models'
  if (path === '/devices' || path.startsWith('/devices/')) {
    if (/^\/devices\/[^/]+\/maintenance\/?$/.test(path)) return 'device-maintenance'
    if (path.includes('/print-settings')) return 'customer-print-settings'
    if (path.includes('/lifecycle')) return 'device-lifecycle'
    if (path.includes('/data')) return 'device-data'
    if (path.includes('/supplies')) return 'supplies'
    return 'devices'
  }
  if (path === '/locations' || path.startsWith('/locations/')) return 'locations'
  if (path === '/mqtt/activity' || path.startsWith('/mqtt/activity/')) return 'mqtt-activity'
  if (path === '/orders' || path.startsWith('/orders/') || path === '/bookings' || path.startsWith('/bookings/')) return 'orders'
  if (path === '/members' || path.startsWith('/members/')) return 'members'
  if (path === '/platform' || path.startsWith('/platform/')) return 'platform'
  if (path === '/audit' || path.startsWith('/audit/')) return 'audit'
  if (path === '/field-bindings' || path.startsWith('/field-bindings/')) return 'field-bindings'
  if (path === '/alert-rules' || path.startsWith('/alert-rules/')) return 'alert-rules'
  if (path === '/permissions' || path.startsWith('/permissions/')) return 'permissions'
  if (path === '/events' || path.startsWith('/events/')) return 'events'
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
