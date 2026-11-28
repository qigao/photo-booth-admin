import assert from 'node:assert/strict'
import { chromium } from 'playwright-core'

const origin = process.env.UI_REVIEW_URL || 'http://127.0.0.1:4178'
const browser = await chromium.launch({ headless: true, executablePath: process.env.UI_REVIEW_CHROME })
const errors = []
const deviceAPI = []
const actionRequests = []
try {
  for (const [role, path, heading] of [
    ['admin', '/', '经营概览'],
    ['super_admin', '/platform', '运营商管理'],
  ]) {
    const page = await browser.newPage({ viewport: { width: 390, height: 844 } })
    page.on('pageerror', error => errors.push(error.message))
    await page.route(url => /^\/(api|gateway)\//.test(url.pathname), async route => {
      const path = new URL(route.request().url()).pathname
      if (route.request().method() !== 'GET' && /\/(orders|payments|printer)(\/|$)/.test(path)) actionRequests.push(path)
      if (/\/(stations|device-models|software-uploads|operations|mqtt)(\/|$)/.test(path)) deviceAPI.push(path)
      if (path.endsWith('/auth/me')) {
        return route.fulfill({ json: { id: `user-${role}`, username: role, role, operator_id: 'dealer-1' } })
      }
      if (path.endsWith('/auth/dealer-overview')) {
        return route.fulfill({ json: { updated_at: '2026-11-27T04:00:00Z', period: 'day', currency: 'CNY', source: 'channel',
          finance: { gross_minor: 2900, refund_minor: 0, net_minor: 2900, paid_orders: 2, refunded_orders: 0 },
          trend: [], comparisons: [], locations: [] } })
      }
      if (path.endsWith('/orders')) {
        return route.fulfill({ json: { orders: [{ id: 'order-42', status: 'paid', total_amount: 12.34,
          business_currency: 'CNY', created_at: '2026-11-27T04:00:00Z' }], total: 1 } })
      }
      if (path.endsWith('/orders/order-42')) {
        return route.fulfill({ json: { id: 'order-42', status: 'paid', total_amount: 12.34, created_at: '2026-11-27T04:00:00Z',
          payment: { id: 'payment-42', status: 'success', amount: 12.34, currency: 'CNY', provider: 'wechat' },
          refund_requests: [{ id: 'refund-42', status: 'processed', amount: 3, requested_by: 'service:retro-facts' }] } })
      }
      if (path.endsWith('/operator/distributors')) {
        return route.fulfill({ json: { tenants: [{ id: 'dealer-1', name: '测试运营商', slug: 'dealer-a' }], total: 1 } })
      }
      return route.fulfill({ status: 404, json: { code: 'not_found' } })
    })
    await page.goto(origin + path)
    await page.getByRole('heading', { name: heading, exact: true }).waitFor()
    if (role === 'admin') await page.getByText('2 笔支付', { exact: false }).waitFor()
    else await page.getByText('测试运营商', { exact: true }).waitFor()
    await page.getByRole('button', { name: '打开导航' }).click()
    const hrefs = await page.getByRole('navigation', { name: '主导航' }).locator('a').evaluateAll(links => links.map(link => link.pathname))
    assert.ok(hrefs.includes('/analytics'))
    assert.ok(hrefs.includes(role === 'admin' ? '/bookings' : '/platform'))
    assert.ok(!hrefs.some(href => /^\/(devices|locations|mqtt|operations|software-packages)(\/|$)/.test(href)))
    await page.getByRole('button', { name: '关闭导航' }).click()
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
    if (role === 'admin') {
      await page.goto(origin + '/bookings/order-42')
      await page.getByRole('heading', { name: '订单详情' }).waitFor()
      await page.getByText('3.00 · processed', { exact: true }).waitFor()
      assert.equal(await page.getByRole('button', { name: /申请退款|审核退款|补偿打印|更新状态/ }).count(), 0)
      await page.goto(origin + '/payment-settings')
      await page.getByText('设备与运维功能已从业务后台移出。').waitFor()
    }
    await page.goto(origin + '/devices/station-1/maintenance')
    await page.getByText('设备与运维功能已从业务后台移出。').waitFor()
    await page.close()
  }
  assert.deepEqual(deviceAPI, [])
  assert.deepEqual(actionRequests, [])
  assert.deepEqual(errors, [])
  console.log('Chromium: business overview, dealer management, read-only orders and retired device routes verified at 390 px.')
} finally {
  await browser.close()
}
