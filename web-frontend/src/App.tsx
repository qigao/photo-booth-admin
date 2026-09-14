import { useEffect, useMemo, useReducer, useState } from 'react'
import { BrowserLogoutForm } from './BrowserAuthForms'
import { LoginPage } from './LoginPage'
import { AnalyticsPage } from './AnalyticsPage'
import { DealerOverviewPage } from './DealerOverviewPage'
import { GalleryPage } from './GalleryPage'
import { OrdersPage } from './OrdersPage'
import { createOrderScopeQuery, type OrderListScope } from './orders'
import { OperationsPage } from './OperationsPage'
import { ServicePage } from './ServicePage'
import { PhotoDeliveryPage } from './PhotoDeliveryPage'
import { SuppliesPage } from './SuppliesPage'
import { DevicesPage } from './DevicesPage'
import { DeviceDetailPage } from './DeviceDetailPage'
import { DeviceDataPage } from './DeviceDataPage'
import { DeviceLifecyclePage } from './DeviceLifecyclePage'
import { MQTTActivityPage } from './MQTTActivityPage'
import { AuditPage } from './AuditPage'
import { PrintSettingsPage } from './PrintSettingsPage'
import { browserRealtimeUrl, initialRealtimeState, normalizeRealtimeEvent, reduceRealtime, type RealtimeState } from './realtime'
import { nestedDeviceId, nestedOrderId, routeForPath, type AppRoute } from './routes'
import { SettingsPage } from './SettingsPage'
import { createStationCommand, normalizeStationsResponse, stationStatus, type Station } from './stations'
import { homePathForRole, legacyNavigation, legacyNavigationGroups, pathAllowedForRole, showsDeviceOverviewForRole } from './legacyRoutes'
import { legacyCapability } from './legacyCapabilities'
import { operatorTerminology } from './terminology'
import { UsersPage } from './UsersPage'
import { usernameFromStoredIdentifier } from './users'
import { OperatorsPage } from './OperatorsPage'
import { LocationsPage, StationMap } from './LocationsPage'
import { SettlementsPage } from './SettlementsPage'
import { ConfigurationPage } from './ConfigurationPage'
import { AlertBar } from './AlertBar'
import { AdminPageHeader } from './AdminPageHeader'
import { browserLoginError, createBrowserApiClient, loginPathFor, loadBrowserSession, returnToFromLoginSearch, sessionBootstrapError } from './session'
import './styles.css'

const apiBaseUrl = import.meta.env.VITE_API_BASE_URL || window.location.origin
const wsBaseUrl = import.meta.env.VITE_WS_BASE_URL || apiBaseUrl.replace(/^http/, 'ws')
const redirectedLoginError = browserLoginError(window.location.search)
const analyticsRoles = new Set(['admin', 'accountant', 'super_admin'])
const stationRoles = new Set(['admin', 'super_admin'])

type SessionUser = {
  id?: string
  username?: string
  email?: string
  role?: string
  operator_id?: string
  tenant_id?: string
}

export function App() {
  const [state, dispatch] = useReducer((current: RealtimeState, event: Parameters<typeof reduceRealtime>[1]) => reduceRealtime(current, event), initialRealtimeState)
  const [user, setUser] = useState<SessionUser | null>(null)
  const [stations, setStations] = useState<Station[] | null>(null)
  const [error, setError] = useState('')
  const [stationError, setStationError] = useState('')
  const [loading, setLoading] = useState(true)
  const [connected, setConnected] = useState(false)
  const [navigationOpen, setNavigationOpen] = useState(false)
  const [route, setRoute] = useState<AppRoute>(() => routeForPath(window.location.pathname))
  const client = useMemo(() => createBrowserApiClient(apiBaseUrl), [])

  useEffect(() => {
    const handlePopState = () => {
      const requestedPath = `${window.location.pathname}${window.location.search}${window.location.hash}`
      const destination = user?.role && !pathAllowedForRole(requestedPath, user.role) ? homePathForRole(user.role) : requestedPath
      if (destination !== requestedPath) window.history.replaceState({}, '', destination)
      setRoute(routeForPath(destination))
    }
    window.addEventListener('popstate', handlePopState)
    return () => window.removeEventListener('popstate', handlePopState)
  }, [user?.role])

  const navigate = (path: string) => {
    const destination = user?.role && !pathAllowedForRole(path, user.role) ? homePathForRole(user.role) : path
    window.history.pushState({}, '', destination)
    setRoute(routeForPath(destination))
    setNavigationOpen(false)
  }

  useEffect(() => {
    if (!user?.id) {
      setConnected(false)
      return
    }
    let socket: WebSocket | undefined
    let stopped = false
    const connect = () => {
      if (stopped) return
      socket = new WebSocket(browserRealtimeUrl(wsBaseUrl))
      socket.onopen = () => setConnected(true)
      socket.onmessage = event => {
        try {
          const normalized = normalizeRealtimeEvent(JSON.parse(event.data) as unknown)
          const operatorId = user?.operator_id ?? user?.tenant_id
          if (normalized && (!operatorId || !normalized.operatorId || normalized.operatorId === operatorId)) dispatch(normalized)
        } catch { setError('实时消息格式无法识别') }
      }
      socket.onclose = () => { setConnected(false); if (!stopped) window.setTimeout(connect, 2000) }
      socket.onerror = () => socket?.close()
    }
    connect()
    return () => { stopped = true; socket?.close() }
  }, [user?.id, user?.operator_id, user?.tenant_id])

  const loadSession = async () => {
    try {
      setError('')
      setStationError('')
      setLoading(true)
      const result = await loadBrowserSession<SessionUser>(client)
      setUser(result)
      const requestedPath = route === 'login'
        ? returnToFromLoginSearch(window.location.search)
        : `${window.location.pathname}${window.location.search}${window.location.hash}`
      const requestedUrl = new URL(requestedPath, window.location.origin)
      const destination = pathAllowedForRole(requestedUrl.pathname, result.role)
        ? `${requestedUrl.pathname}${requestedUrl.search}${requestedUrl.hash}`
        : homePathForRole(result.role)
      window.history.replaceState({}, '', destination)
      setRoute(routeForPath(new URL(destination, window.location.origin).pathname))
      if (!analyticsRoles.has(result.role ?? '')) {
        return
      }
      if (!stationRoles.has(result.role ?? '')) {
        setStations(null)
        return
      }
      try {
        const stationResponse = await client.get<unknown>('/api/v1/operator/stations')
        setStations(normalizeStationsResponse(stationResponse))
      } catch {
        setStationError('设备列表暂不可用')
      }
    } catch (cause) {
      setUser(null)
      setStations(null)
      setError(redirectedLoginError || sessionBootstrapError(cause))
      if (route !== 'login') {
        const loginPath = loginPathFor(`${window.location.pathname}${window.location.search}${window.location.hash}`)
        window.history.replaceState({}, '', loginPath)
        setRoute('login')
      }
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void loadSession() }, [])

  const sendStationCommand = async (stationId: string, commandType: string) => {
    const command = createStationCommand(commandType)
    if (!command) return
    await client.post(`/api/v1/operator/stations/${encodeURIComponent(stationId)}/command`, command)
  }

  const canReadGallery = ['user', 'admin', 'super_admin'].includes(user?.role ?? '')
  const canReadOrders = ['user', 'admin', 'super_admin', 'printer_store'].includes(user?.role ?? '')
  const canManageOrders = ['admin', 'super_admin', 'printer_store'].includes(user?.role ?? '')
  const canRequestRefund = ['user', 'admin', 'super_admin'].includes(user?.role ?? '')
  const canReviewRefund = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadOperations = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canManageOperations = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadService = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canManageService = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadPhotoDelivery = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canManagePhotoDelivery = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadSupplies = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canManageSupplies = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadUsers = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadSettings = ['admin', 'super_admin'].includes(user?.role ?? '')
  const canReadAnalytics = ['admin', 'accountant', 'super_admin'].includes(user?.role ?? '')
  const canReadSettlements = ['admin', 'accountant', 'super_admin'].includes(user?.role ?? '')
  const currentNavigation = legacyNavigation.find(item => routeForPath(item.path) === route)
  const displayUsername = usernameFromStoredIdentifier(user?.username ?? user?.email ?? '')
  const devicePathId = nestedDeviceId(window.location.pathname)
  const printSettingsDeviceId = route === 'customer-print-settings' ? devicePathId : ''
  const deviceDetailId = route === 'devices' ? devicePathId : ''
  const supplyDeviceId = route === 'supplies' ? devicePathId : ''
  const lifecycleDeviceId = route === 'device-lifecycle' ? devicePathId : ''
  const deviceDataId = route === 'device-data' ? devicePathId : ''
  const orderDetailId = route === 'orders' ? nestedOrderId(window.location.pathname) : ''
  const operationTicketId = route === 'operations' ? new URLSearchParams(window.location.search).get('ticket') ?? '' : ''
  const pageTitle = currentNavigation?.label ?? legacyCapability(route)?.label ?? '管理后台'
  if (!user && (loading || route === 'login')) {
    return <LoginPage
      apiBaseUrl={apiBaseUrl}
      operatorLabel={operatorTerminology.identifierLabel}
      returnTo={returnToFromLoginSearch(window.location.search)}
      error={error}
      checking={loading}
    />
  }
  const renderUnmigratedPage = () => {
    const capability = legacyCapability(currentNavigation?.capability ?? route)
    return <section className="page-panel legacy-page" aria-labelledby="legacy-page-title">
      <div className="section-heading"><div><p className="eyebrow">LEGACY ADMIN SURFACE</p><h2 id="legacy-page-title">{currentNavigation?.label ?? capability?.label ?? '管理模块'}</h2></div><span>迁移中</span></div>
      <p className="page-description">此模块按 legacy admin 的页面和业务语义迁移，数据由 Go 后端提供。当前页面入口已保留，完整操作面板会在对应 API 兼容层完成后启用。</p>
      {capability && <dl className="legacy-contract"><div><dt>标准页面</dt><dd>{capability.sourceRoute}</dd></div><div><dt>数据归属</dt><dd>{capability.apiOwner}</dd></div></dl>}
    </section>
  }

  return <>
    <a className="skip-link" href="#main-content">跳到主要内容</a>
    <div className="admin-frame">
      <aside className={`sidebar${navigationOpen ? ' nav-open' : ''}`} aria-label="管理后台导航">
        <a className="brand" href="/" onClick={event => { event.preventDefault(); navigate('/') }}><span className="brand-icon" aria-hidden="true">◉</span>frame<span className="brand-dot">.</span></a>
        <button className="workspace-switcher" type="button" onClick={() => navigate('/')}><span className="workspace-icon">F</span><span><strong>{displayUsername || 'Frame Admin'}</strong><small>Workspace</small></span><span className="workspace-tag">切换</span></button>
        <span className="nav-label">WORKSPACE</span>
        <nav id="admin-navigation" className="side-nav" aria-label="主导航">
          {legacyNavigationGroups(user?.role).map(group => <div className="nav-group" key={group.group}><span className="nav-group-label">{group.group}</span>{group.items.map(item => { const active = routeForPath(item.path) === route; return <a href={item.path} className={active ? 'active' : ''} aria-current={active ? 'page' : undefined} key={item.key} onClick={event => { event.preventDefault(); navigate(item.path) }}>{item.label}</a> })}</div>)}
        </nav>
        <div className="sidebar-bottom"><div className="studio-note"><span className="note-star" aria-hidden="true">✳</span><h2>Good times, captured.</h2><p>你的下一场精彩活动<br />从这里开始。</p></div><div className="profile"><span className="studio-avatar">{(displayUsername.slice(0, 2) || 'FS').toUpperCase()}</span><div><strong>{displayUsername || '未登录'}</strong><small>{user?.role ?? 'Visitor'}</small></div></div></div>
      </aside>
      <div className="content-frame">
        <header className="topbar">
          <div className="breadcrumb"><span>Workspace</span><span className="slash">/</span><strong>{currentNavigation?.label ?? '概览'}</strong></div>
          <div className="topbar-actions">{user && <AlertBar client={client} canRead={canReadOperations} isPlatformAdmin={user.role === 'super_admin'} onNavigate={navigate} />}<span className={connected ? 'connection online' : 'connection'}>{connected ? '实时已连接' : '实时连接中'}</span>{user && <BrowserLogoutForm apiBaseUrl={apiBaseUrl} />}</div>
        </header>
        <main id="main-content" className="app-shell">
      {error && <div className="notice" role="alert">{error}</div>}
      <AdminPageHeader title={pageTitle} description={`你好，${displayUsername || '管理员'}。查看并处理当前工作区的${pageTitle}任务。`} menuOpen={navigationOpen} onToggleMenu={() => setNavigationOpen(open => !open)} onRefresh={() => void loadSession()} refreshing={loading} />

      {['images', 'photos'].includes(route) && <GalleryPage client={client} apiBaseUrl={apiBaseUrl} canRead={canReadGallery} />}

      {route === 'orders' && <OrdersPage client={client} canRead={canReadOrders} canManage={canManageOrders} canRequestRefund={canRequestRefund} canReviewRefund={canReviewRefund} currentUserId={user?.id ?? ''} isPlatformAdmin={user?.role === 'super_admin'} orderId={orderDetailId || undefined} onOpen={(id, scope?: OrderListScope) => { const query = createOrderScopeQuery(scope ?? {}); navigate(`/bookings/${encodeURIComponent(id)}${query ? `?${query}` : ''}`) }} onBack={(scope?: OrderListScope) => { const query = createOrderScopeQuery(scope ?? {}); navigate(`/bookings${query ? `?${query}` : ''}`) }} />}

      {route === 'operations' && <OperationsPage client={client} canRead={canReadOperations} canManage={canManageOperations} isPlatformAdmin={user?.role === 'super_admin'} initialTicketId={operationTicketId} />}

      {route === 'service' && <ServicePage client={client} canRead={canReadService} canManage={canManageService} isPlatformAdmin={user?.role === 'super_admin'} onOpenTicket={(ticketId, operatorId) => navigate(`/operations?ticket=${encodeURIComponent(ticketId)}${operatorId ? `&operator_id=${encodeURIComponent(operatorId)}` : ''}`)} />}

      {route === 'photo-delivery' && <PhotoDeliveryPage client={client} canRead={canReadPhotoDelivery} canManage={canManagePhotoDelivery} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'supplies' && <SuppliesPage client={client} canRead={canReadSupplies} canManage={canManageSupplies} isPlatformAdmin={user?.role === 'super_admin'} deviceId={supplyDeviceId || undefined} />}

      {route === 'settlements' && <SettlementsPage client={client} canRead={canReadSettlements} isPlatformAdmin={user?.role === 'super_admin'} />}

      {['users', 'members'].includes(route) && <UsersPage client={client} canRead={canReadUsers} canManage={canReadUsers} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'platform' && <OperatorsPage client={client} canManage={user?.role === 'super_admin'} />}

      {route === 'locations' && <LocationsPage client={client} canRead={stationRoles.has(user?.role ?? '')} canManage={stationRoles.has(user?.role ?? '')} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'settings' && <SettingsPage client={client} canRead={canReadSettings} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'configuration' && <ConfigurationPage client={client} canManage={canReadSettings} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'analytics' && <AnalyticsPage client={client} canRead={canReadAnalytics} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'devices' && (deviceDetailId ? <DeviceDetailPage client={client} deviceId={deviceDetailId} canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate('/devices')} onCommand={sendStationCommand} /> : <DevicesPage client={client} canManage={stationRoles.has(user?.role ?? '')} isPlatformAdmin={user?.role === 'super_admin'} onCommand={sendStationCommand} />)}

      {route === 'device-data' && <DeviceDataPage client={client} deviceId={deviceDataId} onBack={() => navigate(`/devices/${encodeURIComponent(deviceDataId)}`)} />}

      {route === 'device-lifecycle' && <DeviceLifecyclePage client={client} deviceId={lifecycleDeviceId} canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate(`/devices/${encodeURIComponent(lifecycleDeviceId)}`)} />}

      {route === 'mqtt-activity' && <MQTTActivityPage client={client} canRead={stationRoles.has(user?.role ?? '')} />}

      {route === 'events' && <MQTTActivityPage client={client} canRead={stationRoles.has(user?.role ?? '')} title="事件中心" />}

      {route === 'audit' && <AuditPage client={client} canRead={user?.role === 'super_admin'} />}

      {route === 'customer-print-settings' && <PrintSettingsPage client={client} deviceId={printSettingsDeviceId} canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate(`/devices/${encodeURIComponent(printSettingsDeviceId)}`)} />}

      {['dashboard', 'dealer'].includes(route) && <>
      <DealerOverviewPage client={client} canRead={analyticsRoles.has(user?.role ?? '')} isPlatformAdmin={user?.role === 'super_admin'} />

      {stations && <section className="stations-panel overview-map-panel" aria-labelledby="overview-map-title"><div className="section-heading"><div><p className="eyebrow">FLEET MAP</p><h2 id="overview-map-title">位置地图</h2><p>Overview 仅查看设备位置和运行状态；需要编辑请进入 Locations。</p></div><span>只读</span></div>{stations.length === 0 ? <p className="empty-state">还没有带坐标的设备。</p> : <StationMap stations={stations} canManage={false} onAddAt={() => undefined} onSelect={station => navigate(`/devices/${encodeURIComponent(station.id)}`)} />}</section>}

      {showsDeviceOverviewForRole(user?.role) && <section className="stations-panel" aria-labelledby="stations-title" aria-busy={loading}>
        <div className="section-heading"><div><p className="eyebrow">STATIONS</p><h2 id="stations-title">设备状态</h2></div><span>{stations ? `${stations.length} 台` : '仅管理员'}</span></div>
        {stationError && <p className="inline-error" role="status">{stationError}</p>}
        {loading ? <div className="station-grid" aria-label="正在加载设备列表">{Array.from({ length: 3 }, (_, index) => <div className="station-card skeleton" key={index} />)}</div>
          : stations === null ? <p className="empty-state">当前角色没有设备管理权限。</p>
            : stations.length === 0 ? <p className="empty-state">还没有注册设备。</p>
              : <div className="station-grid">{stations.map(station => { const status = stationStatus(station); return <article className="station-card" key={station.id}><div className="station-heading"><div><h3>{station.name}</h3><span className="station-id">{station.id}</span></div><span className={`status-badge ${status.tone}`}><span className="status-dot" aria-hidden="true" />{status.label}</span></div><dl><div><dt>位置</dt><dd>{station.location || '未设置'}</dd></div><div><dt>类型</dt><dd>{station.type || 'booth'}</dd></div><div><dt>最近心跳</dt><dd>{station.last_seen ? new Date(station.last_seen).toLocaleString() : '暂无记录'}</dd></div></dl><div className="station-actions"><a className="secondary-button" href={`/devices/${encodeURIComponent(station.id)}`} onClick={event => { event.preventDefault(); navigate(`/devices/${encodeURIComponent(station.id)}`) }}>查看设备</a></div></article> })}</div>}
      </section>}
      </>}

      {!['login', 'dashboard', 'dealer', 'images', 'photos', 'orders', 'users', 'members', 'platform', 'locations', 'settings', 'configuration', 'analytics', 'operations', 'service', 'photo-delivery', 'supplies', 'devices', 'device-lifecycle', 'device-data', 'mqtt-activity', 'events', 'audit', 'customer-print-settings'].includes(route) && renderUnmigratedPage()}

      <details className="message-panel">
        <summary><span className={`message-connection${connected ? ' online' : ''}`}><span className="status-dot" aria-hidden="true" />{connected ? '实时已连接' : '实时连接中'}</span><strong>实时消息</strong><span className="message-count" role="status">{state.messages.length} 条</span><span className="message-toggle" aria-hidden="true"><span className="message-toggle-closed">展开</span><span className="message-toggle-open">收起</span></span></summary>
        <div className="message-panel-body">{state.messages.length === 0 ? <p className="empty-state">等待设备事件或命令确认。</p> : <ul className="message-list">{state.messages.slice().reverse().map(message => <li key={message.id}><span className="message-dot" aria-hidden="true" /><div><strong>{message.message}</strong><time dateTime={new Date(message.at).toISOString()}>{new Date(message.at).toLocaleString()}</time></div><small>{message.type}</small></li>)}</ul>}</div>
      </details>
        </main>
      </div>
    </div>
  </>
}
