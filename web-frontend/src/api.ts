export type Fetcher = typeof fetch

export class ApiError extends Error {
  constructor(message: string, public readonly status: number, public readonly details?: string, public readonly data?: Record<string, unknown>) {
    super(message)
    this.name = 'ApiError'
  }
}

export function resolveApiUrl(baseUrl: string, path: string): string {
  const base = baseUrl.trim().replace(/\/$/, '')
  const suffix = path.startsWith('/') ? path : `/${path}`
  // The EU edge exposes the Go API through a neutral same-origin gateway for
  // embedded browsers which block `/api` before a request reaches the network.
  // The backend still receives its canonical `/api/...` path after Nginx
  // rewrites `/gateway/...` internally.
  if (/\/gateway$/i.test(base) && suffix.startsWith('/api/')) {
    return `${base}${suffix.slice('/api'.length)}`
  }
  return `${base}${suffix}`
}

export type LoginCredentials = {
  username: string
  password: string
  operatorSlug?: string
}

export function createLoginPayload(credentials: LoginCredentials): { username: string; password: string; operator_slug?: string } {
  const username = credentials.username.trim()
  const operatorSlug = credentials.operatorSlug?.trim()
  return {
    username,
    password: credentials.password,
    ...(operatorSlug ? { operator_slug: operatorSlug } : {}),
  }
}

type ApiClientOptions = {
  baseUrl: string
  token?: () => string
  fetcher?: Fetcher
}

export class ApiClient {
  private readonly fetcher: Fetcher

  constructor(private readonly options: ApiClientOptions) {
    // Browser-native fetch performs an internal receiver check. Bind the
    // default implementation once because request() invokes it as a field;
    // injected test/SSR fetchers keep their original call semantics.
    this.fetcher = options.fetcher ?? globalThis.fetch.bind(globalThis)
  }

  async get<T>(path: string, signal?: AbortSignal): Promise<T> {
    return this.request<T>(path, { method: 'GET', signal })
  }

  async getBlob(path: string): Promise<Blob> {
    return this.request<Blob>(path, { method: 'GET' }, response => response.blob())
  }

  async post<T>(path: string, body: unknown, signal?: AbortSignal): Promise<T> {
    return this.request<T>(path, { method: 'POST', body: JSON.stringify(body), signal })
  }

  async put<T>(path: string, body: unknown): Promise<T> {
    return this.request<T>(path, { method: 'PUT', body: JSON.stringify(body) })
  }

  async patch<T>(path: string, body: unknown): Promise<T> {
    return this.request<T>(path, { method: 'PATCH', body: JSON.stringify(body) })
  }

  async delete<T>(path: string): Promise<T> {
    return this.request<T>(path, { method: 'DELETE' })
  }

  private async request<T>(path: string, init: RequestInit, parse?: (response: Response) => Promise<T>): Promise<T> {
    const headers = new Headers(init.headers)
    headers.set('accept', 'application/json')
    if (init.body !== undefined) headers.set('content-type', 'application/json')
    const token = this.options.token?.().trim()
    if (token) headers.set('authorization', `Bearer ${token}`)

    const response = await this.fetcher(resolveApiUrl(this.options.baseUrl, path), { ...init, headers, credentials: init.credentials ?? 'include' })
    if (parse && response.ok) return parse(response)
    const raw = await response.text()
    let body: unknown = undefined
    if (raw) {
      try { body = JSON.parse(raw) } catch { body = raw }
    }
    if (!response.ok) {
      const message = typeof body === 'object' && body !== null && 'error' in body && typeof body.error === 'string'
        ? body.error
        : `Request failed (${response.status})`
      const details = typeof body === 'object' && body !== null && 'details' in body && typeof body.details === 'string' ? body.details : undefined
      const data = typeof body === 'object' && body !== null && !Array.isArray(body) ? body as Record<string, unknown> : undefined
      throw new ApiError(message, response.status, details, data)
    }
    return body as T
  }
}
