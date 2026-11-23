import Taro from '@tarojs/taro'
import { createApi } from './http'

const storageKey = 'frame.field.session.v1'
export const deviceBindingKey = 'frame.field.device-binding.v1'
export const origin = API_ORIGIN.replace(/\/$/, '')
export const token = (): string => Taro.getStorageSync(storageKey) || ''
let authRedirecting = false
const onAuthLost = () => { if (!authRedirecting) { authRedirecting = true; void Taro.reLaunch({ url: '/pages/login/index' }).catch(() => {}).finally(() => { authRedirecting = false }) } }
const transport = (options: Parameters<typeof Taro.request>[0]) => Taro.request(options)
export const api = createApi(origin, transport, token, () => Taro.removeStorageSync(storageKey), onAuthLost)
export const authApi = createApi(origin, transport, token, () => Taro.removeStorageSync(storageKey), onAuthLost, '/api/v1')

export type AuthUser = { id: string; username: string; role: string; tenant_id?: string; operator_id?: string; operator_name?: string }
export type LoginResult = { token: string; user: AuthUser }
export type FieldLoginResult = LoginResult | { status: 'pending'; request_id: string; message: string }
export const isAlipay = process.env.TARO_ENV === 'alipay'
declare const my: {
  getAuthCode(options: { scopes: string[]; success(result: { authCode?: string }): void; fail(): void }): void
  scan(options: { type: string; success(result: { code?: string }): void; fail(): void }): void
}
export async function fieldLogin() {
  const code = isAlipay ? await new Promise<string>((resolve, reject) => {
    const fail = () => reject(new Error('支付宝授权未完成，请重试'))
    my.getAuthCode({ scopes: ['auth_base'], success: result => result.authCode ? resolve(result.authCode) : fail(), fail })
  }) : (await Taro.login()).code
  if (!code) throw new Error('平台登录未返回授权码，请重试')
  const response = await authApi<FieldLoginResult>(`/tenant/field/${isAlipay ? 'alipay' : 'wechat'}-login`, 'POST', { code }, false)
  if ('token' in response) Taro.setStorageSync(storageKey, response.token)
  return response
}
export async function scanFieldQR(): Promise<string> {
  if (isAlipay) return new Promise((resolve, reject) => {
    const fail = () => reject(new Error('扫码未完成，请重试'))
    my.scan({ type: 'qr', success: result => result.code ? resolve(result.code) : fail(), fail })
  })
  return (await Taro.scanCode({ scanType: ['qrCode'] })).result
}
export async function scanOperatorAndBind() {
  const scan = await Taro.scanCode({ scanType: ['qrCode'] })
  if (!scan.result?.trim()) throw new Error('未读取到运营商二维码')
  const result = await Taro.login()
  if (!result.code) throw new Error('微信登录未返回 code，请重试')
  const response = await authApi<LoginResult>('/tenant/field/wechat-bind', 'POST', { code: result.code, qr: scan.result.trim() }, false)
  Taro.setStorageSync(storageKey, response.token)
  return response
}
export type FieldScan = { kind: 'operator' | 'device' | 'printer'; operatorId: string; id?: string }
export function parseFieldScan(rawValue: string): FieldScan {
  const raw = rawValue.trim()
  const match = raw.match(/^frame:\/\/(operator|device|printer)(?:\?([^#]+))?$/i)
  if (!match) throw new Error('请扫描运营商、设备或打印机二维码')
  const params: Record<string, string> = {}
  for (const pair of (match[2] || '').split('&')) {
    const [key, value] = pair.split('=')
    if (key && value) params[key] = decodeURIComponent(value)
  }
  const operatorId = params.operator_id || params.tenant_id || ''
  const id = match[1].toLowerCase() === 'operator' ? undefined : params[match[1].toLowerCase() + '_id'] || params.device_id || ''
  if (!operatorId) throw new Error('二维码缺少运营商标识')
  if (match[1].toLowerCase() !== 'operator' && !id) throw new Error('二维码缺少设备标识')
  return { kind: match[1].toLowerCase() as FieldScan['kind'], operatorId, id: id || undefined }
}
export type DeviceBinding = { kind: 'device'; operatorId: string; deviceId: string; qr: string; boundAt: number }
export function readDeviceBinding(): DeviceBinding | null {
  const value = Taro.getStorageSync(deviceBindingKey)
  return value && typeof value === 'object' && value.deviceId && value.qr ? value as DeviceBinding : null
}
export async function bindDeviceQR(raw: string): Promise<DeviceBinding> {
  const parsed = parseFieldScan(raw)
  if (parsed.kind !== 'device' || !parsed.id) throw new Error('请扫描设备二维码')
  const binding: DeviceBinding = { kind: 'device', operatorId: parsed.operatorId, deviceId: parsed.id, qr: raw.trim(), boundAt: Date.now() }
  Taro.setStorageSync(deviceBindingKey, binding)
  return binding
}
export async function me() { return authApi<AuthUser>('/auth/me') }
export async function logout() { try { await authApi('/auth/logout', 'POST', undefined, true) } finally { Taro.removeStorageSync(storageKey) } }

export type Page<T> = { items: T[]; total: number; page: number; page_size: number }
export type Device = { id?: string; name?: string; serial_number?: string; serial?: string; status?: string; location?: string; latitude?: number | null; longitude?: number | null; paper_status?: string; ribbon_status?: string; revision?: number; device_id?: string; device_name?: string; device_serial?: string; location_name?: string; paper_remaining?: number | null; ribbon_remaining?: number | null; load_revision?: number; warranty_status?: string }
export type Ticket = { id: string; device_id?: string; title: string; description?: string; status: string; created_at?: string; updated_at?: string; assignee_id?: string; device_name?: string }
export type SupplyRecord = { id: string; device_id: string; action: string; source?: string; paper?: number; ribbon?: number; reason?: string; created_at?: string }
export type ServiceRequest = { id: string; device_id?: string; model: string; paper: number; ribbon: number; reason: string; status: string; created_at?: string; updated_at?: string }
export const statusLabel = (value: string) => ({ open: '待处理', assigned: '已分派', in_progress: '处理中', resolved: '已解决', closed: '已关闭', online: '在线', offline: '离线', warning: '告警' } as Record<string, string>)[value] || value
