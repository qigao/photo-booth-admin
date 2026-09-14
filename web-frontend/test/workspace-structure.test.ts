import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { createElement, type ComponentType } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { AuditPage } from '../src/AuditPage'
import { ConfigurationPage } from '../src/ConfigurationPage'
import { PhotoDeliveryPage } from '../src/PhotoDeliveryPage'
import { SettingsPage } from '../src/SettingsPage'
import { SettlementsPage } from '../src/SettlementsPage'

const client = {
  get: async () => ({}),
  post: async () => ({}),
  put: async () => ({}),
  patch: async () => ({}),
}

test('photo delivery does not expose retention policy controlled by object storage', () => {
  const markup = renderToStaticMarkup(createElement(PhotoDeliveryPage, {
    client: client as never,
    canRead: true,
    canManage: true,
    isPlatformAdmin: false,
  }))

  assert.doesNotMatch(markup, /保留策略|保留期限|挂起保护|清理照片/)
  assert.doesNotMatch(markup, /photo-delivery\/policy|\/hold|\/cleanup/)
})

test('settlement bills and difference cases are separated into workspace tabs', () => {
  const markup = renderToStaticMarkup(createElement(SettlementsPage, {
    client: client as never,
    canRead: true,
    isPlatformAdmin: false,
  }))

  assert.match(markup, /role="tablist" aria-label="结算工作区"/)
  assert.match(markup, />结算账单</)
  assert.match(markup, />差异案件</)
  assert.equal((markup.match(/role="tabpanel"/g) ?? []).length, 1)

  const source = readFileSync(new URL('../src/SettlementsPage.tsx', import.meta.url), 'utf8')
  assert.ok(source.indexOf('settlement-filters') < source.indexOf('<WorkspaceTabs'), 'shared settlement filters must remain visible above the tabs')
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

test('complex detail dialogs paginate each independent collection', () => {
  const configuration = readFileSync(new URL('../src/ConfigurationPage.tsx', import.meta.url), 'utf8')
  const operations = readFileSync(new URL('../src/OperationsPage.tsx', import.meta.url), 'utf8')
  const settlements = readFileSync(new URL('../src/SettlementsPage.tsx', import.meta.url), 'utf8')

  assert.match(configuration, /label="受影响设备分页"/)
  assert.match(configuration, /devices_page_size/)
  assert.match(operations, /label="工单处理历史分页"/)
  assert.match(operations, /label="工单附件分页"/)
  assert.match(operations, /history_page_size/)
  assert.match(operations, /attachments_page_size/)
  assert.match(settlements, /settlements\/bills\/\$\{encodeURIComponent\(bill\.id\)\}/)
  assert.match(settlements, /entries_page_size/)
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

test('overview loads all map devices separately from devices with recent sales', () => {
  const source = readFileSync(new URL('../src/App.tsx', import.meta.url), 'utf8')

  assert.match(source, /recent_sales_minutes=30/)
  assert.match(source, /mapStations/)
  assert.match(source, /recentSalesStations/)
  assert.match(source, /<StationMap stations=\{mapStations\} events=\{state\.messages\}/)
  assert.match(source, /<LocationsPage[^>]*events=\{state\.messages\}/)
  assert.match(source, /label="实时地图"/)
  assert.match(source, /label="经营分析"/)
  assert.match(source, />最近交易的机器</)
  assert.match(source, /recentSales/)
  assert.match(source, /stationActivityRecords/)
})

test('platform operator scope is selected once in the global workspace switcher', () => {
  const app = ['App.tsx', 'SidebarAccountPanel.tsx']
    .map(file => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8'))
    .join('\n')
  const pageSources = [
    'AlertBar.tsx', 'AnalyticsPage.tsx', 'ConfigurationPage.tsx', 'DealerOverviewPage.tsx', 'DevicesPage.tsx',
    'LocationsPage.tsx', 'OperationsPage.tsx', 'OrdersPage.tsx', 'PhotoDeliveryPage.tsx', 'ServicePage.tsx',
    'SettingsPage.tsx', 'SettlementsPage.tsx', 'SuppliesPage.tsx',
  ].map(file => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8')).join('\n')

  assert.match(app, /当前运营商/)
  assert.match(app, />全部运营商</)
  assert.doesNotMatch(pageSources, /查看运营商数据|请选择数据范围|选择数据范围/)
})

test('platform sidebar account footer groups operator scope with the signed-in user and logout', async () => {
  const sidebarModule = await import('../src/SidebarAccountPanel').catch(() => ({} as Record<string, unknown>))
  const SidebarAccountPanel = (sidebarModule as Record<string, unknown>).SidebarAccountPanel
  if (typeof SidebarAccountPanel !== 'function') assert.fail('SidebarAccountPanel is not implemented')

  const markup = renderToStaticMarkup(createElement(SidebarAccountPanel as ComponentType<{
    apiBaseUrl: string
    displayUsername: string
    roleLabel: string
    isPlatformAdmin: boolean
    operators: Array<{ id: string; name: string }>
    selectedOperatorId: string
    operatorLoading: boolean
    onOperatorChange: (operatorId: string) => void
  }>, {
    apiBaseUrl: '/gateway',
    displayUsername: 'platform-admin',
    roleLabel: '平台管理员',
    isPlatformAdmin: true,
    operators: [{ id: 'south', name: '华南' }],
    selectedOperatorId: 'south',
    operatorLoading: false,
    onOperatorChange: () => undefined,
  }))

  assert.match(markup, /class="sidebar-scope-switcher"/)
  assert.match(markup, /<select[^>]*aria-label="切换当前运营商"/)
  assert.match(markup, />华南<\/option>/)
  assert.doesNotMatch(markup, /平台治理工作区/)
  assert.ok(markup.indexOf('sidebar-scope-switcher') < markup.indexOf('class="profile"'))
  assert.ok(markup.indexOf('platform-admin') < markup.indexOf('退出登录'))
})

test('product UI does not expose implementation migration language', () => {
  const sources = ['App.tsx', 'OperatorsPage.tsx', 'OperationsPage.tsx']
    .map(file => readFileSync(new URL(`../src/${file}`, import.meta.url), 'utf8'))
    .join('\n')

  assert.doesNotMatch(sources, /LEGACY ADMIN SURFACE|迁移中|按 legacy admin|兼容 legacy|状态流转遵循 legacy/)
})
