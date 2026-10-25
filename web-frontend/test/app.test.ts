import assert from 'node:assert/strict'
import test from 'node:test'
import { ApiError } from '../src/api'
import { isUnauthorizedSessionError, sessionBootstrapError } from '../src/session'
import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { AdminPageHeader } from '../src/AdminPageHeader'
import { useModalDialog } from '../src/useModalDialog'

test('accessible modal hook is available to own native dialog focus', () => {
  assert.equal(typeof useModalDialog, 'function')
})

test('admin task shell exposes one page heading and a labelled mobile menu', () => {
  const markup = renderToStaticMarkup(createElement(AdminPageHeader, {
    title: '经营概览',
    context: '华南运营商',
    menuOpen: false,
    onToggleMenu: () => undefined,
  }))
  assert.match(markup, /<h1[^>]*>经营概览<\/h1>/)
  assert.match(markup, />华南运营商<\/span>/)
  assert.match(markup, /aria-controls="admin-navigation admin-account-panel"/)
  assert.match(markup, /aria-expanded="false"/)
  assert.match(markup, />导航</)
})

test('unauthorized navigation moves to login while preserving the requested page', async () => {
  const sessionModule = await import('../src/session')
  const loginPathFor = (sessionModule as Record<string, unknown>).loginPathFor
  if (typeof loginPathFor !== 'function') assert.fail('loginPathFor is not implemented')
  assert.equal(
    loginPathFor('/bookings/order-1?scope=mine#receipt'),
    '/login?return_to=%2Fbookings%2Forder-1%3Fscope%3Dmine%23receipt',
  )
  assert.equal(loginPathFor('/login?login_error=invalid_credentials'), '/login?login_error=invalid_credentials')
})

test('login returns only to a same-origin application path', async () => {
  const sessionModule = await import('../src/session')
  const returnToFromLoginSearch = (sessionModule as Record<string, unknown>).returnToFromLoginSearch
  if (typeof returnToFromLoginSearch !== 'function') assert.fail('returnToFromLoginSearch is not implemented')
  assert.equal(returnToFromLoginSearch('?return_to=%2Fbookings%2Forder-1%3Fscope%3Dmine'), '/bookings/order-1?scope=mine')
  assert.equal(returnToFromLoginSearch('?return_to=https%3A%2F%2Fevil.example'), '/')
  assert.equal(returnToFromLoginSearch('?return_to=%2F%2Fevil.example'), '/')
  assert.equal(returnToFromLoginSearch(''), '/')
})

test('treats an unauthorized session bootstrap as a login state', () => {
  assert.equal(sessionBootstrapError(new ApiError('Authentication required', 401)), '请先登录后访问管理后台')
  assert.equal(sessionBootstrapError({ name: 'ApiError', message: 'Authentication required', status: '401' }), '请先登录后访问管理后台')
})

test('keeps backend failures distinct from unauthorized sessions across module boundaries', () => {
  assert.equal(sessionBootstrapError({ name: 'ApiError', message: 'Authentication required', status: 401 }), '请先登录后访问管理后台')
  assert.equal(sessionBootstrapError({ name: 'ApiError', message: 'Unavailable', status: 503 }), '后端暂不可用，请稍后重试')
  assert.equal(sessionBootstrapError(new Error('network failure')), '后端暂不可用，请稍后重试')
})

test('session bootstrap classifies only 401 responses as anonymous', () => {
  assert.equal(isUnauthorizedSessionError(new ApiError('Authentication required', 401)), true)
  assert.equal(isUnauthorizedSessionError({ status: '401' }), true)
  assert.equal(isUnauthorizedSessionError(new ApiError('Unavailable', 503)), false)
  assert.equal(isUnauthorizedSessionError(new Error('network failure')), false)
})

test('browser session bootstrap checks the auth cookie without a stored bearer token', async () => {
  const sessionModule = await import('../src/session')
  const loadBrowserSession = (sessionModule as Record<string, unknown>).loadBrowserSession
  if (typeof loadBrowserSession !== 'function') {
    assert.fail('loadBrowserSession is not implemented')
  }

  const requested: string[] = []
  const client = {
    async get<T>(path: string): Promise<T> {
      requested.push(path)
      return { id: 'cookie-user', role: 'super_admin' } as T
    },
  }
  type SessionClient = { get<T>(path: string): Promise<T> }
  const user = await (loadBrowserSession as <T>(client: SessionClient) => Promise<T>)(client)

  assert.deepEqual(requested, ['/api/v1/auth/me'])
  assert.deepEqual(user, { id: 'cookie-user', role: 'super_admin' })
})

test('browser login redirects expose safe failure messages', async () => {
  const sessionModule = await import('../src/session')
  const browserLoginError = (sessionModule as Record<string, unknown>).browserLoginError
  if (typeof browserLoginError !== 'function') {
    assert.fail('browserLoginError is not implemented')
  }

  const messageFor = browserLoginError as (search: string) => string
  assert.equal(messageFor('?login_error=invalid_credentials'), '用户名、密码或运营商标识不正确')
  assert.equal(messageFor('?login_error=unavailable'), '登录服务暂不可用，请稍后重试')
  assert.equal(messageFor('?anything_else=1'), '')
})

test('browser API client relies on the HttpOnly cookie instead of a stored bearer token', async () => {
  const sessionModule = await import('../src/session')
  const createBrowserApiClient = (sessionModule as Record<string, unknown>).createBrowserApiClient
  if (typeof createBrowserApiClient !== 'function') {
    assert.fail('createBrowserApiClient is not implemented')
  }

  let request: Request | undefined
  const client = (createBrowserApiClient as (baseUrl: string, fetcher: typeof fetch) => {
    get<T>(path: string): Promise<T>
  })('https://admin.example.test/gateway', async (input, init) => {
    request = new Request(input, init)
    return new Response(JSON.stringify({ id: 'cookie-user' }), { status: 200 })
  })

  await client.get('/api/v1/auth/me')

  assert.equal(request?.url, 'https://admin.example.test/gateway/v1/auth/me')
  assert.equal(request?.headers.get('authorization'), null)
  assert.equal(request?.credentials, 'include')
})
