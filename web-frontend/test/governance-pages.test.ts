import assert from 'node:assert/strict'
import test from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { PermissionsPage } from '../src/PermissionsPage'
import { AlertRulesPage } from '../src/AlertRulesPage'
import type { ApiClient } from '../src/api'
import { pathAllowedForRole } from '../src/legacyRoutes'

test('permissions and alert rules render separate workspaces', () => {
  const props = { client: {} as ApiClient, isPlatformAdmin: false }
  const permissions = renderToStaticMarkup(createElement(PermissionsPage, props))
  const alerts = renderToStaticMarkup(createElement(AlertRulesPage, { client: props.client }))
  assert.match(permissions, /权限矩阵/)
  assert.doesNotMatch(permissions, /规则内容|alert-rules/)
  assert.match(alerts, /新增规则/)
  assert.doesNotMatch(alerts, /权限矩阵/)
})

test('operators manage permissions and platform administrators manage alert rules', () => {
  assert.equal(pathAllowedForRole('/permissions', 'admin'), true)
  assert.equal(pathAllowedForRole('/permissions', 'super_admin'), false)
  assert.equal(pathAllowedForRole('/alert-rules', 'super_admin'), true)
  assert.equal(pathAllowedForRole('/alert-rules', 'admin'), false)
  for (const role of ['user', 'printer_store', 'accountant', '']) {
    assert.equal(pathAllowedForRole('/permissions', role), false)
    assert.equal(pathAllowedForRole('/alert-rules', role), false)
  }
})

test('service checks and their previous settings URLs are visible only to super administrators', () => {
  for (const path of ['/acl-settings', '/service-health', '/mqtt-settings', '/storage-settings']) {
    assert.equal(pathAllowedForRole(path, 'super_admin'), true)
    for (const role of ['admin', 'operations', 'user', 'printer_store', 'accountant', '']) {
      assert.equal(pathAllowedForRole(path, role), false)
    }
  }
})
