export type AppRoute = 'dashboard' | 'images' | 'orders' | 'users' | 'settings' | 'analytics'

export function routeForPath(path: string): AppRoute {
  if (path === '/images' || path.startsWith('/images/')) return 'images'
  if (path === '/orders' || path.startsWith('/orders/')) return 'orders'
  if (path === '/users' || path.startsWith('/users/')) return 'users'
  if (path === '/settings' || path.startsWith('/settings/')) return 'settings'
  if (path === '/analytics' || path.startsWith('/analytics/')) return 'analytics'
  return 'dashboard'
}
