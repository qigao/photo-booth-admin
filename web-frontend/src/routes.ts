export type AppRoute = 'dashboard' | 'images' | 'orders' | 'users'

export function routeForPath(path: string): AppRoute {
  if (path === '/images' || path.startsWith('/images/')) return 'images'
  if (path === '/orders' || path.startsWith('/orders/')) return 'orders'
  if (path === '/users' || path.startsWith('/users/')) return 'users'
  return 'dashboard'
}
