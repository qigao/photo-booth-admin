import assert from 'node:assert/strict'
import { test } from 'node:test'
import { deviceReleasePath, internalNavigationPath, nestedDeviceId, nestedOrderId, routeForPath } from '../src/routes'

test('maps browser paths to the supported SPA sections', () => {
  assert.equal(routeForPath('/'), 'dashboard')
  assert.equal(routeForPath('/login'), 'login')
  assert.equal(routeForPath('/orders'), 'orders')
  assert.equal(routeForPath('/users'), 'users')
  assert.equal(routeForPath('/settings'), 'settings')
  assert.equal(routeForPath('/analytics'), 'analytics')
  assert.equal(routeForPath('/dealer'), 'dealer')
  assert.equal(routeForPath('/devices'), 'devices')
  assert.equal(routeForPath('/devices/device-a/lifecycle'), 'device-lifecycle')
  assert.equal(routeForPath('/devices/device-a/maintenance#station-operations-title'), 'device-maintenance')
  assert.equal(routeForPath('/devices/device-a/data'), 'device-data')
  assert.equal(routeForPath('/devices/device-a/supplies'), 'supplies')
  assert.equal(routeForPath('/locations'), 'locations')
  assert.equal(routeForPath('/mqtt/activity'), 'mqtt-activity')
  assert.equal(routeForPath('/bookings'), 'orders')
  assert.equal(routeForPath('/devices/device-a/print-settings'), 'customer-print-settings')
  assert.equal(routeForPath('/service'), 'service')
  assert.equal(routeForPath('/events/panel/alerts'), 'events')
  assert.equal(routeForPath('/operations'), 'operations')
  assert.equal(routeForPath('/supplies'), 'supplies')
  assert.equal(routeForPath('/configuration'), 'configuration')
  assert.equal(routeForPath('/device-management/pricing'), 'configuration')
  assert.equal(routeForPath('/software-packages'), 'software-packages')
  assert.equal(routeForPath('/device-management/packages'), 'software-packages')
  assert.equal(routeForPath('/payment-settings'), 'payment-settings')
  assert.equal(routeForPath('/settlements'), 'settlements')
  assert.equal(routeForPath('/members'), 'members')
  assert.equal(routeForPath('/audit'), 'audit')
  assert.equal(routeForPath('/platform'), 'platform')
  assert.equal(routeForPath('/unknown'), 'dashboard')
  assert.equal(routeForPath('/photos'), 'dashboard')
  assert.equal(routeForPath('/photo-delivery'), 'dashboard')
  assert.equal(routeForPath('/images'), 'dashboard')
})

test('release links preserve the selected ZIP while opening the device list or a device', () => {
  assert.equal(deviceReleasePath('/devices', 'package?id', 'booth'), '/devices?package_id=package%3Fid&model=booth')
  assert.equal(deviceReleasePath('/devices/booth-a', 'package?id'), '/devices/booth-a?package_id=package%3Fid')
})

test('extracts the device id from nested device pages', () => {
  assert.equal(nestedDeviceId('/devices/booth-1'), 'booth-1')
  assert.equal(nestedDeviceId('/devices/booth%2F1/supplies'), 'booth/1')
  assert.equal(nestedDeviceId('/devices/%E0%A4%A/data'), '')
  assert.equal(nestedDeviceId('/devices'), '')
  assert.equal(nestedDeviceId('/supplies'), '')
})

test('extracts order ids safely from bookings and orders pages', () => {
  assert.equal(nestedOrderId('/bookings/order-1'), 'order-1')
  assert.equal(nestedOrderId('/orders/order%2F1'), 'order/1')
  assert.equal(nestedOrderId('/bookings/%E0%A4%A'), '')
  assert.equal(nestedOrderId('/bookings'), '')
  assert.equal(nestedOrderId('/devices/order-1'), '')
})


test('query parameters and fragments preserve the requested page', () => {
  for (const path of ['/bookings', '/operations', '/settlements', '/devices', '/configuration', '/payment-settings', '/analytics']) {
    for (const suffix of ['?operator_id=operator-a', '#details', '?ticket=ticket-1#history']) {
      assert.equal(routeForPath(`${path}${suffix}`), routeForPath(path), `${path}${suffix}`)
    }
  }
  assert.equal(routeForPath('/devices/device-a?return_to=/data'), 'devices')
  assert.equal(routeForPath('/devices/device-a/print-settings?operator_id=a'), 'customer-print-settings')
})


test('internal links retain filters while external, download endpoints and in-page anchors stay native', () => {
  const current = 'https://admin.example/analytics'
  assert.equal(internalNavigationPath('/settlements?currency=CNY&source=channel', current), '/settlements?currency=CNY&source=channel')
  assert.equal(internalNavigationPath('/bookings/order-1', current), '/bookings/order-1')
  assert.equal(internalNavigationPath('#main-content', current), null)
  assert.equal(internalNavigationPath('https://external.example/settlements', current), null)
  assert.equal(internalNavigationPath('/gateway/v1/photos/download', current), null)
  assert.equal(internalNavigationPath('/photos', current), null)
  assert.equal(internalNavigationPath('mailto:support@example.com', current), null)
})
