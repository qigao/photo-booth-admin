import { ActionButton } from './ActionButton'
import { lazy, Suspense, useEffect, useMemo, useState, type MouseEvent } from 'react'
import { LoginPage } from './LoginPage'
import { internalNavigationPath, nestedOrderId, routeForPath } from './routes'
import { homePathForRole, legacyNavigation, legacyNavigationGroups, pathAllowedForRole } from './legacyRoutes'
import { legacyCapability } from './legacyCapabilities'
import { operatorTerminology } from './terminology'
import { userRole, usernameFromStoredIdentifier } from './users'
import { AdminPageHeader } from './AdminPageHeader'
import { OperatorScopeProvider } from './OperatorScopeContext'
import { SidebarAccountPanel } from './SidebarAccountPanel'
import { browserLoginError, createBrowserApiClient, isUnauthorizedSessionError, loadBrowserSession, returnToFromLoginSearch, sessionBootstrapError } from './session'
import './styles.css'

const ServiceHealthPage = lazy(() => import('./ServiceHealthPage').then(module => ({ default: module.ServiceHealthPage })))
const AnalyticsPage = lazy(() => import('./AnalyticsPage').then(module => ({ default: module.AnalyticsPage })))
const DealerOverviewPage = lazy(() => import('./DealerOverviewPage').then(module => ({ default: module.DealerOverviewPage })))
const OrdersPage = lazy(() => import('./OrdersPage').then(module => ({ default: module.OrdersPage })))
const AuditPage = lazy(() => import('./AuditPage').then(module => ({ default: module.AuditPage })))
const SettingsPage = lazy(() => import('./SettingsPage').then(module => ({ default: module.SettingsPage })))
const UsersPage = lazy(() => import('./UsersPage').then(module => ({ default: module.UsersPage })))
const OperatorsPage = lazy(() => import('./OperatorsPage').then(module => ({ default: module.OperatorsPage })))
const SettlementsPage = lazy(() => import('./SettlementsPage').then(module => ({ default: module.SettlementsPage })))
const PermissionsPage = lazy(() => import('./PermissionsPage').then(module => ({ default: module.PermissionsPage })))

const apiBaseUrl = import.meta.env.VITE_API_BASE_URL || window.location.origin
const redirectedLoginError = browserLoginError(window.location.search)
const analyticsRoles = new Set(['admin', 'accountant'])

type SessionUser = {
  id?: string
  username?: string
  email?: string
  role?: string
  operator_id?: string
  tenant_id?: string
}

type SessionStatus = 'checking' | 'authenticated' | 'anonymous' | 'unavailable'

function SessionGate({ unavailable = false, onRetry }: { unavailable?: boolean; onRetry?: () => void }) {
  return <main className="session-gate" aria-busy={!unavailable}>
    <div className="session-gate-content">
      <div className="session-gate-brand"><span className="brand-icon" aria-hidden="true">◉</span>frame<span className="brand-dot">.</span></div>
      {unavailable
        ? <><h1>后台暂时无法连接</h1><ActionButton className="primary-button" type="button" onClick={onRetry}>重试</ActionButton></>
        : <p role="status">正在恢复工作区…</p>}
    </div>
  </main>
}

export function App() {
  const [user, setUser] = useState<SessionUser | null>(null)
  const [error, setError] = useState('')
  const [sessionStatus, setSessionStatus] = useState<SessionStatus>('checking')
  const [navigationOpen, setNavigationOpen] = useState(false)
  const [currentPath, setCurrentPath] = useState(() => `${window.location.pathname}${window.location.search}${window.location.hash}`)
  const requestedRoute = routeForPath(currentPath)
  const activePath = user?.role && requestedRoute === 'login' ? homePathForRole(user.role) : currentPath
  const route = routeForPath(activePath)
  const client = useMemo(() => createBrowserApiClient(apiBaseUrl), [])
  const sessionOperatorId = user?.operator_id?.trim() || user?.tenant_id?.trim() || ''

  useEffect(() => {
    const handlePopState = () => {
      const requestedPath = `${window.location.pathname}${window.location.search}${window.location.hash}`
      const destination = user?.role && !pathAllowedForRole(requestedPath, user.role) ? homePathForRole(user.role) : requestedPath
      if (destination !== requestedPath) window.history.replaceState({}, '', destination)
      setCurrentPath(destination)
    }
    window.addEventListener('popstate', handlePopState)
    return () => window.removeEventListener('popstate', handlePopState)
  }, [user?.role])

  const navigate = (path: string) => {
    const destination = user?.role && !pathAllowedForRole(path, user.role) ? homePathForRole(user.role) : path
    window.history.pushState({}, '', destination)
    setCurrentPath(destination)
    setNavigationOpen(false)
  }

  const handleInternalLink = (event: MouseEvent<HTMLDivElement>) => {
    if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    if (!(event.target instanceof Element)) return
    const anchor = event.target.closest('a[href]')
    if (!(anchor instanceof HTMLAnchorElement) || anchor.hasAttribute('download') || (anchor.target && anchor.target !== '_self')) return
    const path = internalNavigationPath(anchor.href, window.location.href)
    if (path === null) return
    event.preventDefault()
    navigate(path)
  }


  const loadSession = async () => {
    try {
      setError('')
      setSessionStatus('checking')
      const result = await loadBrowserSession<SessionUser>(client)
      setUser(result)
      setSessionStatus('authenticated')
    } catch (cause) {
      setUser(null)
      const unauthorized = isUnauthorizedSessionError(cause)
      setError(unauthorized && requestedRoute === 'login' ? redirectedLoginError : sessionBootstrapError(cause))
      setSessionStatus(unauthorized ? 'anonymous' : 'unavailable')
    }
  }

  useEffect(() => { void loadSession() }, [])


  const canReadOrders = ['user', 'admin', 'printer_store'].includes(user?.role ?? '')
  const canReadUsers = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadSettings = user?.role === 'admin'
  const canReadAnalytics = ['admin', 'accountant', 'super_admin'].includes(user?.role ?? '')
  const canReadSettlements = ['admin', 'accountant'].includes(user?.role ?? '')
  const currentNavigation = legacyNavigation.find(item => routeForPath(item.path) === route)
  const displayUsername = usernameFromStoredIdentifier(user?.username ?? user?.email ?? '')
  const isPlatformAdmin = user?.role === 'super_admin'
  const routeQuery = new URLSearchParams(window.location.search)
  const platformOperatorId = isPlatformAdmin ? routeQuery.get('operator_id')?.trim() ?? '' : ''
  const analyticsDeviceId = isPlatformAdmin ? routeQuery.get('device_id')?.trim() ?? '' : ''
  const workspaceName = displayUsername || 'Frame Admin'
  const workspaceKind = 'Operator workspace'
  const orderDetailId = route === 'orders' ? nestedOrderId(window.location.pathname) : ''
  const pageTitle = currentNavigation?.label ?? legacyCapability(route)?.label ?? '管理后台'
  if (sessionStatus === 'checking') return <SessionGate />
  if (sessionStatus === 'unavailable') return <SessionGate unavailable onRetry={() => void loadSession()} />
  if (!user) {
    return <LoginPage
      apiBaseUrl={apiBaseUrl}
      operatorLabel={operatorTerminology.identifierLabel}
      returnTo={requestedRoute === 'login' ? returnToFromLoginSearch(window.location.search) : currentPath}
      error={error}
      checking={false}
    />
  }
  const renderUnmigratedPage = () => {
    const capability = legacyCapability(currentNavigation?.capability ?? route)
    return <section className="page-panel" aria-labelledby="unavailable-page-title">
      <div className="section-heading"><div><h2 id="unavailable-page-title">{currentNavigation?.label ?? capability?.label ?? '管理模块'}</h2></div></div>
      <p className="empty-state">设备与运维功能已从业务后台移出。</p>
    </section>
  }
  const accessDenied = <section className="page-panel"><p className="empty-state">当前角色没有访问权限。</p></section>

  return <OperatorScopeProvider operatorId={sessionOperatorId}>
    <a className="skip-link" href="#main-content">跳到主要内容</a>
    <div className="admin-frame" onClick={handleInternalLink}>
      <aside className={`sidebar${navigationOpen ? ' nav-open' : ''}`} aria-label="管理后台导航">
        <a className="brand" href="/" onClick={event => { event.preventDefault(); navigate('/') }}><span className="brand-icon" aria-hidden="true"><svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" strokeWidth="1.8"><circle cx="12" cy="12" r="7" /><circle cx="12" cy="12" r="2.5" /><path d="M12 2v3M22 12h-3M12 22v-3M2 12h3" /></svg></span>frame<span className="brand-dot">.</span></a>
        {!isPlatformAdmin && <ActionButton className="workspace-switcher" type="button" onClick={() => navigate('/')} aria-label={`${workspaceName}，返回概览`}><span className="workspace-icon">F</span><span><strong>{workspaceName}</strong><small>{workspaceKind}</small></span><span className="workspace-tag">概览</span></ActionButton>}
        <nav id="admin-navigation" className="side-nav" aria-label="主导航">
          {legacyNavigationGroups(user?.role).map(group => <div className="nav-group" key={group.group}><span className="nav-group-label">{group.group}</span>{group.items.map(item => { const active = item === currentNavigation; return <a href={item.path} className={active ? 'active' : ''} aria-current={active ? 'page' : undefined} key={item.key}>{item.label}</a> })}</div>)}
        </nav>
        <SidebarAccountPanel apiBaseUrl={apiBaseUrl} displayUsername={displayUsername} roleLabel={user?.role ? userRole({ role: user.role }) : '访客'} />
      </aside>
      <div className="content-frame">
        <main id="main-content" className="app-shell">
      {error && <div className="notice" role="alert">{error}</div>}
      <AdminPageHeader title={pageTitle} titleHidden={!['dashboard', 'dealer'].includes(route)} menuOpen={navigationOpen} onToggleMenu={() => setNavigationOpen(open => !open)} />
      <Suspense fallback={<div className="page-panel route-skeleton skeleton" role="status">正在加载页面…</div>}>

      {route === 'orders' && <OrdersPage client={client} canRead={canReadOrders} orderId={orderDetailId || undefined} onOpen={id => navigate(`/bookings/${encodeURIComponent(id)}`)} onBack={() => navigate('/bookings')} />}




      {route === 'settlements' && <SettlementsPage client={client} canRead={canReadSettlements} isPlatformAdmin={user?.role === 'super_admin'} />}

      {['users', 'members'].includes(route) && <UsersPage client={client} canRead={canReadUsers} canManage={canReadUsers} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'platform' && <OperatorsPage client={client} canManage={user?.role === 'super_admin'} />}


      {route === 'settings' && <SettingsPage client={client} canRead={canReadSettings} isPlatformAdmin={user?.role === 'super_admin'} />}



      {route === 'analytics' && <AnalyticsPage client={client} canRead={canReadAnalytics} isPlatformAdmin={isPlatformAdmin} operatorId={platformOperatorId} deviceId={analyticsDeviceId} onNavigate={navigate} />}






      {route === 'audit' && <AuditPage client={client} canRead={user?.role === 'super_admin'} />}


      {route === 'service-health' && (isPlatformAdmin ? <ServiceHealthPage client={client} /> : accessDenied)}
      {route === 'permissions' && <PermissionsPage key={sessionOperatorId} client={client} isPlatformAdmin={false} />}

      {['dashboard', 'dealer'].includes(route) && <DealerOverviewPage client={client} canRead={analyticsRoles.has(user.role ?? '')} isPlatformAdmin={isPlatformAdmin} />}

      {route === 'retired' && renderUnmigratedPage()}
      </Suspense>

        </main>
      </div>
    </div>
  </OperatorScopeProvider>
}
