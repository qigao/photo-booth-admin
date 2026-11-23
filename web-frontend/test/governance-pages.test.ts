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
  const alerts = renderToStaticMarkup(createElement(AlertRulesPage, props))
  assert.match(permissions, /权限矩阵/)
  assert.doesNotMatch(permissions, /规则内容|alert-rules/)
  assert.match(alerts, /规则内容/)
  assert.doesNotMatch(alerts, /权限矩阵/)
})

test('both routes preserve administrator access boundaries', () => {
  for (const path of ['/permissions', '/alert-rules']) {
    assert.equal(pathAllowedForRole(path, 'admin'), true)
    for (const role of ['super_admin', 'user', 'printer_store', 'accountant', '']) assert.equal(pathAllowedForRole(path, role), false)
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
