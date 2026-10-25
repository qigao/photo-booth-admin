import { ApiClient, ApiError, type Fetcher } from './api'

type BrowserSessionClient = {
  get<T>(path: string): Promise<T>
}

export function createBrowserApiClient(baseUrl: string, fetcher?: Fetcher): ApiClient {
  return new ApiClient({ baseUrl, ...(fetcher ? { fetcher } : {}) })
}

export function loadBrowserSession<T>(client: BrowserSessionClient): Promise<T> {
  // The HttpOnly cookie is the canonical browser session. A bearer token in
  // sessionStorage remains an optional compatibility path for API clients.
  return client.get<T>('/api/v1/auth/me')
}

export function browserLoginError(search: string): string {
  const code = new URLSearchParams(search).get('login_error')
  if (code === 'invalid_credentials') return '用户名、密码或运营商标识不正确'
  if (code === 'unavailable') return '登录服务暂不可用，请稍后重试'
  return ''
}

export function loginPathFor(requestedPath: string): string {
  if (/^\/login(?:[/?#]|$)/.test(requestedPath)) return requestedPath
  return `/login?return_to=${encodeURIComponent(safeReturnTo(requestedPath))}`
}

export function returnToFromLoginSearch(search: string): string {
  return safeReturnTo(new URLSearchParams(search).get('return_to') ?? '')
}

function safeReturnTo(candidate: string): string {
  if (!candidate.startsWith('/') || candidate.startsWith('//') || candidate.includes('\\')) return '/'
  try {
    const parsed = new URL(candidate, 'https://admin.invalid')
    return parsed.origin === 'https://admin.invalid' ? `${parsed.pathname}${parsed.search}${parsed.hash}` : '/'
  } catch {
    return '/'
  }
}

export function sessionBootstrapError(cause: unknown): string {
  return isUnauthorizedSessionError(cause) ? '请先登录后访问管理后台' : '后端暂不可用，请稍后重试'
}

export function isUnauthorizedSessionError(cause: unknown): boolean {
  const status = cause instanceof ApiError
    ? cause.status
    : typeof cause === 'object' && cause !== null && 'status' in cause && (typeof cause.status === 'number' || typeof cause.status === 'string')
      ? Number(cause.status)
      : undefined
  return status === 401
}
