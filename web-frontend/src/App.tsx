import { ActionButton } from './ActionButton'
import { lazy, Suspense, useEffect, useMemo, useReducer, useState, type MouseEvent } from 'react'
import { LoginPage } from './LoginPage'
import { browserRealtimeUrl, initialRealtimeState, normalizeRealtimeEvent, reduceRealtime, type RealtimeState } from './realtime'
import { deviceReleasePath, internalNavigationPath, nestedDeviceId, nestedOrderId, routeForPath } from './routes'
import { normalizeStationsResponse, stationActivityRecords, stationStatus, type Station } from './stations'
import { homePathForRole, legacyNavigation, legacyNavigationGroups, pathAllowedForRole, showsDeviceOverviewForRole } from './legacyRoutes'
import { legacyCapability } from './legacyCapabilities'
import { operatorTerminology } from './terminology'
import { userRole, usernameFromStoredIdentifier } from './users'
import { AlertBar, isAlertBarEvent } from './AlertBar'
import { AdminPageHeader } from './AdminPageHeader'
import { StatusDock } from './StatusDock'
import { WorkspaceTabPanel, WorkspaceTabs } from './WorkspaceTabs'
import { DeviceWorkspaceNavigation, isDeviceWorkspaceRoute } from './DeviceWorkspaceNavigation'
import { Pagination } from './PaginationControl'
import { collectAllPages, paginatedPath, paginationMeta } from './pagination'
import { operatorPath } from './operators'
import { OperatorScopeProvider } from './OperatorScopeContext'
import { SidebarAccountPanel } from './SidebarAccountPanel'
import { browserLoginError, createBrowserApiClient, isUnauthorizedSessionError, loadBrowserSession, returnToFromLoginSearch, sessionBootstrapError } from './session'
import './styles.css'

const ServiceHealthPage = lazy(() => import('./ServiceHealthPage').then(module => ({ default: module.ServiceHealthPage })))
const DeviceModelsPage = lazy(() => import('./DeviceModelsPage').then(module => ({ default: module.DeviceModelsPage })))
const ReleasePackagesPage = lazy(() => import('./ReleasePackagesPage').then(module => ({ default: module.ReleasePackagesPage })))
const AnalyticsPage = lazy(() => import('./AnalyticsPage').then(module => ({ default: module.AnalyticsPage })))
const DealerOverviewPage = lazy(() => import('./DealerOverviewPage').then(module => ({ default: module.DealerOverviewPage })))
const OrdersPage = lazy(() => import('./OrdersPage').then(module => ({ default: module.OrdersPage })))
const OperationsPage = lazy(() => import('./OperationsPage').then(module => ({ default: module.OperationsPage })))
const ServicePage = lazy(() => import('./ServicePage').then(module => ({ default: module.ServicePage })))
const SuppliesPage = lazy(() => import('./SuppliesPage').then(module => ({ default: module.SuppliesPage })))
const DevicesPage = lazy(() => import('./DevicesPage').then(module => ({ default: module.DevicesPage })))
const DeviceDetailPage = lazy(() => import('./DeviceDetailPage').then(module => ({ default: module.DeviceDetailPage })))
const DeviceDataPage = lazy(() => import('./DeviceDataPage').then(module => ({ default: module.DeviceDataPage })))
const DeviceLifecyclePage = lazy(() => import('./DeviceLifecyclePage').then(module => ({ default: module.DeviceLifecyclePage })))
const MQTTActivityPage = lazy(() => import('./MQTTActivityPage').then(module => ({ default: module.MQTTActivityPage })))
const AuditPage = lazy(() => import('./AuditPage').then(module => ({ default: module.AuditPage })))
const PrintSettingsPage = lazy(() => import('./PrintSettingsPage').then(module => ({ default: module.PrintSettingsPage })))
const SettingsPage = lazy(() => import('./SettingsPage').then(module => ({ default: module.SettingsPage })))
const UsersPage = lazy(() => import('./UsersPage').then(module => ({ default: module.UsersPage })))
const OperatorsPage = lazy(() => import('./OperatorsPage').then(module => ({ default: module.OperatorsPage })))
const LocationsPage = lazy(() => import('./LocationsPage').then(module => ({ default: module.LocationsPage })))
const StationMap = lazy(() => import('./StationMap').then(module => ({ default: module.StationMap })))
const SettlementsPage = lazy(() => import('./SettlementsPage').then(module => ({ default: module.SettlementsPage })))
const PaymentConfigsPage = lazy(() => import('./PaymentConfigsPage').then(module => ({ default: module.PaymentConfigsPage })))
const ConfigurationPage = lazy(() => import('./ConfigurationPage').then(module => ({ default: module.ConfigurationPage })))
const FieldWechatBindingsPage = lazy(() => import('./FieldWechatBindingsPage').then(module => ({ default: module.FieldWechatBindingsPage })))
const AlertRulesPage = lazy(() => import('./AlertRulesPage').then(module => ({ default: module.AlertRulesPage })))
const PermissionsPage = lazy(() => import('./PermissionsPage').then(module => ({ default: module.PermissionsPage })))

const apiBaseUrl = import.meta.env.VITE_API_BASE_URL || window.location.origin
const wsBaseUrl = import.meta.env.VITE_WS_BASE_URL || apiBaseUrl.replace(/^http/, 'ws')
const redirectedLoginError = browserLoginError(window.location.search)
const analyticsRoles = new Set(['admin', 'accountant'])
const stationRoles = new Set(['admin'])

function recentSaleAmount(station: Station): string {
  const totals = station.recentSales ?? []
  if (totals.length === 0) return '—'
  return totals.map(total => new Intl.NumberFormat('zh-CN', { style: 'currency', currency: total.currency }).format(total.amount)).join(' + ')
}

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
  const [state, dispatch] = useReducer((current: RealtimeState, event: Parameters<typeof reduceRealtime>[1]) => reduceRealtime(current, event), initialRealtimeState)
  const [user, setUser] = useState<SessionUser | null>(null)
  const [mapStations, setMapStations] = useState<Station[] | null>(null)
  const [recentSalesStations, setRecentSalesStations] = useState<Station[] | null>(null)
  const [mapStatusPage, setMapStatusPage] = useState(1)
  const [mapStatusPageSize, setMapStatusPageSize] = useState(20)
  const [recentSalesPage, setRecentSalesPage] = useState(1)
  const [recentSalesPageSize, setRecentSalesPageSize] = useState(20)
  const [recentSalesTotal, setRecentSalesTotal] = useState(0)
  const [error, setError] = useState('')
  const [stationError, setStationError] = useState('')
  const [sessionStatus, setSessionStatus] = useState<SessionStatus>('checking')
  const [stationsLoading, setStationsLoading] = useState(false)
  const [connected, setConnected] = useState(false)
  const [notificationRefreshVersion, setNotificationRefreshVersion] = useState(0)
  const [navigationOpen, setNavigationOpen] = useState(false)
  const [overviewTab, setOverviewTab] = useState<'live' | 'business'>('live')
  const [currentPath, setCurrentPath] = useState(() => `${window.location.pathname}${window.location.search}${window.location.hash}`)
  const requestedRoute = routeForPath(currentPath)
  const activePath = user?.role && requestedRoute === 'login' ? homePathForRole(user.role) : currentPath
  const route = routeForPath(activePath)
  const client = useMemo(() => createBrowserApiClient(apiBaseUrl), [])
  const sessionOperatorId = user?.operator_id?.trim() || user?.tenant_id?.trim() || ''
  const mapActivityRecords = useMemo(() => stationActivityRecords(mapStations ?? [], state.messages), [mapStations, state.messages])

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

  useEffect(() => {
    if (!user?.id || user.role === 'super_admin') {
      setConnected(false)
      return
    }
    let socket: WebSocket | undefined
    let stopped = false
    const connect = () => {
      if (stopped) return
      socket = new WebSocket(browserRealtimeUrl(wsBaseUrl))
      socket.onopen = () => {
        setConnected(true)
        setNotificationRefreshVersion(value => value + 1)
      }
      socket.onmessage = event => {
        try {
          const normalized = normalizeRealtimeEvent(JSON.parse(event.data) as unknown)
          const operatorId = user?.operator_id ?? user?.tenant_id
          if (normalized && (user?.role === 'super_admin' || !operatorId || !normalized.operatorId || normalized.operatorId === operatorId)) {
            dispatch(normalized)
            if (normalized.type === 'operation.notification') {
              setNotificationRefreshVersion(value => value + 1)
            }
          }
        } catch {
          dispatch({ id: `client.error:${event.timeStamp}`, type: 'client.error', message: '实时消息格式无法识别', at: Date.now() })
        }
      }
      socket.onclose = () => { setConnected(false); if (!stopped) window.setTimeout(connect, 2000) }
      socket.onerror = () => socket?.close()
    }
    connect()
    return () => { stopped = true; socket?.close() }
  }, [user?.id, user?.operator_id, user?.role, user?.tenant_id])

  const loadSession = async () => {
    try {
      setError('')
      setStationError('')
      setSessionStatus('checking')
      const result = await loadBrowserSession<SessionUser>(client)
      setUser(result)
      setSessionStatus('authenticated')
      if (!stationRoles.has(result.role ?? '')) setOverviewTab('business')
    } catch (cause) {
      setUser(null)
      setMapStations(null)
      setRecentSalesStations(null)
      const unauthorized = isUnauthorizedSessionError(cause)
      setError(unauthorized && requestedRoute === 'login' ? redirectedLoginError : sessionBootstrapError(cause))
      setSessionStatus(unauthorized ? 'anonymous' : 'unavailable')
    }
  }

  useEffect(() => { void loadSession() }, [])

  useEffect(() => {
    if (!user?.role || !stationRoles.has(user.role)) {
      setMapStations(null)
      setRecentSalesStations(null)
      return
    }
    let cancelled = false
    setStationError('')
    setStationsLoading(true)
    const recentScope = '?recent_sales_minutes=30'
    Promise.all([
      collectAllPages((page, pageSize) => client.get<unknown>(paginatedPath('/api/v1/operator/stations', page, pageSize)), normalizeStationsResponse),
      client.get<unknown>(paginatedPath(`/api/v1/operator/stations${recentScope}`, recentSalesPage, recentSalesPageSize)),
    ]).then(([allMapStations, recentSalesResponse]) => {
      if (cancelled) return
      const nextRecentSales = normalizeStationsResponse(recentSalesResponse)
      setMapStations(allMapStations)
      setRecentSalesStations(nextRecentSales)
      setRecentSalesTotal(paginationMeta(recentSalesResponse, nextRecentSales.length).total)
    }).catch(() => {
      if (!cancelled) setStationError('设备列表暂不可用')
    }).finally(() => {
      if (!cancelled) setStationsLoading(false)
    })
    return () => { cancelled = true }
  }, [client, recentSalesPage, recentSalesPageSize, user?.role])

  const canReadOrders = ['user', 'admin', 'printer_store'].includes(user?.role ?? '')
  const canManageOrders = ['admin', 'printer_store'].includes(user?.role ?? '')
  const canRequestRefund = ['user', 'admin'].includes(user?.role ?? '')
  const canReviewRefund = user?.role === 'admin'
  const canReadOperations = user?.role === 'admin'
  const canManageOperations = user?.role === 'admin'
  const canReadService = user?.role === 'admin'
  const canManageService = user?.role === 'admin'
  const canReadSupplies = user?.role === 'admin'
  const canManageSupplies = user?.role === 'admin'
  const canReadUsers = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadSettings = user?.role === 'admin'
  const canReadAnalytics = ['admin', 'accountant', 'super_admin'].includes(user?.role ?? '')
  const canReadSettlements = ['admin', 'accountant'].includes(user?.role ?? '')
  const inDeviceWorkspace = isDeviceWorkspaceRoute(route)
  const currentNavigation = legacyNavigation.find(item => routeForPath(item.path) === (inDeviceWorkspace ? 'devices' : route))
  const displayUsername = usernameFromStoredIdentifier(user?.username ?? user?.email ?? '')
  const isPlatformAdmin = user?.role === 'super_admin'
  const routeQuery = new URLSearchParams(window.location.search)
  const platformOperatorId = isPlatformAdmin ? routeQuery.get('operator_id')?.trim() ?? '' : ''
  const releaseId = user?.role === 'admin' ? routeQuery.get('package_id')?.trim() ?? '' : ''
  const releaseModel = releaseId ? routeQuery.get('model')?.trim() ?? '' : ''
  const deviceListPath = releaseId ? deviceReleasePath('/devices', releaseId, releaseModel) : operatorPath('/devices', platformOperatorId)
  const analyticsDeviceId = isPlatformAdmin ? routeQuery.get('device_id')?.trim() ?? '' : ''
  const workspaceName = displayUsername || 'Frame Admin'
  const workspaceKind = 'Operator workspace'
  const devicePathId = nestedDeviceId(window.location.pathname)
  const printSettingsDeviceId = route === 'customer-print-settings' ? devicePathId : ''
  const deviceDetailId = route === 'devices' || route === 'device-maintenance' ? devicePathId : ''
  const showReceipts = activePath.endsWith('#station-operations-title')
  const machineView = route === 'device-maintenance' || showReceipts || !!releaseId
  const supplyDeviceId = route === 'supplies' ? devicePathId : ''
  const lifecycleDeviceId = route === 'device-lifecycle' ? devicePathId : ''
  const deviceDataId = route === 'device-data' ? devicePathId : ''
  const orderDetailId = route === 'orders' ? nestedOrderId(window.location.pathname) : ''
  const operationTicketId = route === 'operations' ? new URLSearchParams(window.location.search).get('ticket') ?? '' : ''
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
      <div className="section-heading"><div><p className="eyebrow">WORKSPACE</p><h2 id="unavailable-page-title">{currentNavigation?.label ?? capability?.label ?? '管理模块'}</h2></div></div>
      <p className="empty-state">此页面当前不可用，请从左侧导航选择其他功能。</p>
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
      {inDeviceWorkspace && pathAllowedForRole(activePath, user.role) && <DeviceWorkspaceNavigation role={user.role ?? ''} route={route} operatorId={platformOperatorId} />}
      <Suspense fallback={<div className="page-panel route-skeleton skeleton" role="status">正在加载页面…</div>}>

      {route === 'orders' && <OrdersPage client={client} canRead={canReadOrders} canManage={canManageOrders} canRequestRefund={canRequestRefund} canReviewRefund={canReviewRefund} currentUserId={user?.id ?? ''} orderId={orderDetailId || undefined} onOpen={id => navigate(`/bookings/${encodeURIComponent(id)}`)} onBack={() => navigate('/bookings')} />}

      {route === 'operations' && <OperationsPage client={client} canRead={canReadOperations} canManage={canManageOperations} isPlatformAdmin={user?.role === 'super_admin'} initialTicketId={operationTicketId} />}

      {route === 'service' && <ServicePage client={client} canRead={canReadService} canManage={canManageService} isPlatformAdmin={user?.role === 'super_admin'} onOpenTicket={(ticketId, operatorId) => navigate(`/operations?ticket=${encodeURIComponent(ticketId)}${operatorId ? `&operator_id=${encodeURIComponent(operatorId)}` : ''}`)} />}

      {route === 'supplies' && <SuppliesPage client={client} canRead={canReadSupplies} canManage={canManageSupplies} isPlatformAdmin={user?.role === 'super_admin'} deviceId={supplyDeviceId || undefined} />}

      {route === 'settlements' && <SettlementsPage client={client} canRead={canReadSettlements} isPlatformAdmin={user?.role === 'super_admin'} />}

      {['users', 'members'].includes(route) && <UsersPage client={client} canRead={canReadUsers} canManage={canReadUsers} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'platform' && <OperatorsPage client={client} canManage={user?.role === 'super_admin'} />}

      {route === 'locations' && <LocationsPage client={client} canRead={stationRoles.has(user?.role ?? '')} canManage={stationRoles.has(user?.role ?? '')} isPlatformAdmin={user?.role === 'super_admin'} events={state.messages} />}

      {route === 'settings' && <SettingsPage client={client} canRead={canReadSettings} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'payment-settings' && <PaymentConfigsPage client={client} canManage={canReadSettings} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'configuration' && <ConfigurationPage client={client} canManage={canReadSettings} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'analytics' && <AnalyticsPage client={client} canRead={canReadAnalytics} isPlatformAdmin={isPlatformAdmin} operatorId={platformOperatorId} deviceId={analyticsDeviceId} onNavigate={navigate} />}

      {(route === 'devices' || route === 'device-maintenance') && (deviceDetailId
        ? <DeviceDetailPage key={deviceDetailId + ':' + platformOperatorId + ':' + releaseId} client={client} deviceId={deviceDetailId} releaseId={releaseId}
          showReceipts={showReceipts} machineView={machineView}
          platformOperatorId={platformOperatorId} isPlatformAdmin={isPlatformAdmin}
          liveUpdate={connected ? state.messages.find(message => message.deviceId === deviceDetailId)?.id ?? 'connected' : ''}
          canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate(deviceListPath)} />
        : <DevicesPage key={releaseId + ':' + releaseModel} client={client} canManage={stationRoles.has(user?.role ?? '')} isPlatformAdmin={isPlatformAdmin}
          releaseId={releaseId} releaseModel={releaseModel}
          platformOperatorId={platformOperatorId} onSelectOperator={id => navigate(operatorPath('/devices', id))} />)}

      {route === 'device-data' && <DeviceDataPage key={deviceDataId + ':' + platformOperatorId}
        client={client} deviceId={deviceDataId} platformOperatorId={platformOperatorId}
        onBack={() => navigate(operatorPath(`/devices/${encodeURIComponent(deviceDataId)}`, platformOperatorId))} />}

      {route === 'device-lifecycle' && <DeviceLifecyclePage client={client} deviceId={lifecycleDeviceId} canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate(`/devices/${encodeURIComponent(lifecycleDeviceId)}`)} />}

      {route === 'mqtt-activity' && <MQTTActivityPage client={client} canRead={user?.role === 'admin'} />}

      {route === 'events' && <MQTTActivityPage client={client} canRead={user?.role === 'admin'} title="事件分析" analysis />}

      {route === 'audit' && <AuditPage client={client} canRead={user?.role === 'super_admin'} />}

      {route === 'field-bindings' && <FieldWechatBindingsPage client={client} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'alert-rules' && (isPlatformAdmin ? <AlertRulesPage client={client} /> : accessDenied)}
      {route === 'device-models' && (isPlatformAdmin ? <DeviceModelsPage client={client} /> : accessDenied)}
      {route === 'software-packages' && (canReadSettings || isPlatformAdmin ? <ReleasePackagesPage client={client} isPlatformAdmin={isPlatformAdmin} /> : accessDenied)}
      {route === 'service-health' && (isPlatformAdmin ? <ServiceHealthPage client={client} /> : accessDenied)}
      {route === 'permissions' && <PermissionsPage key={sessionOperatorId} client={client} isPlatformAdmin={false} />}

      {route === 'customer-print-settings' && <PrintSettingsPage client={client} deviceId={printSettingsDeviceId} canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate(`/devices/${encodeURIComponent(printSettingsDeviceId)}`)} />}

      {['dashboard', 'dealer'].includes(route) && <>
      <WorkspaceTabs id="overview-workspace" label="概览工作区" tabs={[{ id: 'live', label: '实时地图' }, { id: 'business', label: '经营分析' }]} active={overviewTab} onChange={setOverviewTab} />
      <WorkspaceTabPanel id="overview-workspace" tab="live" label="实时地图" active={overviewTab === 'live'}>
      {mapStations && <section className="stations-panel overview-map-panel" aria-labelledby="overview-map-title"><div className="section-heading"><div><p className="eyebrow">LIVE FLEET MAP</p><h2 id="overview-map-title">位置地图</h2><p>地图展示全部设备，标记颜色优先采用每台设备由 MQTT 上报的最新状态。</p></div><span>{mapStations.length} 台</span></div>{mapStations.length === 0 ? <p className="empty-state">当前范围还没有设备。</p> : <><StationMap stations={mapStations} events={state.messages} canManage={false} onAddAt={() => undefined} onSelect={station => navigate(`/devices/${encodeURIComponent(station.id)}`)} /><section className="map-message-panel" aria-labelledby="latest-map-messages-title"><div className="section-heading compact-heading"><div><h3 id="latest-map-messages-title">最新消息记录</h3><p>每台设备显示最新一条 MQTT 状态，按上报时间排序。</p></div><span>{mapActivityRecords.length} 条</span></div><ul className="map-device-status-list">{mapActivityRecords.slice((mapStatusPage - 1) * mapStatusPageSize, mapStatusPage * mapStatusPageSize).map(record => <li key={record.id}><span className={`status-badge ${record.status.tone}`}>{record.status.label}</span><span><strong>{record.stationName}</strong><small>{record.location} · {record.observedAt ? new Date(record.observedAt).toLocaleString() : '暂无上报'}</small></span><span className="mqtt-status-message">{record.message}</span></li>)}</ul><Pagination label="最新 MQTT 消息分页" page={mapStatusPage} pageSize={mapStatusPageSize} total={mapActivityRecords.length} loading={stationsLoading} onPageChange={setMapStatusPage} onPageSizeChange={value => { setMapStatusPage(1); setMapStatusPageSize(value) }} /></section></>}</section>}

      {showsDeviceOverviewForRole(user?.role) && <section className="stations-panel" aria-labelledby="stations-title" aria-busy={stationsLoading}>
        <div className="section-heading"><div><p className="eyebrow">RECENT SALES</p><h2 id="stations-title">最近交易的机器</h2><p>仅显示最近 30 分钟内产生成功交易的机器及其成交金额、打印张数。</p></div><span>{recentSalesStations ? `${recentSalesTotal} 台` : '仅管理员'}</span></div>
        {stationError && <p className="inline-error" role="status">{stationError}</p>}
        {stationsLoading ? <div className="station-grid" aria-label="正在加载设备列表">{Array.from({ length: 3 }, (_, index) => <div className="station-card skeleton" key={index} />)}</div>
          : recentSalesStations === null ? <p className="empty-state">当前角色没有设备查看权限。</p>
            : recentSalesStations.length === 0 ? <p className="empty-state">最近 30 分钟没有成功销售的设备。</p>
              : <><div className="station-grid">{recentSalesStations.map(station => { const status = stationStatus(station); const sales = station.recentSales ?? []; const printCopies = sales.reduce((total, item) => total + item.printCopies, 0); const orderCount = sales.reduce((total, item) => total + item.orderCount, 0); return <article className="station-card recent-sale-card" key={station.id}><div className="station-heading"><div><h3>{station.name}</h3><span className="station-id">{station.location || '未设置位置'}</span></div><span className={`status-badge ${status.tone}`}><span className="status-dot" aria-hidden="true" />{status.label}</span></div><dl><div><dt>成交金额</dt><dd className="recent-sale-value">{recentSaleAmount(station)}</dd></div><div><dt>打印张数</dt><dd>{printCopies} 张</dd></div><div><dt>成功交易</dt><dd>{orderCount} 笔</dd></div></dl><div className="station-actions"><a className="secondary-button" href={`/devices/${encodeURIComponent(station.id)}`} onClick={event => { event.preventDefault(); navigate(`/devices/${encodeURIComponent(station.id)}`) }}>查看设备</a></div></article> })}</div><Pagination label="最近交易设备分页" page={recentSalesPage} pageSize={recentSalesPageSize} total={recentSalesTotal} loading={stationsLoading} onPageChange={setRecentSalesPage} onPageSizeChange={value => { setRecentSalesPage(1); setRecentSalesPageSize(value) }} /></>}
      </section>}
      </WorkspaceTabPanel>
      <WorkspaceTabPanel id="overview-workspace" tab="business" label="经营分析" active={overviewTab === 'business'}>
        <DealerOverviewPage client={client} canRead={analyticsRoles.has(user?.role ?? '')} isPlatformAdmin={user?.role === 'super_admin'} />
      </WorkspaceTabPanel>
      </>}

      {!['service-health', 'software-packages', 'device-models', 'login', 'dashboard', 'dealer', 'orders', 'users', 'members', 'platform', 'locations', 'settings', 'configuration', 'payment-settings', 'analytics', 'operations', 'service', 'supplies', 'devices', 'device-maintenance', 'device-lifecycle', 'device-data', 'mqtt-activity', 'events', 'audit', 'field-bindings', 'permissions', 'alert-rules', 'settlements', 'customer-print-settings'].includes(route) && renderUnmigratedPage()}
      </Suspense>

        </main>
        {user && <StatusDock connected={connected} messages={state.messages}><AlertBar key={user.id} client={client}
          canRead={canReadOperations || isPlatformAdmin} isPlatformAdmin={isPlatformAdmin} refreshVersion={notificationRefreshVersion}
          eventKey={state.messages.filter(message => message.type === 'device.runtime' && isAlertBarEvent(message.eventType)).at(-1)?.id}
          onNavigate={navigate} /></StatusDock>}
      </div>
    </div>
  </OperatorScopeProvider>
}
