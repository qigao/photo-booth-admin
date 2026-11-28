import assert from 'node:assert/strict'
import { mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import { chromium } from 'playwright-core'

const baseUrl = process.env.UI_REVIEW_URL || 'http://127.0.0.1:4178'
const outputDir = join(process.env.TEMP || process.cwd(), 'frame-admin-ui-review')
const [focus, ...extraArgs] = process.argv.slice(2)
assert.ok(!extraArgs.length && (focus === undefined || ['--station-history', '--software-upload', '--admin-settings'].includes(focus)))
await mkdir(outputDir, { recursive: true })

const overview = {
  updated_at: '2026-09-14T04:00:00Z',
  period: 'day', currency: 'CNY', source: 'channel',
  finance: { gross_minor: 0, refund_minor: 0, net_minor: 0, paid_orders: 0, refunded_orders: 0 },
  devices: { online: 0, offline: 0, blocked: 0, unknown: 0, total: 0, serviceable: 0, known: 0 },
  trend: Array.from({ length: 24 }, (_, hour) => ({ label: `${String(hour).padStart(2, '0')}:00`, gross_minor: 0, refund_minor: 0 })),
  locations: [],
}

const commandOptions = (commands, overrides = {}) => ({
  can_manage: true, disabled: false, maintenance_enabled: true, mqtt_ready: true,
  capability_status: 'reported', commands, ...overrides,
})

const overviewStations = [
  { id: 'station-recent', name: '近半小时销售设备', serial: 'PB-RECENT', operator_id: 'operator-1', type: 'booth', location: '一楼大堂', latitude: 31.2304, longitude: 121.4737, status: 'active', last_seen: '2026-09-14T04:00:00Z', mqtt_status: { category: 'runtime', event_type: 'device.ready', status: 'ready', message: '设备就绪', observed_at: '2026-09-14T04:00:00Z' }, recent_sales: [{ currency: 'CNY', amount: 28.5, order_count: 2, print_copies: 5 }] },
  { id: 'station-quiet', name: '无近期销售设备', serial: 'PB-QUIET', operator_id: 'operator-1', type: 'booth', location: '二楼展厅', latitude: 31.235, longitude: 121.48, status: 'maintenance', last_seen: '2026-09-14T03:30:00Z', mqtt_status: { category: 'runtime', event_type: 'printer.warning', status: 'warning', message: '打印纸余量偏低', observed_at: '2026-09-14T03:30:00Z' } },
]

const operationReview = {
  alerts: [],
  tickets: [{ id: 'ticket-1', location_id: 'lobby', location_name: '一楼大堂', device_id: 'station-1', device_name: '大堂拍照机', source: 'device', title: '打印机卡纸', description: '请检查打印机进纸路径。', status: 'open', created_at: '2026-09-14T04:00:00Z', updated_at: '2026-09-14T04:00:00Z' }],
  stations: [{ id: 'station-1', name: '大堂拍照机', serial: 'PB-001', operator_id: 'operator-1', type: 'booth', location: '一楼大堂', status: 'online' }],
  assignees: [{ id: 'admin-1', username: 'admin_review', role: 'admin' }],
  settings: [{ operator_id: 'operator-1', location_id: '一楼大堂', delay_seconds: 30, recovery_seconds: 10, escalation_seconds: 900, reminder_seconds: 300 }],
  notifications: [], unread_notifications: 0, notification_page: 1, notification_page_size: 100, notification_total: 0,
}

const configurationReview = {
  source: 'device',
  drafts: [{ id: 'draft-1', operator_id: 'operator-1', location_id: null, scope_key: 'default', source: 'device', config: { currency: 'CNY', packages: [] }, revision: 1, reason: '初始配置', inherit: false }],
  versions: [], bindings: [], deployments: [],
  devices: [{ id: 'station-1', name: '大堂拍照机', location: '一楼大堂', serial: 'PB-001', status: 'online' }],
}

const settlementReview = {
  bills: [], total: 0, page: 1, page_size: 20,
  cases: [{ id: 'case-1', location_id: '一楼大堂', order_id: '', source: 'channel', currency: 'CNY', type: 'amount_difference', description: '金额需要核对', status: 'open', opened_by: 'admin-1', created_at: '2026-09-14T04:00:00Z' }],
}

const serviceReview = {
  source: 'device', locations: [{ id: 'lobby', name: '一楼大堂' }], device_total: 1, total: 0, requests: [], warranty_history: [],
  devices: [{ device_id: 'station-1', device_name: '大堂拍照机', device_serial: 'PB-001', location_id: 'lobby', location_name: '一楼大堂', model: 'booth', source: 'device', current: true, custody_id: 'custody-1', warranty: null, warranty_status: 'unknown', ticket_links: [], ticket_candidates: [] }],
}

const suppliesReview = {
  source: 'device', view: 'devices', page: 1, page_size: 25, contract_note: '', locations: [{ id: 'lobby', name: '一楼大堂' }], models: ['booth'], inventory: [], profiles: [], history: [],
  devices: [{ operator_id: 'operator-1', device_id: 'station-1', device_name: '大堂拍照机', device_serial: 'PB-001', location_id: 'lobby', location_name: '一楼大堂', model: 'booth', source: 'device', profile: null, load_id: 'load-1', load_revision: 1, paper_remaining: 80, ribbon_remaining: 70, available_copies: 70, observed_at: '2026-09-14T04:00:00Z', provenance: 'manual', confidence: 'manual', low: false }],
  summary: { total: 1, low: 0, uncertain: 0, unknown: 0 },
  workspace: { devices: { total: 1, page: 1, page_size: 25, pages: 1 }, stock: { total: 0, page: 1, page_size: 25, pages: 0 }, history: { total: 0, page: 1, page_size: 25, pages: 0 }, models: { total: 0, page: 1, page_size: 25, pages: 0 } },
}

const auditReview = {
  logs: [{ id: 'audit-1', user_id: 'platform-1', user_email: 'platform_review', action: 'operator.inspect', resource: 'operator-1', status: 'success', created_at: '2026-09-14T04:00:00Z' }],
  total: 1, page: 1, page_size: 20,
}

function stationHistoryReview(range) {
  const [count, step] = { '1h': [60, 60], '24h': [96, 900], '7d': [84, 7200] }[range]
  const to = 1789358400
  const from = to - count * step
  const buckets = Array.from({ length: count }, (_, index) => ({
    from: from + index * step, online_seconds: index > 12 ? step : 0,
    offline_seconds: index >= 6 && index <= 12 ? step : 0, unknown_seconds: index < 6 ? step : 0,
    cpu_percent: index <= 12 ? null : 30 + index % 10,
    memory_used_percent: index <= 12 ? null : 40 + index % 20,
    disk_used_percent: index <= 12 ? null : 50,
  }))
  return {
    from, to, step_seconds: step, buckets,
    summary: { online_seconds: (count - 13) * step, offline_seconds: 7 * step, unknown_seconds: 6 * step },
    events: [{ id: 'restart-result', at: from + 18 * step, kind: 'command', name: 'os.restart', status: 'succeeded', completion_basis: 'windows_restart_request' }],
  }
}

function responseFor(pathname, role, searchParams = new URLSearchParams()) {
  if (pathname.endsWith('/auth/me')) return { id: `${role}-1`, username: `${role}_review`, role, operator_id: role === 'super_admin' ? '' : 'operator-1' }
  if (pathname.endsWith('/operator/distributors')) return { operators: [{ id: 'operator-1', name: '演示运营商', slug: 'demo', region_id: 'cn-east', group_id: 'default', subscription_status: 'active', billing_plan: 'starter', user_count: 2, station_count: 0 }] }
  if (pathname.endsWith('/operator/stations')) return { stations: searchParams.has('recent_sales_minutes') ? overviewStations.slice(0, 1) : overviewStations }
  if (pathname.endsWith('/operator/stations/station-history')) return { id: 'station-history', name: '测试拍照机', serial: 'PB-HISTORY', status: 'online' }
  if (pathname.endsWith('/operator/stations/station-history/maintenance')) return { status: 'online', commands: { 'os.status': [] }, can_manage: true, operations: [], faults: [], packages: [] }
  if (pathname.endsWith('/operator/stations/station-history/maintenance/history')) return stationHistoryReview(searchParams.get('range'))
  if (pathname.endsWith('/operator/device-models') || pathname.endsWith('/operator/stations/models')) return { items: [{ code: 'booth', name: 'Booth', description: '', enabled: true }] }
  if (pathname.endsWith('/operator/stations/locations')) return { locations: ['一楼大堂', '二楼展厅'] }
  if (pathname.endsWith('/operator/operations')) return operationReview
  if (pathname.endsWith('/operator/configuration')) return configurationReview
  if (pathname.endsWith('/operator/configuration/drafts')) return configurationReview.drafts[0]
  if (pathname.endsWith('/operator/configuration/drafts/draft-1/preview')) return { draft: configurationReview.drafts[0], before: null, after: configurationReview.drafts[0].config, expected_version_id: null, devices: configurationReview.devices }
  if (pathname.endsWith('/operator/settlements')) return settlementReview
  if (pathname.endsWith('/operator/service')) return serviceReview
  if (pathname.endsWith('/operator/supplies')) return suppliesReview
  if (pathname.endsWith('/operator/settings')) return { id: 'operator-1', name: '演示运营商', description: '界面评审数据', site_title: '演示影像站', brand_color: '#2f5d50', logo_url: '', favicon_url: '', support_email: 'support@example.test', website_url: 'https://example.test' }
  if (pathname.endsWith('/security/audit')) return auditReview
  if (pathname.endsWith('/auth/all-users')) return { users: [{ id: 'admin-1', username: 'admin_review', role: 'admin', operator_id: 'operator-1', created_at: '2026-09-14T04:00:00Z' }] }
  if (pathname.endsWith('/auth/dealer-overview')) return overview
  if (pathname.endsWith('/operator/operations/notifications')) return { notifications: [], total: 0, page: 1, page_size: 20, unread: 0 }
  if (pathname.endsWith('/orders')) return { orders: [], total: 0, page: 1, page_size: 20 }
  return {}
}

async function reviewedPage(browser, role, path, viewport, setup) {
  const context = await browser.newContext({ viewport })
  const page = await context.newPage()
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(responseFor(url.pathname, role, url.searchParams)) })
  })
  await page.routeWebSocket(/\/api\/v1\/(?:operator\/)?ws(?:\?.*)?$/, () => undefined)
  if (setup) await setup(page)
  await page.goto(`${baseUrl}${path}`)
  await page.locator('.page-intro h1').waitFor()
  return { context, page }
}

async function assertWorkspaceModal(page, name) {
  const dialog = page.getByRole('dialog', { name })
  await dialog.waitFor()
  assert.equal(await page.evaluate(element => element.matches(':modal'), await dialog.elementHandle()), true)
  const alignment = await dialog.evaluate(element => {
    const dialogRect = element.getBoundingClientRect()
    const workspaceRect = document.querySelector('.content-frame')?.getBoundingClientRect()
    if (!workspaceRect) return null
    return { dialogCenter: dialogRect.left + dialogRect.width / 2, workspaceCenter: workspaceRect.left + workspaceRect.width / 2 }
  })
  assert.ok(alignment)
  assert.ok(Math.abs(alignment.dialogCenter - alignment.workspaceCenter) <= 1, `${name} is not centered in the workspace: ${JSON.stringify(alignment)}`)
  return dialog
}

async function assertMobileModal(page, name) {
  const dialog = await assertWorkspaceModal(page, name)
  const geometry = await dialog.evaluate(element => {
    const bounds = element.getBoundingClientRect()
    const overflow = [...element.querySelectorAll('*')].map(child => {
      const rect = child.getBoundingClientRect()
      return { tag: child.tagName, className: child.className, left: Math.round(rect.left - bounds.left), right: Math.round(rect.right - bounds.right), width: Math.round(rect.width) }
    }).filter(item => item.left < 0 || item.right > 0).slice(0, 8)
    return { dialog: bounds.width, viewport: document.documentElement.clientWidth, scroll: element.scrollWidth, client: element.clientWidth, overflow }
  })
  assert.ok(geometry.dialog <= geometry.viewport, `mobile modal exceeds viewport: ${JSON.stringify({ name, ...geometry })}`)
  assert.ok(geometry.scroll <= geometry.client, `mobile modal has horizontal overflow: ${JSON.stringify({ name, ...geometry })}`)
  return dialog
}

const browser = await chromium.launch({ headless: true, executablePath: process.env.UI_REVIEW_CHROME })
try {
  if (!focus || focus === '--station-history') {
    const commands = []
    const operations = [
      { operation_id: 'boot-new', message_id: 'msg-boot-new', command_type: 'os.status', status: 'succeeded',
        created_at: '2026-09-14T04:00:00Z', result: { os_version: '10.0.26100', boot_id: 'boot-after' } },
      { operation_id: 'boot-old', message_id: 'msg-boot-old', command_type: 'os.status', status: 'succeeded',
        created_at: '2026-09-14T03:00:00Z', result: { os_version: '10.0.26100', boot_id: 'boot-before' } },
      { operation_id: 'app', message_id: 'msg-app', command_type: 'app.status', status: 'succeeded',
        created_at: '2026-09-14T04:00:00Z', result: { target: 'camera', state: 'running', pid: 1248 } },
      { operation_id: 'queue', message_id: 'msg-queue', command_type: 'printer.status', status: 'succeeded',
        created_at: '2026-09-14T04:00:00Z', result: { target: 'lobby', state: 'paused', job_count: 3 } },
    ]
    const options = commandOptions({
      'os.status': [], 'os.restart': [], 'os.shutdown': [], 'app.update': ['camera'],
      'app.status': ['camera'], 'app.restart': ['camera'], 'printer.status': ['lobby'], 'printer.start': ['lobby'],
    })
    const { context, page } = await reviewedPage(browser, 'admin', '/devices', { width: 390, height: 844 }, async page => {
      await page.route('**/api/v1/operator/stations?**', route => route.fulfill({ json: { stations: [
        { id: 'station-history', name: '测试拍照机', serial: 'PB-HISTORY', status: 'online', command_options: options },
      ] } }))
      await page.route('**/api/v1/operator/stations/station-history/maintenance', async route => {
        if (route.request().method() === 'POST') {
          const body = route.request().postDataJSON()
          assert.ok(body.request_key)
          commands.push(body.type)
          if (body.type === 'os.shutdown' || body.type === 'os.restart') {
            assert.equal(body.target, '')
            const basis = body.type === 'os.shutdown' ? 'windows_shutdown_request' : 'windows_restart_request'
            const result = { operation_id: body.type, message_id: `msg-${body.type}`, command_type: body.type,
              status: 'succeeded', created_at: stamp, result: { completion_basis: basis } }
            operations.unshift(result)
            await route.fulfill({ status: 202, json: result })
            return
          }
          assert.equal(body.type, 'app.update')
          assert.equal(body.target, 'camera')
          assert.equal(body.package_id, 'camera-release')
          await route.fulfill({ status: 202, json: { operation_id: 'release-operation', command_type: 'app.update', status: 'pending' } })
          return
        }
        await route.fulfill({ json: { status: commands.includes('os.shutdown') ? 'offline' : 'online',
          commands: { 'os.status': [], 'os.restart': [], 'os.shutdown': [], 'app.update': ['camera'],
            'app.status': ['camera'], 'app.restart': ['camera'], 'printer.status': ['lobby'], 'printer.start': ['lobby'] },
          can_manage: true,
          operations, faults: [], packages: [{ id: 'camera-release', name: 'camera.zip', version: '2.0', kind: 'app', target: 'camera', platform: 'windows-x64' },
            { id: 'manager-release', name: 'manager.zip', version: '2.0', kind: 'app', target: 'manager', platform: 'windows-x64' }] } })
      })
    })
    const stamp = '2026-09-14T04:00:00Z'
    await page.getByRole('link', { name: '设备数据' }).press('Enter')
    assert.equal(new URL(page.url()).pathname, '/devices/station-history/data')
    const records = page.getByRole('tablist', { name: '设备记录' })
    await page.getByRole('table', { name: '设备操作记录' }).getByRole('row', { name: /查询 Windows/ }).first().waitFor()
    assert.equal(await page.getByRole('tabpanel', { name: 'MQTT 上报记录' }).count(), 0)
    await records.getByRole('tab', { name: '操作记录' }).press('ArrowRight')
    await page.getByRole('tabpanel', { name: 'MQTT 上报记录' }).getByRole('textbox', { name: '事件类型' }).waitFor()
    assert.equal(await page.getByRole('table', { name: '设备操作记录' }).count(), 0)
    await records.getByRole('tab', { name: 'MQTT 上报记录' }).press('ArrowLeft')
    const panel = page.getByRole('region', { name: '运行历史' })
    const time = panel.getByRole('slider', { name: '查看时段' })
    await time.waitFor()
    assert.equal(await time.getAttribute('max'), '95')
    const result = panel.getByRole('button', { name: /Windows 已接受请求/ })
    await result.click()
    assert.equal(await time.inputValue(), '18')
    assert.equal(await time.evaluate(element => element === document.activeElement), true)
    await page.keyboard.press('ArrowLeft')
    assert.equal(await time.inputValue(), '17')
    assert.equal(await panel.locator('.station-history-metric strong').first().textContent(), '37.0%')
    await time.press('Home')
    assert.equal(await panel.locator('.station-history-metric strong').first().textContent(), '无采样')
    await panel.getByLabel('时间范围').selectOption('1h')
    await panel.locator('input[max="59"]').waitFor()
    await page.waitForFunction(() => {
      const charts = [...document.querySelectorAll('.station-history canvas')]
      return charts.length === 3 && charts.every(canvas => {
        const pixels = canvas.getContext('2d').getImageData(0, 0, canvas.width, canvas.height).data
        return pixels.some((value, index) => index % 4 === 3 && value !== 0)
      })
    })
    const widths = await panel.evaluate(element => ({ scroll: element.scrollWidth, client: element.clientWidth }))
    assert.ok(widths.scroll <= widths.client, `station history exceeds the mobile panel: ${JSON.stringify(widths)}`)
    await panel.screenshot({ path: join(outputDir, 'station-history-mobile.png') })
    await panel.getByLabel('时间范围').selectOption('7d')
    await panel.locator('input[max="83"]').waitFor()
    await page.getByRole('link', { name: '机器运维' }).press('Enter')
    assert.equal(new URL(page.url()).pathname, '/devices/station-history/maintenance')
    await panel.waitFor({ state: 'detached' })
    const maintenance = page.getByRole('region', { name: '机器运维' })
    const windows = maintenance.getByRole('tabpanel', { name: 'Windows' })
    await windows.getByText('boot-after', { exact: true }).waitFor()
    await windows.getByText('boot-before', { exact: true }).waitFor()
    const tabs = maintenance.getByRole('tablist')
    await tabs.getByRole('tab', { name: 'Windows' }).press('ArrowRight')
    const apps = maintenance.getByRole('tabpanel', { name: '应用' })
    await apps.getByRole('row', { name: /camera 运行中 1248/ }).waitFor()
    assert.equal(await tabs.getByRole('tab', { name: '应用' }).evaluate(element => element === document.activeElement), true)
    await tabs.getByRole('tab', { name: '应用' }).press('ArrowRight')
    const printer = maintenance.getByRole('tabpanel', { name: '打印' })
    await printer.getByRole('row', { name: /lobby 已暂停 3/ }).waitFor()
    assert.equal(commands.length, 0)
    assert.equal(await maintenance.getByRole('button', { name: '核对并下发' }).count(), 0)
    assert.equal(await maintenance.getByRole('combobox').count(), 0)
    await page.getByRole('button', { name: /返回设备/ }).click()
    for (const [type, title] of [['os.restart', '重启 Windows'], ['os.shutdown', '关闭 Windows']]) {
      await page.getByRole('button', { name: 'Windows 测试拍照机' }).press('Enter')
      const dialog = await assertMobileModal(page, '测试拍照机 · Windows')
      await dialog.getByRole('combobox', { name: /^操作/ }).selectOption(type)
      await dialog.getByRole('button', { name: '核对并下发' }).click()
      await dialog.getByRole('heading', { name: `确认${title}` }).waitFor()
      assert.ok(!commands.includes(type))
      await dialog.getByRole('button', { name: '确认提交' }).click()
      await dialog.getByRole('status').getByText('Windows 已接受请求', { exact: true }).waitFor()
      await dialog.getByRole('button', { name: '关闭', exact: true }).click()
      await page.getByText(`${title}：Windows 已接受请求`, { exact: true }).waitFor()
    }
    await page.getByRole('button', { name: '更新 测试拍照机' }).click()
    const update = await assertMobileModal(page, '测试拍照机 · 资源更新')
    await update.getByRole('combobox', { name: /^操作/ }).selectOption('app.update')
    assert.equal(await update.getByLabel('软件包').locator('option[value="manager-release"]').count(), 0)
    await update.getByLabel('软件包').locator('option[value="camera-release"]').waitFor({ state: 'attached' })
    await update.getByLabel('软件包').selectOption('camera-release')
    await update.getByRole('button', { name: '核对并下发' }).click()
    await update.getByText('camera.zip · 2.0').waitFor()
    const sent = page.waitForResponse(response => response.request().method() === 'POST' && new URL(response.url()).pathname.endsWith('/maintenance'))
    await update.getByRole('button', { name: '确认提交' }).click()
    assert.equal((await sent).status(), 202)
    await context.close()
    process.stdout.write('Station history browser checks passed.\n')
    await reviewDeviceListStatus(browser)
  }

  if (!focus || focus === '--software-upload') {
    await reviewSoftwareUpload(browser)
    await reviewPlatformUploadHistory(browser)
    await reviewDeviceWorkspace(browser)
  }
  if (!focus || focus === '--admin-settings') {
    await reviewDeviceMQTTSync(browser)
    await reviewMaintenanceAccess(browser)
    await reviewAdminSettings(browser)
    await reviewPlatformAnalytics(browser)
    await reviewAlertRuleEditor(browser)
    await reviewManagementUpdates(browser)
  }
  if (!focus) await reviewExistingPages(browser)
} finally {
  await browser.close()
}

async function reviewDeviceListStatus(browser) {
  let listReads = 0
  let formReads = 0
  let sends = 0
  let online = true
  let complete
  const resultReady = new Promise(resolve => { complete = resolve })
  const station = { id: 'station-row', name: '大堂拍照机', serial: 'PB-ROW', type: 'booth' }
  const { context, page } = await reviewedPage(browser, 'admin', '/devices', { width: 390, height: 844 }, async page => {
    await page.clock.install()
    await page.route('**/api/v1/operator/stations?**', route => {
      if (!new URL(route.request().url()).searchParams.has('recent_sales_minutes')) listReads++
      return route.fulfill({ json: { stations: [{ ...station, status: online ? 'online' : 'offline',
        command_options: commandOptions({ 'os.restart': [], 'app.status': ['camera'], 'printer.status': ['lobby'] }),
        latest_operation: online ? { operation_id: 'existing', command_type: 'app.status', status: 'accepted' } : undefined,
      }] } })
    })
    await page.route('**/api/v1/operator/stations/station-row/maintenance', async route => {
      if (route.request().method() === 'GET') {
        formReads++
        await route.fulfill({ json: { status: 'online', can_manage: true, commands: {
          'os.restart': [], 'app.status': ['camera'], 'printer.status': ['lobby'],
        }, packages: [], operations: [], faults: [] } })
        return
      }
      const body = route.request().postDataJSON()
      assert.equal(body.type, 'os.restart')
      assert.ok(body.request_key)
      sends++
      await route.fulfill({ status: 202, json: { operation_id: 'row-op', command_type: 'os.restart', status: 'pending' } })
    })
    await page.route('**/api/v1/operator/stations/station-row/commands/row-op', async route => {
      await resultReady
      await route.fulfill({ json: { operation_id: 'row-op', status: 'applied', receipt_status: 'succeeded', result: { completion_basis: 'windows_restart_request' } } })
    })
  })
  try {
    const table = page.getByRole('table', { name: '设备列表' })
    const row = table.getByRole('row', { name: /大堂拍照机/ })
    await row.waitFor()
    const sameRow = await row.elementHandle()
    assert.ok(sameRow)
    const filter = page.getByRole('searchbox', { name: '搜索设备' })
    await filter.fill('PB-ROW')
    const action = row.getByRole('button', { name: 'Windows 大堂拍照机' })
    assert.equal(await row.getByText('打印设置', { exact: true }).count(), 0)
    assert.equal(await table.getByRole('columnheader', { name: '最后在线' }).count(), 0)
    assert.equal(await page.getByRole('region', { name: '运行历史' }).count(), 0)
    assert.equal(await row.getByText('现场二维码', { exact: true }).count(), 0)
    assert.equal(await page.getByRole('navigation', { name: '设备管理' }).count(), 0)
    await row.getByRole('status').getByText('查询应用：设备已接受').waitFor()
    await row.getByRole('button', { name: '打印 大堂拍照机' }).press('Enter')
    const print = await assertMobileModal(page, '大堂拍照机 · 打印')
    await print.getByRole('combobox', { name: /^操作/ }).selectOption('printer.status')
    assert.equal(await print.getByLabel('目标').inputValue(), 'lobby')
    await page.keyboard.press('Escape')
    await print.waitFor({ state: 'detached' })
    await action.press('Enter')
    const dialog = await assertMobileModal(page, '大堂拍照机 · Windows')
    const options = dialog.getByRole('combobox', { name: /^操作/ })
    assert.equal(await options.locator('option[value="printer.status"]').count(), 0)
    assert.equal(await options.locator('option[value="os.shutdown"]').count(), 0)
    await options.selectOption('os.restart')
    await dialog.getByRole('button', { name: '核对并下发' }).click()
    await dialog.getByRole('heading', { name: '确认重启 Windows' }).waitFor()
    assert.equal(sends, 0)
    await dialog.getByRole('button', { name: '确认提交' }).press('Enter')
    await dialog.getByRole('status').getByText('后台已受理').waitFor()
    const status = row.getByRole('status')
    assert.equal(new URL(page.url()).pathname, '/devices')
    assert.equal(sends, 1)
    assert.equal(listReads, 2)
    assert.equal(formReads, 0)
    complete()
    await page.clock.runFor(1500)
    await dialog.getByRole('status').getByText('Windows 已接受请求').waitFor()
    await dialog.getByRole('button', { name: '关闭', exact: true }).press('Enter')
    await dialog.waitFor({ state: 'detached' })
    await status.getByText(/Windows 已接受请求/).waitFor()
    assert.equal(await action.evaluate(element => element === document.activeElement), true)
    online = false
    await page.clock.runFor(10000)
    await row.getByText('离线', { exact: true }).waitFor()
    assert.equal(await sameRow.evaluate(element => element.isConnected), true)
    assert.equal(await filter.inputValue(), 'PB-ROW')
    assert.equal(await action.evaluate(element => element === document.activeElement), true)
  } finally { complete(); await context.close() }
  process.stdout.write('Device list command and connection icons update without replacing the row.\n')
}

async function reviewSoftwareUpload(browser) {
  let upload
  let startCount = 0
  let putCount = 0
  const file = { name: 'retro-camera.zip', mimeType: 'application/zip', buffer: Buffer.from('PK\x03\x04'.padEnd(96, '0')) }
  const shared = { id: 'shared-release', model: 'booth', component: 'camera', platform: 'windows-x64', version: '1.2.2', filename: 'retro-shared.zip',
    size_bytes: file.buffer.length, shared: true, status: 'uploaded', created_at: '2026-09-14T04:00:00Z' }
  const { context, page } = await reviewedPage(browser, 'admin', '/software-packages', { width: 390, height: 844 }, async page => {
    await page.route(/\/api\/v1\/operator\/software-uploads(?:\/.*|\?.*)?$/, async route => {
      const request = route.request()
      const path = new URL(request.url()).pathname
      if (path.endsWith('/download-url')) {
        assert.equal(path.split('/').at(-2), shared.id)
        assert.equal(request.method(), 'GET')
        await route.fulfill({ json: { download_url: `${baseUrl}/software-download-zip` } })
        return
      }
      if (request.method() === 'GET') {
        const items = upload ? [upload, shared] : [shared]
        await route.fulfill({ json: { items, total: items.length } })
        return
      }
      if (path.endsWith('/complete')) {
        assert.equal(putCount, 2)
        upload = { ...upload, status: 'uploaded', can_complete: false, sha256: 'a'.repeat(64) }
        await route.fulfill({ json: upload })
        return
      }
      const form = request.postDataJSON()
      assert.equal(form.model, 'booth')
      assert.equal(form.component, 'camera')
      assert.equal(form.platform, 'android-arm64')
      assert.equal(form.version, '1.2.3')
      assert.equal(form.size_bytes, file.buffer.length)
      if (upload) assert.equal(form.id, upload.id)
      startCount++
      upload = { ...form, uploaded_by: 'admin_review', status: 'pending', can_complete: true, created_at: '2026-09-14T04:00:00Z' }
      await route.fulfill({ json: { upload, upload_url: `${baseUrl}/software-upload-zip` } })
    })
    await page.route('**/software-upload-zip', async route => {
      assert.equal(route.request().method(), 'PUT')
      assert.equal(await route.request().headerValue('if-none-match'), '*')
      assert.deepEqual(route.request().postDataBuffer(), file.buffer)
      putCount++
      await route.fulfill({ status: putCount === 1 ? 503 : 200 })
    })
    await page.route('**/software-download-zip', async route => {
      assert.equal(route.request().method(), 'GET')
      await route.fulfill({ headers: { 'Content-Disposition': `attachment; filename="${shared.filename}"` }, contentType: 'application/zip', body: file.buffer })
    })
  })
  const panel = page.getByRole('region', { name: '发布包' })
  const sharedRow = panel.getByRole('row').filter({ hasText: shared.filename })
  await sharedRow.getByText('共享目录', { exact: true }).waitFor()
  const downloadEvent = page.waitForEvent('download')
  await sharedRow.getByRole('button', { name: '下载 ZIP' }).click()
  const download = await downloadEvent
  assert.equal(download.suggestedFilename(), shared.filename)
  assert.equal(await download.failure(), null)
  const trigger = panel.getByRole('button', { name: '上传 ZIP', exact: true })
  await trigger.click()
  const dialog = await assertMobileModal(page, '上传发布包')
  await dialog.getByLabel('包分类').selectOption('screensaver')
  assert.equal(await dialog.getByLabel('客户端组件').count(), 0)
  assert.equal(await dialog.getByLabel('平台').locator('option[value="android-arm64"]').count(), 0)
  await dialog.getByLabel('包分类').selectOption('photo_templates')
  assert.equal(await dialog.getByLabel('包分类').inputValue(), 'photo_templates')
  await dialog.getByLabel('包分类').selectOption('background')
  assert.equal(await dialog.getByLabel('客户端组件').count(), 0)
  await page.keyboard.press('Escape')
  await dialog.waitFor({ state: 'detached' })
  assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
  await trigger.click()
  assert.equal(await dialog.getByLabel('发布签名（远程升级必填）').count(), 1)
  await dialog.getByLabel('平台').selectOption('android-arm64')
  assert.equal(await dialog.getByLabel('发布签名（远程升级必填）').count(), 0)
  await dialog.getByLabel('版本').fill('1.2.3')
  await dialog.getByLabel('ZIP 文件').setInputFiles(file)
  await dialog.getByRole('button', { name: '上传 ZIP', exact: true }).click()
  await dialog.getByRole('alert').filter({ hasText: '503' }).waitFor()
  await page.keyboard.press('Escape')
  await dialog.waitFor({ state: 'detached' })
  await panel.getByText('待完成', { exact: true }).waitFor()
  await panel.getByRole('button', { name: '继续上传' }).click()
  assert.equal(await dialog.getByLabel('版本').isDisabled(), true)
  await dialog.getByLabel('ZIP 文件').setInputFiles(file)
  await dialog.getByRole('button', { name: '上传 ZIP', exact: true }).click()
  await dialog.waitFor({ state: 'detached' })
  const row = panel.getByRole('row').filter({ hasText: file.name })
  await row.getByText('已入库', { exact: true }).waitFor()
  assert.equal(await row.getByText('Android ARM64', { exact: true }).count(), 1)
  assert.equal(await row.getByText('SHA-256', { exact: true }).count(), 1)
  assert.equal(startCount, 2)
  await context.close()
  process.stdout.write('Software ZIP upload browser checks passed.\n')
}

async function reviewPlatformUploadHistory(browser) {
  const uploads = [
    { id: 'platform', component: 'camera', filename: 'camera.zip', can_download: true },
    { id: 'operator', component: 'screensaver', filename: 'screensaver.zip', can_download: false,
      operator_id: 'operator-1', operator_name: '北区运营商' },
  ].map(upload => ({ model: 'booth', platform: 'windows-x64', version: '2', status: 'uploaded',
    created_at: '2026-09-14T04:00:00Z', size_bytes: 512, ...upload }))
  const { context, page } = await reviewedPage(browser, 'super_admin', '/device-models', { width: 390, height: 844 }, async page => {
    await page.route('**/api/v1/operator/software-uploads?**', route => {
      const kind = new URL(route.request().url()).searchParams.get('kind')
      const items = kind === 'screensaver' ? uploads.filter(upload => upload.component === kind) : uploads
      return route.fulfill({ json: { items, total: items.length } })
    })
  })
  try {
    await page.getByRole('button', { name: '打开导航' }).click()
    const navigation = page.getByRole('navigation', { name: '主导航' })
    await navigation.getByRole('link', { name: '设备型号' }).waitFor()
    assert.equal(await navigation.getByRole('link', { name: '定价发布' }).count(), 0)
    await navigation.getByRole('link', { name: '发布包' }).press('Enter')
    const table = page.getByRole('region', { name: '发布包' }).getByRole('table')
    const shared = table.getByRole('row').filter({ hasText: 'camera.zip' })
    await shared.getByText('平台', { exact: true }).waitFor()
    await shared.getByRole('button', { name: '下载 ZIP' }).waitFor()
    const screen = table.getByRole('row').filter({ hasText: 'screensaver.zip' })
    await screen.getByText('北区运营商', { exact: true }).waitFor()
    assert.equal(await screen.getByRole('button', { name: '下载 ZIP' }).count(), 0)
    assert.equal(await table.getByRole('link', { name: '选择设备下发' }).count(), 0)
    await page.getByLabel('分类').selectOption('screensaver')
    await shared.waitFor({ state: 'detached' })
    await screen.waitFor()
  } finally { await context.close() }
  process.stdout.write('Platform release history shows operator ownership and keeps file permissions.\n')
}

async function reviewDeviceWorkspace(browser) {
  let deployments = 0
  let pricingCommands = 0
  const device = { id: 'station-history', name: '测试拍照机', serial: 'PB-HISTORY', status: 'online', type: 'booth',
    command_options: commandOptions({ 'background.update': ['studio'] }) }
  const release = { id: 'bg-release', model: 'booth', component: 'background', filename: 'studio.zip',
    platform: 'windows-x64', version: '3.1', status: 'uploaded', size_bytes: 1024, created_at: '2026-09-14T04:00:00Z' }
  const stamp = '2026-09-14T04:00:00Z'
  const { context, page } = await reviewedPage(browser, 'admin', '/software-packages', { width: 320, height: 800 }, async page => {
    await page.route('**/api/v1/operator/software-uploads?**', route => route.fulfill({ json: { items: [release], total: 1 } }))
    await page.route('**/api/v1/operator/stations?**', route => {
      const model = new URL(route.request().url()).searchParams.get('model')
      if (model) assert.equal(model, 'booth')
      return route.fulfill({ json: { stations: [device], total: 1 } })
    })
    await page.route('**/api/v1/operator/settings', route => route.fulfill({
      json: { price_plans: { night: { note: '夜场价', currencies: { CNY: { price: 2, discount_rules: [] } } } } },
    }))
    await page.route('**/api/v1/operator/stations/station-history/command', async route => {
      assert.equal(route.request().postDataJSON().payload.active_plan, 'night')
      assert.ok(route.request().postDataJSON().payload.id)
      pricingCommands++
      await route.fulfill({ json: { operation_id: 'pricing', command_type: 'pricing.update', status: 'applied' } })
    })
    await page.route(/\/api\/v1\/operator\/stations\/station-history\/maintenance(?:\?.*)?$/, async route => {
      const packageId = new URL(route.request().url()).searchParams.get('package_id')
      if (route.request().method() === 'POST') {
        const body = route.request().postDataJSON()
        assert.equal(body.type, 'background.update')
        assert.equal(body.target, 'studio')
        assert.equal(body.package_id, release.id)
        assert.ok(body.request_key)
        deployments++
        await route.fulfill({ status: 202, json: { operation_id: 'deploy-bg', command_type: 'background.update', status: 'succeeded' } })
        return
      }
      const packages = packageId === release.id ? [{ id: release.id, kind: 'background', name: release.filename,
        version: release.version, platform: release.platform }] : []
      const operations = []
      if (deployments) operations.push({ operation_id: 'deploy-bg', message_id: 'msg-bg', command_type: 'background.update',
        status: 'succeeded', created_at: stamp, result: { installed_version: '3.1' } })
      if (pricingCommands) operations.push({ operation_id: 'pricing', message_id: 'msg-pricing', command_type: 'pricing.update',
        status: 'applied', active_plan: 'night', created_at: stamp })
      await route.fulfill({ json: { status: 'online', can_manage: true, commands: { 'background.update': ['studio'] }, packages, operations, faults: [] } })
    })
  })
  try {
    assert.equal(await page.getByRole('navigation', { name: '设备管理' }).count(), 0)
    await page.getByRole('link', { name: '选择设备下发' }).press('Enter')
    await page.getByRole('button', { name: '更新 测试拍照机' }).press('Enter')
    assert.equal(new URL(page.url()).searchParams.get('package_id'), release.id)
    const dialog = await assertMobileModal(page, '测试拍照机 · 更新')
    await dialog.getByText(/studio.zip · 3.1/).waitFor()
    const stage = dialog.getByRole('button', { name: '核对并下发' })
    assert.equal(await stage.isDisabled(), true)
    await dialog.getByLabel('目标').selectOption('studio')
    await stage.press('Enter')
    await dialog.getByRole('heading', { name: '确认更新背景' }).waitFor()
    assert.equal(deployments, 0)
    await dialog.getByRole('button', { name: '确认提交' }).press('Enter')
    await dialog.getByRole('status').getByText('执行成功').waitFor()
    await dialog.getByRole('button', { name: '关闭', exact: true }).click()
    await page.getByText('更新背景：执行成功', { exact: true }).waitFor()
    await page.getByRole('link', { name: '设备数据' }).click()
    const receipts = page.getByRole('region', { name: '操作记录' })
    await receipts.getByRole('row', { name: /更新背景.*执行成功/ }).getByText('查看回执').click()
    await receipts.getByText('已安装版本', { exact: true }).waitFor()
    assert.equal(deployments, 1)
    const width = await page.evaluate(() => document.documentElement.scrollWidth)
    assert.ok(width <= 320, `device management exceeds 320px: ${width}`)

    await page.getByRole('button', { name: '打开导航' }).click()
    await page.getByRole('navigation', { name: '主导航' }).getByRole('link', { name: '定价发布' }).click()
    await page.getByRole('link', { name: '选择设备下发' }).click()
    await page.getByRole('button', { name: '下发 测试拍照机' }).click()
    const price = await assertMobileModal(page, '测试拍照机 · 下发')
    await price.getByLabel('定价方案').locator('option[value="night"]').waitFor({ state: 'attached' })
    assert.equal(await price.getByLabel('定价方案').inputValue(), 'night')
    await price.getByRole('button', { name: '核对并下发' }).click()
    assert.equal(pricingCommands, 0)
    await price.getByRole('button', { name: '确认提交' }).click()
    await price.getByRole('status').getByText('已应用').waitFor()
    await price.getByRole('button', { name: '关闭', exact: true }).click()
    await page.getByText('发布定价：已应用', { exact: true }).waitFor()
    await page.getByRole('link', { name: '设备数据' }).click()
    await receipts.getByRole('row', { name: /发布定价.*已应用/ }).getByText('查看回执').click()
    await receipts.getByText('night', { exact: true }).waitFor()
    await page.goto(`${baseUrl}/devices/station-history?package_id=forbidden-release`)
    await page.getByRole('button', { name: '更新 测试拍照机' }).click()
    await dialog.getByText(/所选发布包不适用于此设备/).waitFor()
    assert.equal(await stage.count(), 0)
    assert.equal(deployments, 1)
    assert.equal(pricingCommands, 1)
  } finally { await context.close() }
  process.stdout.write('Device workspace release and pricing receipt checks passed.\n')
}

async function reviewMaintenanceAccess(browser) {
  let enabled = false
  let mqttReady = false
  let reported = false
  const updates = []
  const { context, page } = await reviewedPage(browser, 'admin', '/devices/station-history', { width: 320, height: 800 }, async page => {
    await page.route('**/api/v1/operator/stations?**', route => route.fulfill({ json: { stations: [
      { id: 'station-history', name: '测试拍照机', serial: 'PB-HISTORY', status: 'online', command_options: commandOptions(
        enabled ? (reported ? { 'os.status': [], 'os.restart': [], 'app.restart': ['image_mcp'], 'printer.status': ['pdf-queue'] } : { 'os.status': [] }) : {},
        { maintenance_enabled: enabled, mqtt_ready: mqttReady, capability_status: reported ? 'reported' : 'not_reported' }) },
    ] } }))
    await page.route('**/api/v1/operator/stations/station-history/maintenance', route => route.fulfill({ json: {
      maintenance_enabled: enabled, status: reported ? 'online' : 'unknown', can_manage: true,
      mqtt_ready: mqttReady, capability_status: reported ? 'reported' : 'not_reported',
      commands: enabled ? (reported ? {
        'os.status': [], 'os.restart': [], 'app.restart': ['image_mcp'], 'printer.status': ['pdf-queue'],
      } : { 'os.status': [] }) : {}, packages: [], operations: [], faults: [],
    } }))
    await page.route('**/api/v1/operator/stations/station-history/maintenance-access', async route => {
      if (route.request().method() === 'PUT') {
        const body = route.request().postDataJSON()
        assert.deepEqual(body, { enabled: !enabled })
        enabled = body.enabled
        updates.push(enabled)
      }
      await route.fulfill({ json: { enabled, can_manage: true } })
    })
  })
  try {
    let dispatches = 0
    page.on('request', request => {
      if (request.method() === 'POST' && new URL(request.url()).pathname.endsWith('/maintenance')) dispatches++
    })
    const info = page.locator('.detail-card').filter({ has: page.getByRole('heading', { name: '设备信息' }) })
    const access = info.getByRole('status')
    const enable = info.getByRole('button', { name: '启用远程运维' })
    const disable = info.getByRole('button', { name: '停用远程运维' })
    await access.getByText('已停用', { exact: true }).waitFor()
    await enable.press('Enter')
    await access.getByText('已启用', { exact: true }).waitFor()
    assert.equal(await disable.evaluate(element => element === document.activeElement), true)
    assert.equal(await page.getByRole('dialog').count(), 0)
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), true)
    const url = page.url()
    await page.reload()
    await access.getByText('已启用', { exact: true }).waitFor()
    await disable.press('Enter')
    await access.getByText('已停用', { exact: true }).waitFor()
    assert.equal(page.url(), url)
    assert.deepEqual(updates, [true, false])
    await page.getByRole('button', { name: /返回设备/ }).click()
    await page.getByRole('button', { name: 'Windows 测试拍照机' }).press('Enter')
    const dialog = page.getByRole('dialog', { name: '测试拍照机 · Windows' })
    await dialog.getByText(/远程运维未启用/).waitFor()
    assert.equal(await dialog.getByRole('combobox').count(), 0)
    await dialog.getByRole('link', { name: '设备资料' }).click()
    await enable.press('Enter')
    await access.getByText('已启用', { exact: true }).waitFor()
    await page.getByRole('button', { name: /返回设备/ }).click()
    const open = async (label, title = label) => {
      await page.getByRole('button', { name: `${label} 测试拍照机` }).press('Enter')
      return page.getByRole('dialog', { name: `测试拍照机 · ${title}` })
    }
    let form = await open('Windows')
    await form.getByText(/设备 MQTT 身份待同步/).waitFor()
    await page.keyboard.press('Escape')
    mqttReady = true
    await page.getByRole('button', { name: '刷新', exact: true }).click()
    form = await open('应用')
    await form.getByText('尚未收到设备的运维能力报告。', { exact: true }).waitFor()
    await page.keyboard.press('Escape')
    reported = true
    await page.getByRole('button', { name: '刷新', exact: true }).click()
    form = await open('应用')
    await form.getByRole('combobox', { name: '操作', exact: true }).selectOption('app.restart')
    assert.equal(await form.getByLabel('目标').inputValue(), 'image_mcp')
    await page.keyboard.press('Escape')
    form = await open('打印')
    await form.getByRole('combobox', { name: '操作', exact: true }).selectOption('printer.status')
    assert.equal(await form.getByLabel('目标').inputValue(), 'pdf-queue')
    await page.keyboard.press('Escape')
    form = await open('更新', '资源更新')
    await form.getByText('此设备未开放此类运维命令。', { exact: true }).waitFor()
    assert.equal(dispatches, 0)
  } finally { await context.close() }
  process.stdout.write('Inline device maintenance access, persistence and keyboard checks passed.\n')
}

async function reviewDeviceMQTTSync(browser) {
  const stationId = 'recovery-station'
  const station = { id: stationId, name: 'lobby-01', serial: 'BOOTH-01', status: 'active', type: 'booth' }
  const path = '/api/v1/operator/stations'
  const conflict = 'Flowie group "demo" is not an enabled child of region "cn-south" in Domain "booth"'
  let created = 0
  let retries = 0
  let mqtt = { enabled: true, sync_status: 'error', last_sync_error: conflict }
  const { context, page } = await reviewedPage(browser, 'admin', '/devices', { width: 390, height: 844 }, async page => {
    await page.route(url => url.pathname === path, async route => {
      if (route.request().method() === 'POST') {
        created++
        await route.fulfill({ status: 502, json: { error: 'Station created but MQTT sync failed', details: conflict, station_id: stationId } })
      } else {
        await route.fulfill({ json: { stations: created ? [{ ...station, mqtt }] : [] } })
      }
    })
    await page.route(url => url.pathname === `${path}/${stationId}`, route => route.fulfill({ json: { ...station, mqtt } }))
    await page.route(url => url.pathname === `${path}/${stationId}/mqtt-sync`, async route => {
      assert.equal(route.request().method(), 'POST')
      if (++retries === 1) {
        mqtt = { ...mqtt, last_sync_error: 'Flowie management connection timed out' }
        await route.fulfill({ status: 502, json: { error: 'MQTT 凭据同步失败', details: mqtt.last_sync_error, mqtt } })
      } else {
        mqtt = { enabled: true, sync_status: 'synced', last_synced_at: '2026-11-24T04:00:00Z' }
        await route.fulfill({ json: { mqtt } })
      }
    })
  })
  try {
    await page.getByRole('button', { name: '注册设备' }).click()
    const modal = page.getByRole('dialog', { name: '注册设备' })
    await modal.getByRole('textbox', { name: '设备名称' }).fill(station.name)
    await modal.getByRole('textbox', { name: '序列号' }).fill(station.serial)
    await modal.getByRole('button', { name: '注册设备' }).click()
    await modal.waitFor({ state: 'hidden' })
    await page.getByRole('link', { name: '打开设备的 MQTT 设置' }).click()
    const settings = page.getByRole('region', { name: 'MQTT 连接' })
    await settings.getByText(conflict, { exact: true }).waitFor()
    assert.equal(await settings.getByRole('heading', { name: 'MQTT 连接' }).evaluate(element => element === document.activeElement), true)
    assert.equal(await settings.getByRole('button', { name: '在安全窗口获取凭据' }).count(), 0)
    const retry = settings.getByRole('button', { name: '重试 MQTT 同步' })
    await retry.press('Enter')
    await settings.getByText('Flowie management connection timed out', { exact: true }).waitFor()
    await retry.press('Enter')
    await settings.getByText('已同步', { exact: true }).waitFor()
    const credential = settings.getByRole('button', { name: '在安全窗口获取凭据' })
    await credential.waitFor()
    await credential.evaluate(element => new Promise(resolve => {
      if (element === document.activeElement) resolve(true)
      else requestAnimationFrame(() => resolve(element === document.activeElement))
    })).then(focused => assert.equal(focused, true))
    assert.equal(await retry.count(), 0)
    assert.equal(created, 1)
    assert.equal(retries, 2)
  } finally { await context.close() }
  process.stdout.write('Device registration recovery and in-place MQTT sync passed.\n')
}

async function reviewAdminSettings(browser) {
  const mobile = { width: 390, height: 844 }
  const serviceOrder = []
  let releaseFirstDatabaseCheck
  const firstDatabaseCheck = new Promise(resolve => { releaseFirstDatabaseCheck = resolve })
  let s3Checks = 0
  let releaseFirstS3Check
  const firstS3Check = new Promise(resolve => { releaseFirstS3Check = resolve })
  const previous = '2026-09-30T04:00:00Z'
  const recovered = '2026-10-02T04:00:00Z'
  const saved = new Map([['s3', { service: 's3', status: 'ok', checked_at: previous, last_ok_at: previous }]])
  const platform = await reviewedPage(browser, 'super_admin', '/acl-settings', { width: 320, height: 844 }, async page => {
    await page.route(url => url.pathname === '/api/v1/service-health', async route => {
      const service = new URL(route.request().url()).searchParams.get('service')
      if (route.request().method() === 'GET') {
        assert.equal(service, null)
        await route.fulfill({ json: { services: [...saved.values()] } })
        return
      }
      assert.equal(route.request().method(), 'POST')
      assert.ok(['database', 'mqtt', 's3', 'rustfs'].includes(service))
      serviceOrder.push(service)
      if (service === 'database' && serviceOrder.length === 1) await firstDatabaseCheck
      const isFirstS3Check = service === 's3' && ++s3Checks === 1
      if (isFirstS3Check) await firstS3Check
      const checked = s3Checks > 1 ? recovered : '2026-10-01T04:00:00Z'
      const recorded = service !== 'rustfs' || s3Checks > 1
      const result = { service, checked_at: checked, status: isFirstS3Check ? 'failed' : 'ok',
        last_ok_at: recorded ? (isFirstS3Check ? saved.get(service).last_ok_at : checked) : undefined }
      if (recorded) saved.set(service, result)
      await route.fulfill({ status: recorded ? 200 : 207, json: { services: [result], recorded } })
    })
  })
  const { page } = platform
  const checks = page.getByRole('region', { name: '服务检查' })
  const s3 = checks.getByRole('row').filter({ hasText: 'S3 访问' })
  const rustfs = checks.getByRole('row').filter({ hasText: 'RustFS 管理' })
  await s3.getByText('正常', { exact: true }).waitFor()
  assert.deepEqual(await checks.getByRole('columnheader').allTextContents(), ['服务', '状态', '上次正常时间'])
  assert.equal(await s3.locator('time').getAttribute('datetime'), previous)
  assert.equal(await checks.getByText('待检查', { exact: true }).count(), 3)
  assert.equal(await checks.getByText('Flowie 管理').count(), 0)
  assert.deepEqual(serviceOrder, [])
  const reload = checks.getByRole('button', { name: '检查', exact: true })
  await reload.press('Enter')
  await checks.getByRole('row').filter({ hasText: '应用数据库' }).getByText('检查中', { exact: true }).waitFor()
  assert.equal(await checks.getByRole('row').count(), 5)
  assert.equal(await reload.getAttribute('aria-disabled'), 'true')
  await reload.press('Enter')
  assert.deepEqual(serviceOrder, ['database'])
  releaseFirstDatabaseCheck()
  await checks.getByRole('row').filter({ has: page.getByRole('rowheader', { name: 'MQTT', exact: true }) })
    .getByText('正常', { exact: true }).waitFor()
  await s3.getByText('检查中', { exact: true }).waitFor()
  await rustfs.getByText('待检查', { exact: true }).waitFor()
  assert.deepEqual(serviceOrder, ['database', 'mqtt', 's3'])
  releaseFirstS3Check()
  await s3.getByText('异常', { exact: true }).waitFor()
  await rustfs.getByText('正常', { exact: true }).waitFor()
  await checks.getByRole('alert').filter({ hasText: '部分检查结果未能保存。' }).waitFor()
  await checks.getByRole('status').filter({ hasText: '最近检查' }).waitFor()
  assert.equal(await s3.locator('time').getAttribute('datetime'), previous)
  assert.equal(await rustfs.locator('time').count(), 0)
  assert.equal(await checks.locator('form, input').count(), 0)
  assert.equal(await page.locator('.side-nav a[href="/mqtt-settings"], .side-nav a[href="/storage-settings"], .side-nav a[href="/acl-settings"]').count(), 0)
  await reload.press('Enter')
  await s3.getByText('正常', { exact: true }).waitFor()
  await rustfs.locator('time').waitFor()
  assert.equal(await s3.locator('time').getAttribute('datetime'), recovered)
  assert.equal(s3Checks, 2)
  assert.equal(await reload.evaluate(element => element === document.activeElement), true)
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), true)
  await page.goto(`${baseUrl}/storage-settings`)
  await s3.getByText('正常', { exact: true }).waitFor()
  assert.equal(await s3.locator('time').getAttribute('datetime'), recovered)
  assert.deepEqual(serviceOrder, ['database', 'mqtt', 's3', 'rustfs', 'database', 'mqtt', 's3', 'rustfs'])
  await page.setViewportSize(mobile)
  await page.goto(`${baseUrl}/platform`)
  await page.getByRole('button', { name: '创建运营商' }).click()
  const createOperator = await assertMobileModal(page, '创建运营商')
  assert.doesNotMatch(await createOperator.innerText(), /套餐|运维绑定码/)
  await platform.context.close()

  const dealer = await reviewedPage(browser, 'admin', '/device-models', mobile)
  await dealer.page.getByText('当前角色没有访问权限。', { exact: true }).waitFor()
  assert.equal(await dealer.page.locator('.side-nav a[href="/device-models"]').count(), 0)
  await dealer.page.goto(`${baseUrl}/service-health`)
  await dealer.page.getByText('当前角色没有访问权限。', { exact: true }).waitFor()
  await dealer.page.goto(`${baseUrl}/devices`)
  await dealer.page.route(/\/api\/v1\/operator\/stations(?:\?.*)?$/, async route => {
    const request = route.request()
    if (request.method() === 'POST') {
      assert.equal(request.postDataJSON().location, '二楼展厅')
      await route.fulfill({ json: { id: 'new-station' } })
      return
    }
    await route.fallback()
  })
  await dealer.page.getByRole('button', { name: '注册设备' }).click()
  const register = await assertMobileModal(dealer.page, '注册设备')
  await register.getByLabel('设备名称').fill('new-station')
  await register.getByLabel('序列号').fill('BROWSER-001')
  await register.getByLabel('位置', { exact: true }).selectOption({ label: '二楼展厅' })
  await register.getByRole('button', { name: '注册设备' }).click()
  await register.waitFor({ state: 'detached' })
  await dealer.page.goto(`${baseUrl}/devices/station-history`)
  await dealer.page.route('**/api/v1/operator/stations/station-history', async route => {
    if (route.request().method() !== 'PUT') return route.fallback()
    assert.equal(route.request().postDataJSON().location, '一楼大堂')
    await route.fulfill({ json: { message: 'Station updated successfully' } })
  })
  await dealer.page.getByRole('button', { name: '编辑设备' }).click()
  const edit = await assertMobileModal(dealer.page, '编辑设备')
  await edit.getByLabel('位置', { exact: true }).selectOption({ label: '一楼大堂' })
  await edit.getByRole('button', { name: '保存设备' }).click()
  await edit.waitFor({ state: 'detached' })
  await dealer.context.close()
  process.stdout.write('Platform settings and dealer location browser checks passed.\n')
}

async function reviewPlatformAnalytics(browser) {
  const operators = [
    { id: 'operator-1', name: '北区运营商', slug: 'north' },
    { id: 'operator-2', name: '南区运营商', slug: 'south' },
  ]
  const station = { id: 'station-south', name: '南区拍照终端', tenant_id: 'operator-2', serial: 'SOUTH', status: 'online' }
  const reports = []
  const historyRequests = []
  const { context, page } = await reviewedPage(browser, 'super_admin', '/platform', { width: 390, height: 844 }, async page => {
    await page.route('**/api/v1/operator/distributors?**', route => route.fulfill({ json: { operators } }))
    await page.route('**/api/v1/auth/dealer-overview?**', async route => {
      const query = new URL(route.request().url()).searchParams
      const operatorId = query.get('operator_id')
      const deviceId = query.get('device_id')
      reports.push([operatorId, deviceId])
      const comparisons = operatorId
        ? [{ id: station.id, name: station.name, paid_orders: 2, gross_minor: 1250, online: 1 }]
        : operators.map(operator => ({ ...operator, paid_orders: 2, gross_minor: 1250, online: 1 }))
      await route.fulfill({ json: {
        ...overview, comparison_level: operatorId ? 'device' : 'operator', comparisons,
        finance: { gross_minor: 1250, refund_minor: 100, net_minor: 1150, paid_orders: 2, refunded_orders: 1 },
      } })
    })
    await page.route('**/api/v1/operator/stations?**', async route => {
      assert.equal(new URL(route.request().url()).searchParams.get('tenant_id'), station.tenant_id)
      await route.fulfill({ json: { stations: [station], total: 1, page: 1, page_size: 20 } })
    })
    await page.route('**/api/v1/operator/stations/station-south/data?**', async route => {
      historyRequests.push(new URL(route.request().url()).searchParams.get('tenant_id'))
      await route.fulfill({ json: { station, records: [{ id: 'event-south', event_type: 'platform.device.ready', status: 'accepted' }], total: 1 } })
    })
    await page.route('**/api/v1/operator/stations/station-south/maintenance?**', route => {
      assert.equal(new URL(route.request().url()).searchParams.get('tenant_id'), station.tenant_id)
      return route.fulfill({ json: { status: 'online', operations: [], faults: [] } })
    })
    await page.route('**/api/v1/operator/stations/station-south/maintenance/history?**', route => {
      const query = new URL(route.request().url()).searchParams
      assert.equal(query.get('tenant_id'), station.tenant_id)
      return route.fulfill({ json: stationHistoryReview(query.get('range')) })
    })
  })
  try {
    await page.getByRole('button', { name: '打开导航' }).click()
    await page.getByRole('navigation', { name: '主导航' }).getByRole('link', { name: '经营分析' }).click()
    const operatorTable = page.getByRole('table', { name: '运营商经营数据' })
    const timeChart = page.getByRole('region', { name: '周期收入比较，纵轴为时间' })
    await timeChart.waitFor()
    const [first, second] = await timeChart.getByRole('listitem').evaluateAll(rows => rows.slice(0, 2).map(row => row.getBoundingClientRect().top))
    assert.ok(second > first)
    await operatorTable.getByRole('link', { name: '北区运营商' }).waitFor()
    await operatorTable.getByRole('link', { name: '南区运营商' }).waitFor()
    await page.getByRole('combobox', { name: '运营商', exact: true }).selectOption('operator-2')
    const deviceTable = page.getByRole('table', { name: '设备经营数据' })
    await deviceTable.getByRole('link', { name: station.name }).click()
    await page.getByRole('heading', { name: station.name }).waitFor()
    assert.deepEqual(reports, [[null, null], ['operator-2', null], ['operator-2', station.id]])
    await page.getByRole('link', { name: '查看设备数据' }).click()
    await page.getByRole('tab', { name: 'MQTT 上报记录' }).click()
    await page.getByText('platform.device.ready').waitFor()
    assert.deepEqual(historyRequests, ['operator-2'])
    await page.getByRole('link', { name: '终端分析' }).click()
    await page.getByRole('heading', { name: station.name }).waitFor()
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), true)
    await page.getByRole('link', { name: '返回运营商分析' }).click()
    await page.getByRole('link', { name: '查看设备数据' }).click()
    const row = page.getByRole('row').filter({ hasText: station.name })
    await row.getByText('南区运营商').waitFor()
    assert.equal(await page.getByRole('button', { name: '注册设备' }).count(), 0)
    await row.getByRole('link', { name: '设备数据' }).click()
    await page.getByRole('tab', { name: 'MQTT 上报记录' }).click()
    await page.getByText('platform.device.ready').waitFor()
  } finally {
    await context.close()
  }
  process.stdout.write('Platform operator and terminal analytics browser checks passed.\n')
}

async function reviewAlertRuleEditor(browser) {
  const initial = [
    '// 已保存的测试规则',
    'RULE DeviceFault "设备故障" SALIENCE 15 {',
    '  WHEN MF.Status == "error"',
    '  THEN MF.Alert = TRUE; Retract("DeviceFault");',
    '}',
  ].join('\n')
  const comment = '// 保留纯文本，包括 <b>标签</b>'
  let rule = { id: 'rule-1', name: '设备告警', content: initial, enabled: true, version: 1 }
  const legacy = { id: 'legacy', name: '已有门店规则', content: initial, enabled: true, version: 4, tenant_id: 'operator-1', tenant_name: '演示运营商' }
  let draft
  const { context, page } = await reviewedPage(browser, 'super_admin', '/alert-rules', { width: 390, height: 844 }, async page => {
    await page.route('**/api/v1/operator/alert-rules?**', route => {
      const items = draft ? [draft, rule, legacy] : [rule, legacy]
      return route.fulfill({ json: { items, total: items.length } })
    })
    await page.route('**/api/v1/operator/alert-rules', async route => {
      assert.equal(route.request().method(), 'POST')
      const body = route.request().postDataJSON()
      assert.equal(body.name, '打印故障测试')
      assert.equal(body.enabled, false)
      draft = { ...body, id: 'rule-2', version: 1, tenant_id: '' }
      await route.fulfill({ status: 201, json: draft })
    })
    await page.route('**/api/v1/operator/alert-rules/rule-1', async route => {
      assert.equal(route.request().method(), 'PUT')
      const body = route.request().postDataJSON()
      assert.deepEqual(body, { name: rule.name, enabled: rule.enabled, content: initial + '\n' + comment, version: 1 })
      rule = { ...rule, ...body, version: 2 }
      await route.fulfill({ json: rule })
    })
    await page.route('**/api/v1/operator/alert-rules/rule-2', async route => {
      assert.equal(route.request().method(), 'DELETE')
      draft = undefined
      await route.fulfill({ status: 204 })
    })
  })
  try {
    const list = page.getByRole('table', { name: '告警规则列表' })
    await list.getByText('演示运营商', { exact: true }).waitFor()
    await page.getByRole('button', { name: '编辑规则 设备告警' }).click()
    const edit = await assertMobileModal(page, '编辑告警规则')
    const editor = edit.getByRole('textbox', { name: '规则内容' })
    await editor.locator('.grule-keyword', { hasText: /^RULE$/ }).waitFor()
    await editor.locator('.grule-literal', { hasText: /^15$/ }).waitFor()
    await editor.locator('.grule-property', { hasText: /^Status$/ }).waitFor()
    await editor.locator('.grule-function', { hasText: /^Retract$/ }).waitFor()
    await editor.locator('.grule-string', { hasText: /^"error"$/ }).waitFor()
    await editor.locator('.grule-comment', { hasText: '// 已保存的测试规则' }).waitFor()
    await editor.press('Control+End')
    await editor.press('Enter')
    await page.keyboard.insertText(comment)
    const inserted = editor.locator('.grule-comment', { hasText: comment })
    await inserted.waitFor()
    assert.equal(await editor.locator('b').count(), 0)
    await editor.press('Control+z')
    await inserted.waitFor({ state: 'detached' })
    await editor.press('Control+y')
    await inserted.waitFor()
    await editor.press('Tab')
    assert.equal(await page.getByRole('checkbox', { name: '启用规则' }).evaluate(element => element === document.activeElement), true)
    await edit.getByRole('button', { name: '保存', exact: true }).click()
    await page.getByRole('status').filter({ hasText: '告警规则已保存' }).waitFor()
    await list.getByRole('row').filter({ hasText: '设备告警' }).getByText('v2', { exact: true }).waitFor()
    assert.equal(await page.getByRole('button', { name: '编辑规则 设备告警' }).evaluate(element => element === document.activeElement), true)
    const newRule = page.getByRole('button', { name: '新增规则' })
    await newRule.click()
    const create = await assertMobileModal(page, '新增告警规则')
    await create.getByLabel('规则名称').fill('打印故障测试')
    await create.getByRole('checkbox', { name: '启用规则' }).uncheck()
    await create.getByRole('button', { name: '保存', exact: true }).click()
    const created = list.getByRole('row').filter({ hasText: '打印故障测试' })
    await created.getByText('全平台', { exact: true }).waitFor()
    await created.getByText('停用', { exact: true }).waitFor()
    await list.getByText('已有门店规则', { exact: true }).waitFor()
    await created.getByRole('button', { name: '删除规则 打印故障测试' }).click()
    await page.getByRole('dialog', { name: '删除告警规则' }).getByRole('button', { name: '确认删除' }).click()
    await page.getByRole('status').filter({ hasText: '告警规则已删除' }).waitFor()
    await created.waitFor({ state: 'detached' })
    assert.equal(await newRule.evaluate(element => element === document.activeElement), true)
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth), true)
  } finally {
    await context.close()
  }
  process.stdout.write('Platform alert rule list, multiple records, highlighting and keyboard editing passed.\n')
}

async function reviewManagementUpdates(browser) {
  const orders = await reviewedPage(browser, 'admin', '/bookings', { width: 390, height: 844 }, async page => {
    await page.route('**/api/v1/orders?**', async route => {
      const query = new URL(route.request().url()).searchParams
      const page = Number(query.get('page'))
      const date = '2026-09-14T04:00:00Z'
      const id = query.get('order_id') ? `qa-${page}` : `order-${page}`
      await route.fulfill({ json: { orders: [{ id, status: 'paid', total_amount: 20, created_at: date, items: [] }],
        total: 22, page, page_size: 20 } })
    })
  })
  try {
    await orders.page.getByRole('button', { name: 'order-1', exact: true }).waitFor()
    await orders.page.getByLabel('订单号').fill('qa-')
    await orders.page.getByLabel('开始日期').fill('2026-09-14')
    const searched = orders.page.waitForRequest(request => new URL(request.url()).searchParams.get('order_id') === 'qa-')
    await orders.page.getByRole('button', { name: '查询', exact: true }).click()
    assert.ok(new URL((await searched).url()).searchParams.get('start_at'))
    await orders.page.getByRole('button', { name: 'qa-1', exact: true }).waitFor()
    await orders.page.getByRole('navigation', { name: '订单分页' }).getByRole('button', { name: '下一页' }).click()
    await orders.page.getByRole('button', { name: 'qa-2', exact: true }).waitFor()
  } finally { await orders.context.close() }

  const platform = await reviewedPage(browser, 'super_admin', '/members', { width: 390, height: 844 }, async page => {
    await page.route(/\/api\/v1\/tenant\/field\/wechat-bindings(?:\/.*|\?.*)?$/, async route => {
      const request = route.request()
      const url = new URL(request.url())
      if (request.method() === 'POST') {
        assert.ok(url.pathname.endsWith('/field-request/approve'))
        assert.deepEqual(request.postDataJSON(), { user_id: 'admin-1' })
        await route.fulfill({ json: { status: 'approved' } })
        return
      }
      assert.equal(url.searchParams.get('tenant_id'), 'operator-1')
      const items = url.searchParams.get('status') === 'approved' ? [] : [{ id: 'field-request', display_name: '门店张师傅' }]
      await route.fulfill({ json: { items, total: items.length } })
    })
    await page.route('**/api/v1/operator/operations/notifications?**', async route => {
      const query = new URL(route.request().url()).searchParams
      assert.ok(!query.has('tenant_id'))
      if (query.get('feed') === 'events') {
        await route.fulfill({ json: { total: 1, events: [{ id: 'event-2', tenant_id: 'operator-2', tenant_name: '南区运营商',
          device_id: 'station-2', device_name: '南区终端', location: '大堂', event_type: 'print.failed', message: '打印纸用完',
          created_at: '2026-09-14T04:00:00Z' }] } })
        return
      }
      await route.fulfill({ json: { notification_total: 1, unread_notifications: 1, notifications: [{ id: 'notification-1', tenant_id: 'operator-1',
        tenant_name: '北区运营商', alert_id: 'alert-1', kind: 'opened', alert: { id: 'alert-1', device_id: 'station-1',
          device_name: '北区终端', kind: 'device_fault', status: 'open', reason: '打印机故障' } }] } })
    })
  })
  try {
    const bindWechat = platform.page.getByRole('button', { name: '绑定微信', exact: true })
    await bindWechat.click()
    const binding = await assertMobileModal(platform.page, '绑定微信 · admin_review')
    await binding.getByLabel('微信显示名').selectOption('field-request')
    await binding.getByRole('button', { name: '确认绑定' }).click()
    await platform.page.getByRole('status').filter({ hasText: '已绑定微信：门店张师傅' }).waitFor()
    await platform.page.getByRole('button', { name: /^告警/ }).click()
    const alertDialog = await assertMobileModal(platform.page, '全平台告警与事件')
    await alertDialog.getByText('北区运营商', { exact: false }).waitFor()
    assert.equal(await alertDialog.getByRole('link', { name: '查看设备' }).getAttribute('href'), '/devices/station-1?operator_id=operator-1')
    await alertDialog.getByRole('button', { name: '设备事件' }).click()
    await alertDialog.getByText('南区运营商', { exact: false }).waitFor()
    await alertDialog.getByText('打印纸用完', { exact: true }).waitFor()
  } finally { await platform.context.close() }
  process.stdout.write('Order query and pagination, member WeChat selection and platform alerts passed.\n')
}

async function reviewExistingPages(browser) {
  {
    const { context, page } = await reviewedPage(browser, 'user', '/', { width: 390, height: 844 })
    assert.equal(new URL(page.url()).pathname, '/bookings')
    assert.equal(await page.locator('h1').count(), 1)
    assert.deepEqual(await page.locator('.side-nav a').allTextContents(), ['订单管理'])
    assert.equal(await page.locator('.side-nav').isVisible(), false)
    await page.getByRole('button', { name: '打开导航' }).click()
    assert.equal(await page.locator('.side-nav').isVisible(), true)
    assert.equal(await page.getByRole('button', { name: '关闭导航' }).getAttribute('aria-expanded'), 'true')
    const widths = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth }))
    assert.ok(widths.scroll <= widths.client, `390px overflow: ${JSON.stringify(widths)}`)
    await page.evaluate(() => { document.documentElement.dir = 'rtl' })
    const rtlWidths = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth }))
    assert.ok(rtlWidths.scroll <= rtlWidths.client, `390px RTL overflow: ${JSON.stringify(rtlWidths)}`)
    await page.evaluate(() => { document.documentElement.dir = 'ltr' })
    await page.screenshot({ path: join(outputDir, 'user-mobile.png'), fullPage: true })
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'accountant', '/configuration', { width: 1440, height: 1000 })
    assert.equal(new URL(page.url()).pathname, '/')
    await page.getByLabel('周期收入比较，纵轴为时间').waitFor()
    assert.equal(await page.getByLabel('柱状图缩放比例').count(), 1)
    assert.equal(await page.locator('.dealer-trend-list').count(), 0)
    assert.equal(await page.locator('.stations-panel').count(), 0)
    assert.equal(await page.locator('h1').count(), 1)
    await page.screenshot({ path: join(outputDir, 'accountant-empty-overview.png'), fullPage: true })
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/platform', { width: 1440, height: 1000 })
    assert.equal(await page.getByLabel('切换当前运营商').inputValue(), '')
    assert.match(await page.locator('.page-intro').textContent(), /默认汇总全部运营商数据/)
    const navColors = await page.locator('.side-nav a').evaluateAll(links => ({ normal: getComputedStyle(links[0]).color, activeBackground: getComputedStyle(links.find(link => link.matches('[aria-current="page"]'))).backgroundColor, sidebar: getComputedStyle(document.querySelector('.sidebar')).backgroundColor }))
    assert.notEqual(navColors.normal, navColors.sidebar, 'navigation text must remain distinct from the sidebar background')
    assert.notEqual(navColors.activeBackground, navColors.sidebar, 'active navigation must have a distinct surface')
    const trigger = page.getByRole('button', { name: '创建运营商' })
    await trigger.click()
    const dialog = page.getByRole('dialog', { name: '创建运营商' })
    await dialog.waitFor()
    assert.equal(await dialog.getAttribute('aria-modal'), 'true')
    assert.equal(await page.evaluate(() => document.querySelector('dialog')?.matches(':modal')), true)
    const dialogAlignment = await page.evaluate(() => {
      const dialogRect = document.querySelector('dialog')?.getBoundingClientRect()
      const workspaceRect = document.querySelector('.content-frame')?.getBoundingClientRect()
      if (!dialogRect || !workspaceRect) return null
      return {
        dialogCenter: dialogRect.left + dialogRect.width / 2,
        workspaceCenter: workspaceRect.left + workspaceRect.width / 2,
      }
    })
    assert.ok(dialogAlignment)
    assert.ok(Math.abs(dialogAlignment.dialogCenter - dialogAlignment.workspaceCenter) <= 1, `dialog is not centered in the workspace: ${JSON.stringify(dialogAlignment)}`)
    assert.equal(await page.evaluate(() => document.activeElement?.closest('dialog') !== null), true)
    await page.screenshot({ path: join(outputDir, 'platform-modal-open.png'), fullPage: false })
    await page.locator('.brand').focus()
    assert.equal(await page.evaluate(() => document.activeElement?.closest('dialog') !== null), true)
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'detached' })
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    const unnamedButtons = await page.locator('button').evaluateAll(buttons => buttons.filter(button => !(button.textContent?.trim() || button.getAttribute('aria-label') || button.getAttribute('title'))).length)
    assert.equal(unnamedButtons, 0)
    await page.screenshot({ path: join(outputDir, 'platform-desktop.png'), fullPage: true })
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'admin', '/devices', { width: 320, height: 800 })
    const widths = await page.evaluate(() => ({ scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth }))
    assert.ok(widths.scroll <= widths.client, `320px overflow: ${JSON.stringify(widths)}`)
    const actionHeights = await page.locator('.topbar-actions > *, .topbar-actions .alert-bar-trigger').evaluateAll(elements => elements.map(element => Math.round(element.getBoundingClientRect().height)))
    assert.ok(actionHeights.every(height => height <= 42), `mobile topbar controls wrapped: ${actionHeights.join(', ')}`)
    assert.equal(await page.locator('h1').count(), 1)
    await page.screenshot({ path: join(outputDir, 'devices-320.png'), fullPage: true })
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'admin', '/', { width: 1440, height: 1000 })
    assert.equal(await page.getByRole('tab', { name: '实时地图' }).getAttribute('aria-selected'), 'true')
    await page.locator('.location-marker').first().waitFor()
    assert.equal(await page.locator('.location-marker').count(), 2, 'map must include every device')
    assert.equal(await page.locator('.map-device-status-list li').count(), 2, 'map status list must include every device')
    assert.match(await page.locator('.map-device-status-list').textContent(), /设备就绪/)
    assert.match(await page.locator('.map-device-status-list').textContent(), /打印纸余量偏低/)
    assert.equal(await page.getByRole('navigation', { name: '设备 MQTT 状态分页' }).count(), 1)
    assert.equal(await page.locator('.station-card').count(), 1, 'device status cards must only include recent-sale devices')
    assert.match(await page.locator('.station-card').textContent(), /近半小时销售设备/)
    assert.match(await page.locator('.station-card').textContent(), /¥28\.50/)
    assert.match(await page.locator('.station-card').textContent(), /5 张/)
    assert.doesNotMatch(await page.locator('.station-card').textContent(), /无近期销售设备/)
    assert.equal(await page.getByRole('navigation', { name: '最近交易设备分页' }).count(), 1)
    await page.screenshot({ path: join(outputDir, 'overview-live-map.png'), fullPage: true })
    await page.getByRole('tab', { name: '经营分析' }).click()
    await page.getByLabel('周期收入比较，纵轴为时间').waitFor()
    assert.equal(await page.locator('.overview-map-panel').count(), 0, 'business analysis must not be flattened into the map workspace')
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/operations', { width: 1440, height: 900 })
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    const operationTabs = page.getByRole('tablist', { name: '运维工作区' })
    await operationTabs.waitFor()
    const ticketTab = operationTabs.getByRole('tab', { name: '工单', exact: true })
    assert.equal(await ticketTab.getAttribute('aria-selected'), 'true')
    assert.equal(await page.getByRole('tabpanel', { name: '工单' }).isVisible(), true)
    assert.equal(await page.getByRole('tabpanel', { name: '告警' }).count(), 0)
    await ticketTab.focus()
    await page.keyboard.press('ArrowRight')
    assert.equal(await operationTabs.getByRole('tab', { name: '告警', exact: true }).getAttribute('aria-selected'), 'true')
    assert.equal(await page.getByRole('tabpanel', { name: '告警' }).isVisible(), true)
    await operationTabs.getByRole('tab', { name: '工单', exact: true }).click()
    const trigger = page.getByRole('button', { name: '创建工单', exact: true })
    assert.equal(await trigger.count(), 1, 'operations must expose a create-work-order task launcher')
    await trigger.click()
    const dialog = await assertWorkspaceModal(page, '创建工单')
    let releaseFailure
    let requestHeld
    const requestHeldPromise = new Promise(resolve => { requestHeld = resolve })
    await page.route('**/api/v1/operator/operations/tickets', async route => {
      requestHeld()
      await new Promise(resolve => { releaseFailure = resolve })
      await route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: '模拟创建失败' }) })
    })
    await dialog.locator('#operation-device').selectOption('station-1')
    await dialog.getByLabel('标题').fill('浏览器回归工单')
    await dialog.getByLabel('描述').fill('验证请求失败时保留弹窗和上下文。')
    await dialog.getByRole('button', { name: '创建工单', exact: true }).click()
    await dialog.getByRole('button', { name: '创建中…' }).waitFor()
    await requestHeldPromise
    await page.keyboard.press('Escape')
    assert.equal(await dialog.evaluate(element => element.matches(':modal')), true, 'busy task must ignore Escape')
    releaseFailure()
    await dialog.getByRole('alert').waitFor()
    assert.match(await dialog.getByRole('alert').textContent(), /模拟创建失败/)
    await page.unroute('**/api/v1/operator/operations/tickets')
    await dialog.getByRole('button', { name: '创建工单', exact: true }).click()
    await dialog.waitFor({ state: 'detached' })
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/operations', { width: 320, height: 800 })
    await page.getByRole('button', { name: '打开导航' }).click()
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    await page.getByRole('button', { name: '关闭导航' }).click()
    const trigger = page.getByRole('button', { name: '创建工单', exact: true })
    await trigger.click()
    await assertMobileModal(page, '创建工单')
    await page.screenshot({ path: join(outputDir, 'operations-modal-320.png'), fullPage: false })
    await page.keyboard.press('Escape')
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/configuration', { width: 1440, height: 900 })
    const configurationTabs = page.getByRole('tablist', { name: '配置工作区' })
    await configurationTabs.waitFor()
    for (const label of ['配置草稿', '设备下发', '版本记录', '支付与定价']) {
      assert.equal(await configurationTabs.getByRole('tab', { name: new RegExp(`^${label}`) }).count(), 1)
    }
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    await page.getByText('初始配置').waitFor()
    await page.screenshot({ path: join(outputDir, 'configuration-tabs.png'), fullPage: true })
    const trigger = page.getByRole('button', { name: '新建草稿', exact: true })
    await page.route('**/api/v1/operator/configuration/drafts', route => route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: '模拟草稿保存失败' }) }))
    await trigger.click()
    const createDialog = await assertWorkspaceModal(page, '新建配置草稿')
    await createDialog.getByLabel('发布说明').fill('回归测试配置')
    await createDialog.getByRole('button', { name: '保存草稿' }).click()
    await createDialog.getByRole('alert').waitFor()
    assert.match(await createDialog.getByRole('alert').textContent(), /模拟草稿保存失败/)
    assert.equal(await createDialog.evaluate(element => element.matches(':modal')), true)
    await page.unroute('**/api/v1/operator/configuration/drafts')
    await createDialog.getByRole('button', { name: '保存草稿' }).click()
    await createDialog.waitFor({ state: 'detached' })
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    const editTrigger = page.getByRole('button', { name: '编辑', exact: true })
    await editTrigger.click()
    await assertWorkspaceModal(page, '编辑配置草稿')
    await page.keyboard.press('Escape')
    assert.equal(await editTrigger.evaluate(element => element === document.activeElement), true)
    const previewTrigger = page.getByRole('button', { name: '预览影响', exact: true })
    await previewTrigger.click()
    const previewDialog = await assertWorkspaceModal(page, '发布预览')
    await previewDialog.getByRole('button', { name: '确认发布' }).click()
    await previewDialog.waitFor({ state: 'detached' })
    assert.equal(await previewTrigger.evaluate(element => element === document.activeElement), true)
    await configurationTabs.getByRole('tab', { name: /设备下发/ }).click()
    assert.equal(await page.getByRole('tabpanel', { name: '设备下发' }).isVisible(), true)
    assert.equal(await page.getByRole('tabpanel', { name: '配置草稿' }).count(), 0)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/configuration', { width: 320, height: 800 })
    await page.getByRole('button', { name: '打开导航' }).click()
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    await page.getByRole('button', { name: '关闭导航' }).click()
    const draftTrigger = page.getByRole('button', { name: '新建草稿', exact: true })
    await draftTrigger.click()
    await assertMobileModal(page, '新建配置草稿')
    await page.keyboard.press('Escape')
    const previewTrigger = page.getByRole('button', { name: '预览影响', exact: true })
    await previewTrigger.click()
    await assertMobileModal(page, '发布预览')
    await page.keyboard.press('Escape')
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/audit', { width: 1440, height: 900 })
    const filters = page.locator('details.audit-filter-disclosure')
    assert.equal(await filters.getAttribute('open'), null)
    assert.ok((await page.locator('.compact-page-heading').boundingBox()).height < 80, 'audit heading must remain compact')
    await filters.locator('summary').click()
    assert.equal(await filters.getAttribute('open'), '')
    const detailTrigger = page.getByRole('button', { name: '查看详情' })
    await detailTrigger.click()
    await assertWorkspaceModal(page, '审计记录详情')
    await page.screenshot({ path: join(outputDir, 'audit-detail-modal.png'), fullPage: false })
    await page.keyboard.press('Escape')
    assert.equal(await detailTrigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/settings', { width: 320, height: 800 })
    await page.getByRole('button', { name: '打开导航' }).click()
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    await page.getByRole('button', { name: '关闭导航' }).click()
    await page.getByText('演示影像站').waitFor()
    const settingsTrigger = page.getByRole('button', { name: '编辑设置', exact: true })
    await settingsTrigger.click()
    await assertMobileModal(page, '编辑运营商设置')
    assert.equal(await page.getByLabel('运营商名称').inputValue(), '演示运营商')
    await page.keyboard.press('Escape')
    assert.equal(await settingsTrigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  for (const width of [320, 768, 1024, 1440]) {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/audit', { width, height: 800 })
    const widths = await page.evaluate(() => { const scroll = document.querySelector('.table-scroll'); const panel = document.querySelector('.page-panel'); return { scroll: document.documentElement.scrollWidth, client: document.documentElement.clientWidth, scrollContainer: scroll ? { width: Math.round(scroll.getBoundingClientRect().width), overflow: getComputedStyle(scroll).overflowX, maxWidth: getComputedStyle(scroll).maxWidth } : null, panel: panel ? { width: Math.round(panel.getBoundingClientRect().width), overflow: getComputedStyle(panel).overflow } : null, overflow: [...document.querySelectorAll('body *')].map(element => { const rect = element.getBoundingClientRect(); return { tag: element.tagName, className: element.className, left: Math.round(rect.left), right: Math.round(rect.right), width: Math.round(rect.width) } }).filter(item => item.left < 0 || item.right > document.documentElement.clientWidth).slice(0, 10) } })
    assert.ok(widths.scroll <= widths.client, `${width}px audit overflow: ${JSON.stringify(widths)}`)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/settlements', { width: 1440, height: 900 })
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    const trigger = page.getByRole('button', { name: '创建账单', exact: true })
    assert.equal(await trigger.count(), 1, 'settlements must expose a create-bill task launcher')
    await page.route('**/api/v1/operator/settlements/bills*', route => route.fulfill({ status: 500, contentType: 'application/json', body: JSON.stringify({ error: '模拟账单创建失败' }) }))
    await trigger.click()
    const billDialog = await assertWorkspaceModal(page, '创建结算账单')
    await billDialog.getByLabel('位置 ID').fill('lobby')
    await billDialog.getByRole('button', { name: '创建草稿账单' }).click()
    await billDialog.getByRole('alert').waitFor()
    assert.match(await billDialog.getByRole('alert').textContent(), /模拟账单创建失败/)
    assert.equal(await billDialog.evaluate(element => element.matches(':modal')), true)
    await page.unroute('**/api/v1/operator/settlements/bills*')
    await billDialog.getByRole('button', { name: '创建草稿账单' }).click()
    await billDialog.waitFor({ state: 'detached' })
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    const ruleTrigger = page.getByRole('button', { name: '结算规则', exact: true })
    await ruleTrigger.click()
    const ruleDialog = await assertWorkspaceModal(page, '结算规则')
    await ruleDialog.getByRole('button', { name: '新增规则版本' }).click()
    await ruleDialog.waitFor({ state: 'detached' })
    assert.equal(await ruleTrigger.evaluate(element => element === document.activeElement), true)
    const caseTrigger = page.getByRole('button', { name: '新建差异案件', exact: true })
    await caseTrigger.click()
    const caseDialog = await assertWorkspaceModal(page, '新建差异案件')
    await caseDialog.getByLabel('说明').fill('浏览器回归差异案件')
    await caseDialog.getByRole('button', { name: '创建案件' }).click()
    await caseDialog.waitFor({ state: 'detached' })
    assert.equal(await caseTrigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/settlements', { width: 320, height: 800 })
    await page.getByRole('button', { name: '打开导航' }).click()
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    await page.getByRole('button', { name: '关闭导航' }).click()
    for (const [triggerName, dialogName] of [['创建账单', '创建结算账单'], ['结算规则', '结算规则'], ['新建差异案件', '新建差异案件']]) {
      const trigger = page.getByRole('button', { name: triggerName, exact: true })
      await trigger.click()
      await assertMobileModal(page, dialogName)
      await page.keyboard.press('Escape')
      assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    }
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/service', { width: 1440, height: 900 })
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    const serviceTabs = page.getByRole('tablist', { name: '服务工作区' })
    await serviceTabs.waitFor()
    const requestTab = serviceTabs.getByRole('tab', { name: '补给申请', exact: true })
    assert.equal(await requestTab.getAttribute('aria-selected'), 'true')
    assert.equal(await page.getByRole('tabpanel', { name: '补给申请' }).isVisible(), true)
    assert.equal(await page.getByRole('tabpanel', { name: '设备服务' }).count(), 0)
    const trigger = page.getByRole('button', { name: '新建补给申请', exact: true })
    assert.equal(await trigger.count(), 1, 'service must expose a replenishment task launcher')
    await trigger.click()
    await assertWorkspaceModal(page, '新建补给申请')
    await page.keyboard.press('Escape')
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/supplies', { width: 1440, height: 900 })
    await page.getByLabel('切换当前运营商').selectOption('operator-1')
    const suppliesTabs = page.getByRole('tablist', { name: '耗材工作区' })
    await suppliesTabs.waitFor()
    const deviceTab = suppliesTabs.getByRole('tab', { name: '设备', exact: true })
    assert.equal(await deviceTab.getAttribute('aria-selected'), 'true')
    await deviceTab.focus()
    await page.keyboard.press('End')
    assert.equal(await suppliesTabs.getByRole('tab', { name: '机型', exact: true }).getAttribute('aria-selected'), 'true')
    await deviceTab.click()
    const trigger = page.getByRole('button', { name: '查看 / 记录耗材', exact: true })
    await trigger.click()
    const dialog = page.getByRole('dialog', { name: '大堂拍照机 · 记录耗材' })
    await dialog.waitFor()
    assert.equal(await page.evaluate(element => element.matches(':modal'), await dialog.elementHandle()), true, 'supply task must use a native modal dialog')
    await page.keyboard.press('Escape')
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/members', { width: 1440, height: 900 })
    const trigger = page.getByRole('button', { name: '创建成员', exact: true })
    await trigger.click()
    await assertWorkspaceModal(page, '创建成员')
    await page.keyboard.press('Escape')
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)

    const roleTrigger = page.getByRole('button', { name: '修改 admin_review 的角色' })
    await roleTrigger.click()
    await assertWorkspaceModal(page, '确认角色修改')
    await page.keyboard.press('Escape')
    assert.equal(await roleTrigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/platform', { width: 1440, height: 900 })
    const trigger = page.getByRole('button', { name: '告警通知', exact: true })
    await trigger.click()
    await assertWorkspaceModal(page, '告警通知')
    await page.keyboard.press('Escape')
    assert.equal(await trigger.evaluate(element => element === document.activeElement), true)
    await context.close()
  }

  {
    const viewport = { width: 1440, height: 560 }
    const { context, page } = await reviewedPage(browser, 'super_admin', '/platform', viewport)
    const bar = page.getByRole('region', { name: '全局状态栏' })
    const collapsedBox = await bar.boundingBox()
    assert.ok(collapsedBox)
    assert.ok(collapsedBox.y >= 0 && collapsedBox.y + collapsedBox.height <= viewport.height, `message status bar left the viewport: ${JSON.stringify(collapsedBox)}`)
    assert.match(await bar.getByRole('status', { name: /实时连接状态/ }).getAttribute('aria-label'), /^实时连接状态：(已连接|连接中)$/)
    const messageButton = bar.getByRole('button', { name: /实时消息/ })
    const exceptionButton = bar.getByRole('button', { name: /异常/ })
    const alertButton = bar.getByRole('button', { name: /告警通知/ })
    assert.equal(await messageButton.count(), 1)
    assert.equal(await exceptionButton.count(), 1)
    assert.equal(await alertButton.count(), 1)
    await messageButton.click()
    const messageDialog = await assertWorkspaceModal(page, '实时消息')
    await page.screenshot({ path: join(outputDir, 'message-bar-expanded.png'), fullPage: false })
    await page.keyboard.press('Escape')
    await messageDialog.waitFor({ state: 'detached' })
    assert.equal(await messageButton.evaluate(element => element === document.activeElement), true)
    await exceptionButton.click()
    await assertWorkspaceModal(page, '实时异常')
    await page.keyboard.press('Escape')
    await context.close()
  }

  process.stdout.write(`Playwright role/UI review passed. Screenshots: ${outputDir}\n`)
}
