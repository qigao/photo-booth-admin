import assert from 'node:assert/strict'
import test from 'node:test'
import { legacyCapabilities } from '../src/legacyCapabilities'
import { homePathForRole, legacyNavigation, legacyNavigationForRole, pathAllowedForRole, showsDeviceOverviewForRole } from '../src/legacyRoutes'

test('legacy admin capability inventory covers the new design surface', () => {
  const keys = new Set(legacyCapabilities.map(capability => capability.key))
  for (const key of [
    'dealer-home',
    'devices',
    'locations',
    'device-lifecycle',
    'mqtt-activity',
    'orders',
    'customer-print-settings',
    'service',
    'events',
    'operations',
    'supplies',
    'configuration',
    'settlements',
    'members',
    'audit',
    'platform',
    'analytics',
  ]) {
    assert.equal(keys.has(key), true, `missing legacy capability: ${key}`)
  }
})

test('legacy capabilities retain the source route and API ownership', () => {
  const devices = legacyCapabilities.find(capability => capability.key === 'devices')
  assert.deepEqual(devices, {
    key: 'devices',
    label: '设备管理',
    group: '设备运行',
    sourceRoute: '/devices',
    apiOwner: 'go-backend',
  })
})

test('legacy navigation keeps the product order and canonical paths', () => {
  assert.deepEqual(
    legacyNavigation.map(item => item.path),
    ['/', '/analytics', '/settlements', '/bookings', '/configuration', '/payment-settings', '/service-health', '/service', '/supplies', '/operations', '/devices', '/device-models', '/software-packages', '/locations', '/members', '/platform', '/audit', '/field-bindings', '/permissions', '/alert-rules', '/mqtt/activity', '/events'],
  )
})

test('legacy navigation applies the Go role visibility boundary', () => {
  assert.deepEqual(legacyNavigationForRole('accountant').map(item => item.path), ['/', '/analytics', '/settlements'])
  assert.deepEqual(legacyNavigationForRole('printer_store').map(item => item.path), ['/bookings'])
  assert.deepEqual(legacyNavigationForRole('user').map(item => item.path), ['/bookings'])
  assert.equal(legacyNavigationForRole('admin').some(item => item.path === '/platform'), false)
  assert.equal(legacyNavigationForRole('super_admin').some(item => item.path === '/platform'), true)
  assert.equal(legacyNavigationForRole('super_admin').some(item => item.path === '/members'), true)
  assert.equal(legacyNavigationForRole('super_admin').some(item => item.path === '/bookings'), false)
  assert.equal(legacyNavigationForRole('super_admin').some(item => item.path === '/mqtt/activity'), false)
  assert.equal(legacyNavigationForRole('super_admin').some(item => item.path === '/events'), false)
  assert.deepEqual(legacyNavigationForRole('').map(item => item.path), [])
})

test('role home paths lead every account to useful work', () => {
  assert.equal(homePathForRole('user'), '/bookings')
  assert.equal(homePathForRole('printer_store'), '/bookings')
  assert.equal(homePathForRole('admin'), '/')
  assert.equal(homePathForRole('accountant'), '/')
  assert.equal(homePathForRole('super_admin'), '/platform')
})

test('direct routes use the same role boundary as navigation', () => {
  assert.equal(pathAllowedForRole('/configuration', 'accountant'), false)
  assert.equal(pathAllowedForRole('/payment-settings', 'admin'), true)
  assert.equal(legacyNavigationForRole('admin').find(item => item.path === '/payment-settings')?.label, '支付设定')
  for (const role of ['super_admin', 'accountant', 'user', 'printer_store', '']) {
    assert.equal(pathAllowedForRole('/payment-settings', role), false)
    assert.equal(legacyNavigationForRole(role).some(item => item.path === '/payment-settings'), false)
  }
  assert.equal(pathAllowedForRole('/settlements', 'accountant'), true)
  assert.equal(pathAllowedForRole('/bookings/order-1', 'user'), true)
  assert.equal(pathAllowedForRole('/', 'user'), false)
  assert.equal(pathAllowedForRole('/devices/device-1/data', 'admin'), true)
  assert.equal(pathAllowedForRole('/analytics?operator_id=dealer-a&device_id=device-1', 'super_admin'), true)
  assert.equal(pathAllowedForRole('/devices/device-1/data?operator_id=dealer-a', 'super_admin'), true)
  assert.equal(pathAllowedForRole('/devices/device-1/data', 'user'), false)
  assert.equal(pathAllowedForRole('/bookings/order-1', 'super_admin'), false)
  assert.equal(pathAllowedForRole('/members', 'super_admin'), true)
  assert.equal(pathAllowedForRole('/device-models', 'admin'), false)
  assert.equal(pathAllowedForRole('/device-models', 'super_admin'), true)
  assert.equal(pathAllowedForRole('/software-packages', 'admin'), true)
  assert.equal(pathAllowedForRole('/device-management/packages', 'super_admin'), true)
  assert.equal(pathAllowedForRole('/device-management/packages', 'user'), false)
  assert.equal(pathAllowedForRole('/device-management/pricing', 'admin'), true)
  assert.equal(pathAllowedForRole('/device-management/pricing', 'super_admin'), false)
  assert.equal(pathAllowedForRole('/mqtt/activity', 'admin'), true)
  assert.equal(pathAllowedForRole('/service-health', 'admin'), false)
  assert.equal(pathAllowedForRole('/service-health', 'super_admin'), true)
  for (const path of ['/photos', '/photo-delivery', '/images']) {
    for (const role of ['admin', 'super_admin', 'user', 'printer_store', 'accountant']) assert.equal(pathAllowedForRole(path, role), false)
  }
})

test('dashboard only shows fleet panels to roles that can act on devices', () => {
  assert.equal(showsDeviceOverviewForRole('admin'), true)
  assert.equal(showsDeviceOverviewForRole('super_admin'), false)
  assert.equal(showsDeviceOverviewForRole('accountant'), false)
  assert.equal(showsDeviceOverviewForRole('user'), false)
})
