import assert from 'node:assert/strict'
import { test } from 'node:test'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { AuditPage } from '../src/AuditPage'
import { ConfigurationPage } from '../src/ConfigurationPage'
import { PhotoDeliveryPage } from '../src/PhotoDeliveryPage'
import { SettingsPage } from '../src/SettingsPage'

const client = {
  get: async () => ({}),
  post: async () => ({}),
  put: async () => ({}),
  patch: async () => ({}),
}

test('photo retention policy is launched as a task instead of filling the list page', () => {
  const markup = renderToStaticMarkup(createElement(PhotoDeliveryPage, {
    client: client as never,
    canRead: true,
    canManage: true,
    isPlatformAdmin: false,
  }))

  assert.match(markup, />编辑保留策略</)
  assert.doesNotMatch(markup, /class="settings-form photo-retention-policy"/)
})

test('configuration separates drafts, deployments, versions and payments with workspace tabs', () => {
  const markup = renderToStaticMarkup(createElement(ConfigurationPage, {
    client: client as never,
    canManage: true,
    isPlatformAdmin: true,
  }))

  assert.match(markup, /role="tablist" aria-label="配置工作区"/)
  for (const label of ['配置草稿', '设备下发', '版本记录', '支付与定价']) assert.match(markup, new RegExp(`>${label}<`))
})

test('audit query controls use a compact disclosure instead of an expanded page-filling header', () => {
  const markup = renderToStaticMarkup(createElement(AuditPage, {
    client: client as never,
    canRead: true,
  }))

  assert.match(markup, /<details[^>]*class="audit-filter-disclosure"/)
  assert.match(markup, /<summary[^>]*>筛选记录/)
  assert.match(markup, />共 0 条</)
})

test('operator settings keeps its summary on the page and edits in a task dialog', () => {
  const markup = renderToStaticMarkup(createElement(SettingsPage, {
    client: client as never,
    canRead: true,
    isPlatformAdmin: false,
  }))

  assert.match(markup, />编辑设置</)
  assert.doesNotMatch(markup, /<form class="settings-form"/)
})
