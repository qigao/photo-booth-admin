import { useEffect, useMemo, useReducer, useState } from 'react'
import { ApiClient, ApiError } from './api'
import { initialRealtimeState, reduceRealtime, type RealtimeState } from './realtime'
import './styles.css'

const apiBaseUrl = import.meta.env.VITE_API_BASE_URL || window.location.origin
const wsBaseUrl = import.meta.env.VITE_WS_BASE_URL || apiBaseUrl.replace(/^http/, 'ws')

export function App() {
  const [state, dispatch] = useReducer((current: RealtimeState, event: Parameters<typeof reduceRealtime>[1]) => reduceRealtime(current, event), initialRealtimeState)
  const [user, setUser] = useState<{ email?: string; role?: string } | null>(null)
  const [error, setError] = useState('')
  const [connected, setConnected] = useState(false)
  const client = useMemo(() => new ApiClient({ baseUrl: apiBaseUrl, token: () => sessionStorage.getItem('frame.session') || '' }), [])

  useEffect(() => {
    let socket: WebSocket | undefined
    let stopped = false
    const connect = () => {
      if (stopped) return
      socket = new WebSocket(`${wsBaseUrl.replace(/\/$/, '')}/api/ws`)
      socket.onopen = () => setConnected(true)
      socket.onmessage = event => {
        try { dispatch(JSON.parse(event.data) as Parameters<typeof reduceRealtime>[1]) } catch { setError('实时消息格式无法识别') }
      }
      socket.onclose = () => { setConnected(false); if (!stopped) window.setTimeout(connect, 2000) }
      socket.onerror = () => socket?.close()
    }
    connect()
    return () => { stopped = true; socket?.close() }
  }, [])

  const loadSession = async () => {
    try {
      setError('')
      const result = await client.get<{ user?: { email?: string; role?: string } }>('/api/auth/me')
      setUser(result.user ?? null)
    } catch (cause) {
      setError(cause instanceof ApiError && cause.status === 401 ? '请先登录后访问管理后台' : '后端暂不可用，请稍后重试')
    }
  }

  useEffect(() => { void loadSession() }, [])

  return <main className="app-shell">
    <header className="topbar">
      <div><p className="eyebrow">PICIMPACT ADMIN</p><h1>拾光管理后台</h1></div>
      <span className={connected ? 'connection online' : 'connection'}>{connected ? '实时已连接' : '实时连接中'}</span>
    </header>
    {error && <div className="notice" role="alert">{error}</div>}
    <section className="hero-card">
      <div><p className="eyebrow">GO BACKEND MIGRATION</p><h2>{user ? `你好，${user.email ?? '管理员'}` : '独立部署控制台'}</h2><p>Web 前端只负责界面与 API/WS 调用，MQTT、数据和密钥由独立 Go 后端托管。</p></div>
      <button type="button" className="primary-button" onClick={() => void loadSession()}>刷新会话</button>
    </section>
    <section className="message-panel" aria-labelledby="message-title">
      <div className="section-heading"><div><p className="eyebrow">MESSAGE BAR</p><h2 id="message-title">实时消息</h2></div><span>{state.messages.length} 条</span></div>
      {state.messages.length === 0 ? <p className="empty-state">等待设备事件或命令确认。</p> : <ul className="message-list">{state.messages.slice().reverse().map(message => <li key={message.id}><span className="message-dot" aria-hidden="true" /><div><strong>{message.message}</strong><time>{new Date(message.at).toLocaleString()}</time></div><small>{message.type}</small></li>)}</ul>}
    </section>
  </main>
}
