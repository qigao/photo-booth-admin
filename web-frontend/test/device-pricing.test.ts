import assert from 'node:assert/strict'
import test from 'node:test'
import { buildDevicePriceRule, devicePricePlanId, devicePricingCommand, updateDevicePricePlan } from '../src/devicePricing'

test('device pricing uses independent plan identities and the MQTT dispatch contract', () => {
  assert.notEqual(devicePricePlanId('booth/a'), devicePricePlanId('booth%2Fa'))
  assert.deepEqual(devicePricingCommand('booth-1'), { type: 'config_update', payload: { config_scope: 'pricing', scope: 'pricing', active_plan: 'device/booth-1' } })
})

test('quantity discounts are sorted and include the undiscounted first quantity', () => {
  assert.deepEqual(buildDevicePriceRule(6.5, [{ min_quantity: 5, discount_rate: 0.8 }, { min_quantity: 3, discount_rate: 0.9 }], 'floor', 0.1), {
    price: 6.5, discount_rules: [{ min_quantity: 1, discount_rate: 1 }, { min_quantity: 3, discount_rate: 0.9 }, { min_quantity: 5, discount_rate: 0.8 }], rounding: { mode: 'floor', unit: 0.1 },
  })
})

test('invalid device price conditions fail before persistence or dispatch', () => {
  for (const price of [0, -1, NaN, Infinity]) assert.throws(() => buildDevicePriceRule(price, [], 'none', 1))
  for (const min_quantity of [0, 1.5]) assert.throws(() => buildDevicePriceRule(5, [{ min_quantity, discount_rate: 1 }], 'none', 1))
  for (const discount_rate of [0, 1.1, NaN]) assert.throws(() => buildDevicePriceRule(5, [{ min_quantity: 1, discount_rate }], 'none', 1))
  assert.throws(() => buildDevicePriceRule(5, [{ min_quantity: 3, discount_rate: 0.8 }, { min_quantity: 3, discount_rate: 0.9 }], 'none', 1))
  assert.throws(() => buildDevicePriceRule(5, [], 'floor', 0))
})

test('editing one currency preserves other saved currencies without mutation', () => {
  const usd = buildDevicePriceRule(2, [], 'none', 1)
  const previous = { note: 'device', currencies: { USD: usd } }
  const next = updateDevicePricePlan(previous, 'CNY', buildDevicePriceRule(5, [], 'none', 1), 'name')
  assert.equal(next.currencies.USD, usd)
  assert.equal(next.currencies.CNY.price, 5)
  assert.deepEqual(Object.keys(previous.currencies), ['USD'])
  assert.throws(() => updateDevicePricePlan(previous, 'CN', usd, 'name'))
})
