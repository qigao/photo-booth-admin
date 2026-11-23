import { validOrigin } from './core'

export class ApiError extends Error {
  constructor(message: string, public status: number) { super(message) }
}

export type Transport = (request: { url: string; method: 'GET' | 'POST' | 'PATCH'; data?: Record<string, unknown>; header: Record<string, string>; timeout: number }) => Promise<{ statusCode: number; data: unknown }>

export function createApi(origin: string, transport: Transport, readToken: () => string, clearToken: () => void, onAuthLost = () => {}, basePath = '/api/v1/tenant/field') {
  return async function api<T>(path: string, method: 'GET' | 'POST' | 'PATCH' = 'GET', data?: Record<string, unknown>, authenticated = true): Promise<T> {
    if (!validOrigin(origin)) throw new Error('服务地址未配置：请联系运营方设置 HTTPS API 地址并重新构建小程序')
    const session = readToken()
    if (authenticated && !session) { onAuthLost(); throw new ApiError('请先登录现场运维账号', 401) }
    let response: Awaited<ReturnType<Transport>>
    try { response = await transport({ url: `${origin}${basePath}${path}`, method, data, timeout: 15000, header: { 'Content-Type': 'application/json', ...(authenticated ? { Authorization: `Bearer ${session}` } : {}) } }) }
    catch { if (authenticated && readToken() !== session) { onAuthLost(); throw new ApiError('登录账户已变化，请重新打开页面', 401) }; throw new Error('网络连接失败，请检查网络后手动重试') }
    if (authenticated && readToken() !== session) { onAuthLost(); throw new ApiError('登录账户已变化，请重新打开页面', 401) }
    if (response.statusCode === 401) { if (authenticated) { clearToken(); onAuthLost() }; throw new ApiError('登录已过期，请重新登录', 401) }
    if (response.statusCode === 403) throw new ApiError('当前账号没有现场运维权限', 403)
    if (response.statusCode < 200 || response.statusCode >= 300) {
      const body = response.data as { error?: string | { message?: string } }
      const message = typeof body?.error === 'string' ? body.error : body?.error?.message
      throw new ApiError(message || '操作未完成，请刷新后重试', response.statusCode)
    }
    return response.data as T
  }
}
