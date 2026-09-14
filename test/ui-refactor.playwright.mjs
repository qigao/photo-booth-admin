import assert from 'node:assert/strict'
import { mkdir } from 'node:fs/promises'
import { join } from 'node:path'
import { chromium } from 'playwright-core'

const baseUrl = process.env.UI_REVIEW_URL || 'http://127.0.0.1:4178'
const outputDir = join(process.env.TEMP || process.cwd(), 'frame-admin-ui-review')
await mkdir(outputDir, { recursive: true })

const overview = {
  updated_at: '2026-09-14T04:00:00Z',
  period: 'day', currency: 'CNY', source: 'channel',
  finance: { gross_minor: 0, refund_minor: 0, net_minor: 0, paid_orders: 0, refunded_orders: 0 },
  devices: { online: 0, offline: 0, blocked: 0, unknown: 0, total: 0, serviceable: 0, known: 0 },
  trend: Array.from({ length: 24 }, (_, hour) => ({ label: `${String(hour).padStart(2, '0')}:00`, gross_minor: 0, refund_minor: 0 })),
  locations: [],
}

function responseFor(pathname, role) {
  if (pathname.endsWith('/auth/me')) return { id: `${role}-1`, username: `${role}_review`, role, operator_id: role === 'super_admin' ? '' : 'operator-1' }
  if (pathname.endsWith('/operator/distributors')) return { operators: [{ id: 'operator-1', name: '演示运营商', slug: 'demo', region_id: 'cn-east', group_id: 'default', subscription_status: 'active', billing_plan: 'starter', user_count: 2, station_count: 0 }] }
  if (pathname.endsWith('/operator/stations')) return { stations: [] }
  if (pathname.endsWith('/auth/dealer-overview')) return overview
  if (pathname.endsWith('/operator/operations/notifications')) return { notifications: [], total: 0, page: 1, page_size: 20, unread: 0 }
  if (pathname.endsWith('/orders')) return { orders: [], total: 0, page: 1, page_size: 20 }
  return {}
}

async function reviewedPage(browser, role, path, viewport) {
  const context = await browser.newContext({ viewport })
  const page = await context.newPage()
  await page.route('**/api/v1/**', async route => {
    const url = new URL(route.request().url())
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(responseFor(url.pathname, role)) })
  })
  if (typeof page.routeWebSocket === 'function') await page.routeWebSocket('**/api/v1/operator/ws', () => undefined)
  await page.goto(`${baseUrl}${path}`)
  await page.locator('.page-intro h1').waitFor()
  return { context, page }
}

const browser = await chromium.launch({ headless: true, executablePath: 'C:/Program Files/Google/Chrome/Application/chrome.exe' })
try {
  {
    const { context, page } = await reviewedPage(browser, 'user', '/', { width: 390, height: 844 })
    assert.equal(new URL(page.url()).pathname, '/bookings')
    assert.equal(await page.locator('h1').count(), 1)
    assert.deepEqual(await page.locator('.side-nav a').allTextContents(), ['订单与照片', '订单照片'])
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
    await page.getByText('当前周期还没有交易').waitFor()
    assert.equal(await page.locator('.dealer-trend-list').count(), 0)
    assert.equal(await page.locator('.stations-panel').count(), 0)
    assert.equal(await page.locator('h1').count(), 1)
    await page.screenshot({ path: join(outputDir, 'accountant-empty-overview.png'), fullPage: true })
    await context.close()
  }

  {
    const { context, page } = await reviewedPage(browser, 'super_admin', '/platform', { width: 1440, height: 1000 })
    const trigger = page.getByRole('button', { name: '创建运营商' })
    await trigger.click()
    const dialog = page.getByRole('dialog', { name: '创建运营商' })
    await dialog.waitFor()
    assert.equal(await dialog.getAttribute('aria-modal'), 'true')
    assert.equal(await page.evaluate(() => document.querySelector('dialog')?.matches(':modal')), true)
    assert.equal(await page.evaluate(() => document.activeElement?.closest('dialog') !== null), true)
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

  process.stdout.write(`Playwright role/UI review passed. Screenshots: ${outputDir}\n`)
} finally {
  await browser.close()
}
