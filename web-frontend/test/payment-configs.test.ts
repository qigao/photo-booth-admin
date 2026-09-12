import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createPaymentConfigPayload, normalizePaymentConfigs, type PaymentConfigForm } from '../src/paymentConfigs'

test('normalizes sanitized payment config metadata without requiring secrets', () => {
  const configs = normalizePaymentConfigs({ configs: [{ id: 'pay-1', operator_id: 'operator-1', operator_name: 'Operator A', tenant_id: 'legacy-operator', tenant_name: 'Legacy Operator', gateway_type: 'wechat', account_name: '微信主账号', is_enabled: true, default_pay_mode: 'native', has_private_key: true, has_config_data: true }] })
  assert.deepEqual(configs, [{ id: 'pay-1', operator_id: 'operator-1', operator_name: 'Operator A', gateway_type: 'wechat', account_name: '微信主账号', app_id: '', is_enabled: true, default_pay_mode: 'native', gateway_url: '', notify_url: '', return_url: '', has_private_key: true, has_public_key: false, has_platform_key: false, has_config_data: true, has_wechat_mch_id: false, has_wechat_api_v3_key: false, has_wechat_serial_no: false, alipay_credential_mode: '', updated_at: '', created_at: '' }])
})

test('creates a payment config payload while keeping optional secret fields out when empty', () => {
  const form: PaymentConfigForm = { id: 'pay-1', operatorId: 'operator-1', gatewayType: 'wechat', accountName: 'Main', appId: 'wx-app', isEnabled: true, defaultPayMode: 'native', gatewayUrl: '', privateKey: '', publicKey: '', platformKey: '', configDataText: '{"mch_id":"mch-1","api_v3_key":"secret"}' }
  assert.deepEqual(createPaymentConfigPayload(form), { id: 'pay-1', operator_id: 'operator-1', gateway_type: 'wechat', account_name: 'Main', app_id: 'wx-app', is_enabled: true, default_pay_mode: 'native', config_data: { mch_id: 'mch-1', api_v3_key: 'secret' } })
})
