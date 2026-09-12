import { useEffect, useMemo, useReducer, useState, type FormEvent } from 'react'
import { ApiClient, ApiError, createLoginPayload, type LoginCredentials } from './api'
import { AnalyticsPage } from './AnalyticsPage'
import { dashboardCards, type DashboardResponse, type DashboardOverview } from './dashboard'
import { GalleryPage } from './GalleryPage'
import { OrdersPage } from './OrdersPage'
import { OperationsPage } from './OperationsPage'
import { ServicePage } from './ServicePage'
import { PhotoDeliveryPage } from './PhotoDeliveryPage'
import { SuppliesPage } from './SuppliesPage'
import { DevicesPage } from './DevicesPage'
import { DeviceDetailPage } from './DeviceDetailPage'
import { DeviceLifecyclePage } from './DeviceLifecyclePage'
import { MQTTActivityPage } from './MQTTActivityPage'
import { AuditPage } from './AuditPage'
import { PrintSettingsPage } from './PrintSettingsPage'
import { initialRealtimeState, normalizeRealtimeEvent, reduceRealtime, type RealtimeState } from './realtime'
import { routeForPath, type AppRoute } from './routes'
import { SettingsPage } from './SettingsPage'
import { createStationCommand, normalizeStationsResponse, stationCommands, stationStatus, type Station } from './stations'
import { legacyNavigation, legacyNavigationGroups } from './legacyRoutes'
import { legacyCapability } from './legacyCapabilities'
import { operatorTerminology } from './terminology'
import { UsersPage } from './UsersPage'
import { usernameFromStoredIdentifier } from './users'
import { OperatorsPage } from './OperatorsPage'
import { LocationsPage } from './LocationsPage'
import { SettlementsPage } from './SettlementsPage'
import { ConfigurationPage } from './ConfigurationPage'
import { sessionBootstrapError } from './session'
import './styles.css'

const apiBaseUrl = import.meta.env.VITE_API_BASE_URL || window.location.origin
const wsBaseUrl = import.meta.env.VITE_WS_BASE_URL || apiBaseUrl.replace(/^http/, 'ws')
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
  const [overview, setOverview] = useState<DashboardOverview | null>(null)
  const [stations, setStations] = useState<Station[] | null>(null)
  const [error, setError] = useState('')
  const [dashboardError, setDashboardError] = useState('')
  const [stationError, setStationError] = useState('')
  const [commandState, setCommandState] = useState<Record<string, string>>({})
  const [loading, setLoading] = useState(true)
  const [connected, setConnected] = useState(false)
  const [credentials, setCredentials] = useState<LoginCredentials>({ username: '', password: '', operatorSlug: '' })
  const [route, setRoute] = useState<AppRoute>(() => routeForPath(window.location.pathname))
  const client = useMemo(() => new ApiClient({ baseUrl: apiBaseUrl, token: () => sessionStorage.getItem('frame.session') || '' }), [])

  useEffect(() => {
    const handlePopState = () => setRoute(routeForPath(window.location.pathname))
    window.addEventListener('popstate', handlePopState)
    return () => window.removeEventListener('popstate', handlePopState)
  }, [])

  const navigate = (path: string) => {
    window.history.pushState({}, '', path)
    setRoute(routeForPath(path))
  }

  useEffect(() => {
    let socket: WebSocket | undefined
    let stopped = false
    const connect = () => {
      if (stopped) return
      const token = sessionStorage.getItem('frame.session')?.trim()
      if (!token) {
        setConnected(false)
        return
      }
      const query = token ? `?token=${encodeURIComponent(token)}` : ''
      socket = new WebSocket(`${wsBaseUrl.replace(/\/$/, '')}/api/v1/ws${query}`)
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
      setDashboardError('')
      setStationError('')
      setLoading(true)
      if (!sessionStorage.getItem('frame.session')?.trim()) {
        setUser(null)
        setOverview(null)
        setStations(null)
        setError('请先登录后访问管理后台')
        return
      }
      const result = await client.get<SessionUser>('/api/v1/auth/me')
      setUser(result)
      if (!analyticsRoles.has(result.role ?? '')) {
        setOverview(null)
        return
      }
      try {
        const analytics = await client.get<DashboardResponse>('/api/v1/auth/analytics')
        setOverview(analytics.overview)
      } catch {
        setDashboardError('统计数据暂不可用，但实时消息仍会继续接收')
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
      setOverview(null)
      setStations(null)
      setError(sessionBootstrapError(cause))
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { void loadSession() }, [])

  const handleLogin = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    try {
      setError('')
      setLoading(true)
      const result = await client.post<{ token: string; user?: SessionUser }>('/api/v1/auth/login', createLoginPayload(credentials))
      if (!result.token) throw new Error('登录响应缺少会话令牌')
      sessionStorage.setItem('frame.session', result.token)
      setUser(result.user ?? null)
      await loadSession()
      setCredentials(current => ({ ...current, password: '' }))
    } catch (cause) {
      setError(cause instanceof ApiError ? cause.message : '登录失败，请检查账号和密码')
      setLoading(false)
    }
  }

  const handleLogout = async () => {
    try { await client.post('/api/v1/auth/logout', {}) } catch { /* local session is still safe to clear */ }
    sessionStorage.removeItem('frame.session')
    setUser(null)
    setOverview(null)
    setStations(null)
    setRoute('dashboard')
    window.history.pushState({}, '', '/')
  }

  const sendStationCommand = async (stationId: string, commandType: string) => {
    const command = createStationCommand(commandType)
    if (!command) return
    setCommandState(current => ({ ...current, [stationId]: '正在提交…' }))
    try {
      await client.post(`/api/v1/operator/stations/${encodeURIComponent(stationId)}/command`, command)
      setCommandState(current => ({ ...current, [stationId]: '已提交，等待设备确认' }))
    } catch (cause) {
      const message = cause instanceof ApiError ? cause.message : '命令提交失败'
      setCommandState(current => ({ ...current, [stationId]: message }))
    }
  }

  const cards = overview ? dashboardCards(overview) : []
  const canReadGallery = ['user', 'admin', 'super_admin'].includes(user?.role ?? '')
  const canReadOrders = ['user', 'admin', 'super_admin', 'printer_store'].includes(user?.role ?? '')
  const canManageOrders = ['admin', 'super_admin', 'printer_store'].includes(user?.role ?? '')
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
  const printSettingsDeviceId = route === 'customer-print-settings' ? decodeURIComponent(window.location.pathname.split('/')[2] || '') : ''
  const deviceDetailId = route === 'devices' && window.location.pathname.split('/').filter(Boolean).length > 1 ? decodeURIComponent(window.location.pathname.split('/')[1] || '') : ''
  const supplyDeviceId = route === 'supplies' && window.location.pathname.split('/').includes('devices') ? decodeURIComponent(window.location.pathname.split('/')[1] || '') : ''
  const lifecycleDeviceId = route === 'device-lifecycle' ? decodeURIComponent(window.location.pathname.split('/')[2] || '') : ''
  const orderDetailId = route === 'orders' && window.location.pathname.split('/').filter(Boolean).length > 1 ? decodeURIComponent(window.location.pathname.split('/')[1] || '') : ''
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
      <aside className="sidebar" aria-label="管理后台导航">
        <a className="brand" href="/" onClick={event => { event.preventDefault(); navigate('/') }}><span className="brand-icon" aria-hidden="true">◉</span>frame<span className="brand-dot">.</span></a>
        <button className="workspace-switcher" type="button" onClick={() => navigate('/')}><span className="workspace-icon">F</span><span><strong>{displayUsername || 'Frame Admin'}</strong><small>Workspace</small></span><span className="workspace-tag">切换</span></button>
        <span className="nav-label">WORKSPACE</span>
        <nav className="side-nav" aria-label="主导航">
          {legacyNavigationGroups(user?.role).map(group => <div className="nav-group" key={group.group}><span className="nav-group-label">{group.group}</span>{group.items.map(item => { const active = routeForPath(item.path) === route; return <a href={item.path} className={active ? 'active' : ''} aria-current={active ? 'page' : undefined} key={item.key} onClick={event => { event.preventDefault(); navigate(item.path) }}>{item.label}</a> })}</div>)}
        </nav>
        <div className="sidebar-bottom"><div className="studio-note"><span className="note-star" aria-hidden="true">✳</span><h2>Good times, captured.</h2><p>你的下一场精彩活动<br />从这里开始。</p></div><div className="profile"><span className="studio-avatar">{(displayUsername.slice(0, 2) || 'FS').toUpperCase()}</span><div><strong>{displayUsername || '未登录'}</strong><small>{user?.role ?? 'Visitor'}</small></div></div></div>
      </aside>
      <div className="content-frame">
        <header className="topbar">
          <div className="breadcrumb"><span>Workspace</span><span className="slash">/</span><strong>{currentNavigation?.label ?? '概览'}</strong></div>
          <div className="topbar-actions"><span className={connected ? 'connection online' : 'connection'}>{connected ? '实时已连接' : '实时连接中'}</span>{user && <button type="button" className="text-button" onClick={() => void handleLogout()}>退出登录</button>}</div>
        </header>
        <main id="main-content" className="app-shell">
      {error && <div className="notice" role="alert">{error}</div>}
      <section className="hero-card">
        <div><p className="eyebrow">GO BACKEND MIGRATION</p><h2>{user ? `你好，${displayUsername || '管理员'}` : '独立部署控制台'}</h2><p>Web 前端只负责界面与 API/WS 调用，MQTT、数据和密钥由独立 Go 后端托管。</p></div>
        <button type="button" className="primary-button" onClick={() => void loadSession()} disabled={loading}>{loading ? '加载中…' : user ? '刷新会话' : '重新检查'}</button>
      </section>

      {!user && !loading && <section className="login-card" aria-labelledby="login-title">
        <div className="section-heading"><div><p className="eyebrow">SIGN IN</p><h2 id="login-title">登录管理后台</h2></div></div>
        <form className="login-form" onSubmit={handleLogin}>
          <label htmlFor="login-username">用户名</label>
          <input id="login-username" name="username" autoComplete="username" value={credentials.username} onChange={event => setCredentials(current => ({ ...current, username: event.target.value }))} required />
          <label htmlFor="login-password">密码</label>
          <input id="login-password" name="password" type="password" autoComplete="current-password" value={credentials.password} onChange={event => setCredentials(current => ({ ...current, password: event.target.value }))} required />
          <label htmlFor="login-operator">{operatorTerminology.identifierLabel}</label>
          <input id="login-operator" name="operator_slug" autoComplete="organization" value={credentials.operatorSlug} onChange={event => setCredentials(current => ({ ...current, operatorSlug: event.target.value }))} />
          <button type="submit" className="primary-button" disabled={loading}>{loading ? '登录中…' : '登录'}</button>
        </form>
      </section>}

      {['images', 'photos'].includes(route) && <GalleryPage client={client} apiBaseUrl={apiBaseUrl} canRead={canReadGallery} />}

      {route === 'orders' && <OrdersPage client={client} canRead={canReadOrders} canManage={canManageOrders} orderId={orderDetailId || undefined} onOpen={id => navigate(`/bookings/${encodeURIComponent(id)}`)} onBack={() => navigate('/bookings')} />}

      {route === 'operations' && <OperationsPage client={client} canRead={canReadOperations} canManage={canManageOperations} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'service' && <ServicePage client={client} canRead={canReadService} canManage={canManageService} />}

      {route === 'photo-delivery' && <PhotoDeliveryPage client={client} canRead={canReadPhotoDelivery} canManage={canManagePhotoDelivery} />}

      {route === 'supplies' && <SuppliesPage client={client} canRead={canReadSupplies} canManage={canManageSupplies} deviceId={supplyDeviceId || undefined} />}

      {route === 'settlements' && <SettlementsPage client={client} canRead={canReadSettlements} isPlatformAdmin={user?.role === 'super_admin'} />}

      {['users', 'members'].includes(route) && <UsersPage client={client} canRead={canReadUsers} canManage={canReadUsers} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'platform' && <OperatorsPage client={client} canManage={user?.role === 'super_admin'} />}

      {route === 'locations' && <LocationsPage client={client} canRead={stationRoles.has(user?.role ?? '')} />}

      {route === 'settings' && <SettingsPage client={client} canRead={canReadSettings} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'configuration' && <ConfigurationPage client={client} canManage={canReadSettings} isPlatformAdmin={user?.role === 'super_admin'} />}

      {route === 'analytics' && <AnalyticsPage client={client} canRead={canReadAnalytics} />}

      {route === 'devices' && (deviceDetailId ? <DeviceDetailPage client={client} deviceId={deviceDetailId} canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate('/devices')} onCommand={sendStationCommand} /> : <DevicesPage client={client} canManage={stationRoles.has(user?.role ?? '')} onCommand={sendStationCommand} />)}

      {route === 'device-lifecycle' && <DeviceLifecyclePage client={client} deviceId={lifecycleDeviceId} canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate(`/devices/${encodeURIComponent(lifecycleDeviceId)}`)} />}

      {route === 'mqtt-activity' && <MQTTActivityPage client={client} canRead={stationRoles.has(user?.role ?? '')} />}

      {route === 'events' && <MQTTActivityPage client={client} canRead={stationRoles.has(user?.role ?? '')} title="事件中心" />}

      {route === 'audit' && <AuditPage client={client} canRead={user?.role === 'super_admin'} />}

      {route === 'customer-print-settings' && <PrintSettingsPage client={client} deviceId={printSettingsDeviceId} canManage={stationRoles.has(user?.role ?? '')} onBack={() => navigate(`/devices/${encodeURIComponent(printSettingsDeviceId)}`)} />}

      {['dashboard', 'dealer'].includes(route) && <>
      <section className="dashboard-panel" aria-labelledby="dashboard-title" aria-busy={loading}>
        <div className="section-heading"><div><p className="eyebrow">DASHBOARD</p><h2 id="dashboard-title">运营概览</h2></div><span>{user?.role ?? '未登录'}</span></div>
        {dashboardError && <p className="inline-error" role="status">{dashboardError}</p>}
        {loading ? <div className="card-grid" aria-label="正在加载统计数据">{Array.from({ length: 6 }, (_, index) => <div className="stat-card skeleton" key={index} />)}</div>
          : cards.length > 0 ? <div className="card-grid">{cards.map(card => <article className="stat-card" key={card.key}><span>{card.label}</span><strong>{card.value}</strong></article>)}</div>
          : <p className="empty-state">{operatorTerminology.analyticsEmpty}</p>}
      </section>

      <section className="stations-panel" aria-labelledby="stations-title" aria-busy={loading}>
        <div className="section-heading"><div><p className="eyebrow">STATIONS</p><h2 id="stations-title">设备状态</h2></div><span>{stations ? `${stations.length} 台` : '仅管理员'}</span></div>
        {stationError && <p className="inline-error" role="status">{stationError}</p>}
        {loading ? <div className="station-grid" aria-label="正在加载设备列表">{Array.from({ length: 3 }, (_, index) => <div className="station-card skeleton" key={index} />)}</div>
          : stations === null ? <p className="empty-state">当前角色没有设备管理权限。</p>
            : stations.length === 0 ? <p className="empty-state">还没有注册设备。</p>
              : <div className="station-grid">{stations.map(station => { const status = stationStatus(station); const commandMessage = commandState[station.id]; const sending = commandMessage === '正在提交…'; return <article className="station-card" key={station.id}><div className="station-heading"><div><h3>{station.name}</h3><span className="station-id">{station.id}</span></div><span className={`status-badge ${status.tone}`}><span className="status-dot" aria-hidden="true" />{status.label}</span></div><dl><div><dt>位置</dt><dd>{station.location || '未设置'}</dd></div><div><dt>类型</dt><dd>{station.type || 'booth'}</dd></div><div><dt>最近心跳</dt><dd>{station.last_seen ? new Date(station.last_seen).toLocaleString() : '暂无记录'}</dd></div></dl><div className="station-actions">{stationCommands.map(command => <button type="button" className="secondary-button" key={command.type} disabled={sending} onClick={() => void sendStationCommand(station.id, command.type)}>{sending ? '提交中…' : command.label}</button>)}</div>{commandMessage && <p className="command-status" role="status">{commandMessage}</p>}</article> })}</div>}
      </section>
      </>}

      {!['dashboard', 'dealer', 'images', 'photos', 'orders', 'users', 'members', 'platform', 'locations', 'settings', 'configuration', 'analytics', 'operations', 'service', 'photo-delivery', 'supplies', 'devices', 'device-lifecycle', 'mqtt-activity', 'events', 'audit', 'customer-print-settings'].includes(route) && renderUnmigratedPage()}

      <section className="message-panel" aria-labelledby="message-title">
        <div className="section-heading"><div><p className="eyebrow">MESSAGE BAR</p><h2 id="message-title">实时消息</h2></div><span role="status">{state.messages.length} 条</span></div>
        {state.messages.length === 0 ? <p className="empty-state">等待设备事件或命令确认。</p> : <ul className="message-list">{state.messages.slice().reverse().map(message => <li key={message.id}><span className="message-dot" aria-hidden="true" /><div><strong>{message.message}</strong><time dateTime={new Date(message.at).toISOString()}>{new Date(message.at).toLocaleString()}</time></div><small>{message.type}</small></li>)}</ul>}
      </section>
        </main>
      </div>
    </div>
  </>
}
