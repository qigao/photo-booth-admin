import { ApiError } from './api'

export function sessionBootstrapError(cause: unknown): string {
  const status = cause instanceof ApiError
    ? cause.status
    : typeof cause === 'object' && cause !== null && 'status' in cause && (typeof cause.status === 'number' || typeof cause.status === 'string')
      ? Number(cause.status)
      : undefined
  return status === 401 ? '请先登录后访问管理后台' : '后端暂不可用，请稍后重试'
}
