export type PaymentConfig = {
  id: string
  operator_id: string
  operator_name: string
  gateway_type: string
  account_name: string
  app_id: string
  is_enabled: boolean
  default_pay_mode: string
  gateway_url: string
  notify_url: string
  return_url: string
  has_private_key: boolean
  has_public_key: boolean
  has_platform_key: boolean
  has_config_data: boolean
  has_wechat_mch_id: boolean
  has_wechat_api_v3_key: boolean
  has_wechat_serial_no: boolean
  alipay_credential_mode: string
  updated_at: string
  created_at: string
}

export type PaymentConfigForm = {
  id: string
  operatorId: string
  gatewayType: string
  accountName: string
  appId: string
  isEnabled: boolean
  defaultPayMode: string
  gatewayUrl: string
  privateKey: string
  publicKey: string
  platformKey: string
  configDataText: string
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function text(value: unknown): string { return typeof value === 'string' ? value.trim() : '' }
function boolean(value: unknown): boolean { return value === true }

export function normalizePaymentConfigs(payload: unknown): PaymentConfig[] {
  if (!isRecord(payload) || !Array.isArray(payload.configs)) return []
  return payload.configs.flatMap(value => {
    if (!isRecord(value) || !text(value.id) || !text(value.gateway_type)) return []
    return [{
      id: text(value.id), operator_id: text(value.operator_id || value.tenant_id), operator_name: text(value.operator_name || value.tenant_name), gateway_type: text(value.gateway_type), account_name: text(value.account_name), app_id: text(value.app_id),
      is_enabled: boolean(value.is_enabled), default_pay_mode: text(value.default_pay_mode), gateway_url: text(value.gateway_url), notify_url: text(value.notify_url), return_url: text(value.return_url),
      has_private_key: boolean(value.has_private_key), has_public_key: boolean(value.has_public_key), has_platform_key: boolean(value.has_platform_key), has_config_data: boolean(value.has_config_data),
      has_wechat_mch_id: boolean(value.has_wechat_mch_id), has_wechat_api_v3_key: boolean(value.has_wechat_api_v3_key), has_wechat_serial_no: boolean(value.has_wechat_serial_no), alipay_credential_mode: text(value.alipay_credential_mode),
      updated_at: text(value.updated_at), created_at: text(value.created_at),
    }]
  })
}

export function emptyPaymentConfigForm(gatewayType = 'wechat', operatorId = ''): PaymentConfigForm {
  return { id: '', operatorId, gatewayType, accountName: '', appId: '', isEnabled: true, defaultPayMode: 'native', gatewayUrl: '', privateKey: '', publicKey: '', platformKey: '', configDataText: '' }
}

export function paymentConfigForm(config: PaymentConfig): PaymentConfigForm {
  return { id: config.id, operatorId: config.operator_id, gatewayType: config.gateway_type, accountName: config.account_name, appId: config.app_id, isEnabled: config.is_enabled, defaultPayMode: config.default_pay_mode || 'native', gatewayUrl: config.gateway_url, privateKey: '', publicKey: '', platformKey: '', configDataText: '' }
}

export function createPaymentConfigPayload(form: PaymentConfigForm): Record<string, unknown> {
  let configData: Record<string, unknown> = {}
  if (form.configDataText.trim()) {
    const parsed: unknown = JSON.parse(form.configDataText)
    if (!isRecord(parsed) || Array.isArray(parsed)) throw new Error('附加配置必须是 JSON 对象')
    configData = parsed
  }
  return {
    ...(form.id.trim() ? { id: form.id.trim() } : { create_new: true }),
    ...(form.operatorId.trim() ? { operator_id: form.operatorId.trim() } : {}),
    gateway_type: form.gatewayType.trim(), account_name: form.accountName.trim(), app_id: form.appId.trim(), is_enabled: form.isEnabled,
    default_pay_mode: form.defaultPayMode.trim(), ...(form.gatewayUrl.trim() ? { gateway_url: form.gatewayUrl.trim() } : {}),
    ...(form.privateKey.trim() ? { private_key: form.privateKey.trim() } : {}), ...(form.publicKey.trim() ? { public_key: form.publicKey.trim() } : {}), ...(form.platformKey.trim() ? { platform_key: form.platformKey.trim() } : {}),
    config_data: configData,
  }
}

export function paymentGatewayLabel(gatewayType: string): string {
  return (({ wechat: '微信支付', alipay: '支付宝', paypal: 'PayPal', dummy: '模拟支付' } as Record<string, string>)[gatewayType] ?? gatewayType) || '未知渠道'
}
