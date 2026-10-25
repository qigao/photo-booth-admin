import assert from 'node:assert/strict'
import test from 'node:test'
import { createElement, type ComponentType } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'

test('browser login renders a native same-origin form', async () => {
  const authForms = await import('../src/BrowserAuthForms').catch(() => ({} as Record<string, unknown>))
  const LoginForm = (authForms as Record<string, unknown>).BrowserLoginForm
  if (typeof LoginForm !== 'function') {
    assert.fail('BrowserLoginForm is not implemented')
  }

  const html = renderToStaticMarkup(createElement(LoginForm as ComponentType<{
    apiBaseUrl: string
    operatorLabel: string
  }>, {
    apiBaseUrl: '/gateway',
    operatorLabel: '运营商标识（可选）',
  }))

  assert.match(html, /<form[^>]*action="\/gateway\/v1\/auth\/login"[^>]*method="post"/)
  assert.match(html, /name="username"/)
  assert.match(html, /name="password"/)
  assert.match(html, /name="operator_slug"/)
})

test('browser login form preserves the requested application destination', async () => {
  const { BrowserLoginForm } = await import('../src/BrowserAuthForms')
  const html = renderToStaticMarkup(createElement(BrowserLoginForm, {
    apiBaseUrl: '/gateway',
    operatorLabel: '运营商标识（可选）',
    returnTo: '/bookings/order-1?scope=mine',
  }))

  assert.match(html, /<input[^>]*type="hidden"[^>]*name="return_to"[^>]*value="\/bookings\/order-1\?scope=mine"/)
})

test('login page renders as a focused standalone landmark', async () => {
  const loginModule = await import('../src/LoginPage').catch(() => ({} as Record<string, unknown>))
  const LoginPage = (loginModule as Record<string, unknown>).LoginPage
  if (typeof LoginPage !== 'function') assert.fail('LoginPage is not implemented')

  const html = renderToStaticMarkup(createElement(LoginPage as ComponentType<{
    apiBaseUrl: string
    operatorLabel: string
    returnTo: string
    error: string
    checking: boolean
  }>, {
    apiBaseUrl: '/gateway',
    operatorLabel: '运营商标识（可选）',
    returnTo: '/bookings/order-1',
    error: '请先登录后访问管理后台',
    checking: false,
  }))

  assert.match(html, /<main[^>]*id="login-content"/)
  assert.match(html, /<h1[^>]*>登录管理后台<\/h1>/)
  assert.match(html, /role="alert"/)
  assert.match(html, /name="return_to"[^>]*value="\/bookings\/order-1"/)
  assert.match(html, /普通运营商账号必须填写运营商标识/)
  assert.match(html, /id="login-operator-help"/)
  assert.match(html, /aria-describedby="login-operator-help"/)
  assert.doesNotMatch(html, /<(?:aside|nav)\b/)
})

test('browser logout renders a native same-origin form', async () => {
  const authForms = await import('../src/BrowserAuthForms')
  const LogoutForm = (authForms as Record<string, unknown>).BrowserLogoutForm
  if (typeof LogoutForm !== 'function') {
    assert.fail('BrowserLogoutForm is not implemented')
  }

  const html = renderToStaticMarkup(createElement(LogoutForm as ComponentType<{ apiBaseUrl: string }>, {
    apiBaseUrl: '/gateway',
  }))

  assert.match(html, /<form[^>]*action="\/gateway\/v1\/auth\/logout"[^>]*method="post"/)
  assert.match(html, /<button[^>]*type="submit"[^>]*aria-label="退出登录"[^>]*><span[^>]*><span>退出<\/span>/)
})

test('cross-origin browser auth stays under client control while same-origin gateway stays native', async () => {
  const { usesCrossOriginBrowserAuth } = await import('../src/BrowserAuthForms')
  assert.equal(usesCrossOriginBrowserAuth('/gateway', 'https://admin.example.test/login'), false)
  assert.equal(usesCrossOriginBrowserAuth('https://api.example.test', 'https://admin.example.test/login'), true)
  assert.equal(usesCrossOriginBrowserAuth('https://admin.example.test/gateway', 'https://admin.example.test/login'), false)
})
