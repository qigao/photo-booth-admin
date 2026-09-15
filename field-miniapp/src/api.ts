import Taro from '@tarojs/taro'
import { createApi } from './http'

const storageKey = 'frame.field.session.v1'
export const origin = API_ORIGIN.replace(/\/$/, '')
export const token = (): string => Taro.getStorageSync(storageKey) || ''
let authRedirecting = false
const onAuthLost = () => { if (!authRedirecting) { authRedirecting = true; void Taro.reLaunch({ url: '/pages/login/index' }).catch(() => {}).finally(() => { authRedirecting = false }) } }
const transport = (options: Parameters<typeof Taro.request>[0]) => Taro.request(options)
export const api = createApi(origin, transport, token, () => Taro.removeStorageSync(storageKey), onAuthLost)
export const authApi = createApi(origin, transport, token, () => Taro.removeStorageSync(storageKey), onAuthLost, '/api/v1')

export type AuthUser = { id: string; username: string; role: string; tenant_id?: string; operator_id?: string; operator_name?: string }
export type LoginResult = { token: string; user: AuthUser }
export async function login(username: string, password: string, operatorSlug?: string) {
  const result = await authApi<LoginResult>('/auth/login', 'POST', { username, password, ...(operatorSlug ? { operator_slug: operatorSlug } : {}) }, false)
  Taro.setStorageSync(storageKey, result.token)
  return result.user
}
export async function wechatLogin(username?: string, password?: string, operatorSlug?: string) {
  const result = await Taro.login()
  if (!result.code) throw new Error('微信登录未返回 code，请重试')
  const response = await authApi<LoginResult>('/tenant/field/wechat-login', 'POST', { code: result.code, ...(username ? { username } : {}), ...(password ? { password } : {}), ...(operatorSlug ? { operator_slug: operatorSlug } : {}) }, false)
  Taro.setStorageSync(storageKey, response.token)
  return response.user
}
export async function me() { return authApi<AuthUser>('/auth/me') }
export async function logout() { try { await authApi('/auth/logout', 'POST', undefined, true) } finally { Taro.removeStorageSync(storageKey) } }

export type Page<T> = { items: T[]; total: number; page: number; page_size: number }
export type Device = { id?: string; name?: string; serial_number?: string; serial?: string; status?: string; location?: string; latitude?: number | null; longitude?: number | null; paper_status?: string; ribbon_status?: string; revision?: number; device_id?: string; device_name?: string; device_serial?: string; location_name?: string; paper_remaining?: number | null; ribbon_remaining?: number | null; load_revision?: number }
export type Ticket = { id: string; device_id?: string; title: string; description?: string; status: string; created_at?: string; updated_at?: string; assignee_id?: string; device_name?: string }
export type SupplyRecord = { id: string; device_id: string; action: string; source?: string; paper?: number; ribbon?: number; reason?: string; created_at?: string }
export const statusLabel = (value: string) => ({ open: '待处理', assigned: '已分派', in_progress: '处理中', resolved: '已解决', closed: '已关闭', online: '在线', offline: '离线', warning: '告警' } as Record<string, string>)[value] || value
