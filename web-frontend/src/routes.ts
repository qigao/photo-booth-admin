export type AppRoute = 'dashboard' | 'images' | 'orders'

export function routeForPath(path: string): AppRoute {
  if (path === '/images' || path.startsWith('/images/')) return 'images'
  if (path === '/orders' || path.startsWith('/orders/')) return 'orders'
  return 'dashboard'
}
