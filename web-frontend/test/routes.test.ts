import assert from 'node:assert/strict'
import { test } from 'node:test'
import { nestedDeviceId, nestedOrderId, routeForPath } from '../src/routes'

test('maps browser paths to the supported SPA sections', () => {
  assert.equal(routeForPath('/'), 'dashboard')
  assert.equal(routeForPath('/images'), 'images')
  assert.equal(routeForPath('/orders'), 'orders')
  assert.equal(routeForPath('/users'), 'users')
  assert.equal(routeForPath('/settings'), 'settings')
  assert.equal(routeForPath('/analytics'), 'analytics')
  assert.equal(routeForPath('/dealer'), 'dealer')
  assert.equal(routeForPath('/devices'), 'devices')
  assert.equal(routeForPath('/devices/device-a/lifecycle'), 'device-lifecycle')
  assert.equal(routeForPath('/devices/device-a/data'), 'device-data')
  assert.equal(routeForPath('/devices/device-a/supplies'), 'supplies')
  assert.equal(routeForPath('/locations'), 'locations')
  assert.equal(routeForPath('/mqtt/activity'), 'mqtt-activity')
  assert.equal(routeForPath('/bookings'), 'orders')
  assert.equal(routeForPath('/devices/device-a/print-settings'), 'customer-print-settings')
  assert.equal(routeForPath('/photo-delivery'), 'photo-delivery')
  assert.equal(routeForPath('/service'), 'service')
  assert.equal(routeForPath('/photos'), 'photos')
  assert.equal(routeForPath('/events/panel/alerts'), 'events')
  assert.equal(routeForPath('/operations'), 'operations')
  assert.equal(routeForPath('/supplies'), 'supplies')
  assert.equal(routeForPath('/configuration'), 'configuration')
  assert.equal(routeForPath('/settlements'), 'settlements')
  assert.equal(routeForPath('/members'), 'members')
  assert.equal(routeForPath('/audit'), 'audit')
  assert.equal(routeForPath('/platform'), 'platform')
  assert.equal(routeForPath('/unknown'), 'dashboard')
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
