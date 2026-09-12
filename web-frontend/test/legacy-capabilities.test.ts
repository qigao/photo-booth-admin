import assert from 'node:assert/strict'
import test from 'node:test'
import { legacyCapabilities } from '../src/legacyCapabilities'
import { legacyNavigation, legacyNavigationForRole } from '../src/legacyRoutes'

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
    'photo-delivery',
    'service',
    'photos',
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
    label: '设备',
    group: '设备与运行',
    sourceRoute: '/devices',
    apiOwner: 'go-backend',
  })
})

test('legacy navigation keeps the product order and canonical paths', () => {
  assert.deepEqual(
    legacyNavigation.map(item => item.path),
    ['/', '/analytics', '/settlements', '/bookings', '/configuration', '/service', '/supplies', '/operations', '/devices', '/locations', '/photo-delivery', '/photos', '/members', '/platform', '/audit'],
  )
})

test('legacy navigation applies the Go role visibility boundary', () => {
  assert.deepEqual(legacyNavigationForRole('accountant').map(item => item.path), ['/', '/analytics', '/settlements'])
  assert.deepEqual(legacyNavigationForRole('printer_store').map(item => item.path), ['/', '/bookings'])
  assert.deepEqual(legacyNavigationForRole('user').map(item => item.path), ['/', '/bookings', '/photos'])
  assert.equal(legacyNavigationForRole('admin').some(item => item.path === '/platform'), false)
  assert.equal(legacyNavigationForRole('super_admin').some(item => item.path === '/platform'), true)
  assert.deepEqual(legacyNavigationForRole('').map(item => item.path), [])
})
