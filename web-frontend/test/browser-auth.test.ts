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
  assert.match(html, /<button[^>]*type="submit"[^>]*>退出登录<\/button>/)
})
