import assert from 'node:assert/strict'
import { test } from 'node:test'
import { routeForPath } from '../src/routes'

test('maps browser paths to the supported SPA sections', () => {
  assert.equal(routeForPath('/'), 'dashboard')
  assert.equal(routeForPath('/images'), 'images')
  assert.equal(routeForPath('/orders'), 'orders')
  assert.equal(routeForPath('/users'), 'users')
  assert.equal(routeForPath('/settings'), 'settings')
  assert.equal(routeForPath('/analytics'), 'analytics')
  assert.equal(routeForPath('/unknown'), 'dashboard')
})
