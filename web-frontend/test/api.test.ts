import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiClient, ApiError, createLoginPayload, resolveApiUrl, type LoginCredentials } from '../src/api'

test('resolveApiUrl joins a backend origin and versioned path safely', () => {
  assert.equal(resolveApiUrl('https://api.example.test/', '/api/v1/auth/me'), 'https://api.example.test/api/v1/auth/me')
})

test('resolveApiUrl hides the Go API prefix behind an admin gateway base path', () => {
  assert.equal(resolveApiUrl('https://admin.example.test/gateway', '/api/v1/auth/me'), 'https://admin.example.test/gateway/v1/auth/me')
})

test('ApiClient sends bearer credentials and parses JSON responses', async () => {
  let request: Request | undefined
  const client = new ApiClient({
    baseUrl: 'https://api.example.test',
    token: () => 'session-token',
    fetcher: async (input, init) => {
      request = new Request(input, init)
      return new Response(JSON.stringify({ user: { id: 'user-1' } }), { status: 200, headers: { 'content-type': 'application/json' } })
    },
  })

  const result = await client.get<{ user: { id: string } }>('/api/v1/auth/me')

  assert.equal(result.user.id, 'user-1')
  assert.equal(request?.headers.get('authorization'), 'Bearer session-token')
  assert.equal(request?.credentials, 'include')
})

test('ApiClient binds the native fetch receiver when no custom fetcher is provided', async () => {
  const originalFetch = globalThis.fetch
  let receiver: unknown
  globalThis.fetch = function (this: unknown, input: RequestInfo | URL, init?: RequestInit) {
    receiver = this
    void input
    void init
    return Promise.resolve(new Response(JSON.stringify({ ok: true }), { status: 200, headers: { 'content-type': 'application/json' } }))
  }
  try {
    const client = new ApiClient({ baseUrl: 'https://api.example.test' })
    assert.deepEqual(await client.get('/api/v1/health'), { ok: true })
    assert.equal(receiver, globalThis)
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('ApiClient sends JSON PUT requests with bearer credentials', async () => {
  let request: Request | undefined
  const client = new ApiClient({
    baseUrl: 'https://api.example.test',
    token: () => 'session-token',
    fetcher: async (input, init) => {
      request = new Request(input, init)
      return new Response(JSON.stringify({ status: 'success' }), { status: 200 })
    },
  })

  await client.put('/api/v1/operator/settings', { name: 'Studio' })

  assert.equal(request?.method, 'PUT')
  assert.equal(request?.headers.get('content-type'), 'application/json')
  assert.deepEqual(await request?.json(), { name: 'Studio' })
})

test('ApiClient downloads binary responses with bearer credentials', async () => {
  let request: Request | undefined
  const client = new ApiClient({
    baseUrl: 'https://api.example.test',
    token: () => 'session-token',
    fetcher: async (input, init) => {
      request = new Request(input, init)
      return new Response(new Uint8Array([37, 80, 68, 70]), { status: 200, headers: { 'content-type': 'application/pdf' } })
    },
  })

  const result = await client.getBlob('/api/v1/operator/operations/attachments/attachment-1')

  assert.equal(request?.headers.get('authorization'), 'Bearer session-token')
  assert.deepEqual(Array.from(new Uint8Array(await result.arrayBuffer())), [37, 80, 68, 70])
})

test('ApiClient exposes backend error status and message', async () => {
  const client = new ApiClient({
    baseUrl: 'https://api.example.test',
    fetcher: async () => new Response(JSON.stringify({ error: 'session expired', details: 'diagnostic detail' }), { status: 401 }),
  })

  await assert.rejects(() => client.get('/api/v1/auth/me'), (error: unknown) => {
    assert.ok(error instanceof ApiError)
    assert.equal(error.status, 401)
    assert.equal(error.message, 'session expired')
    assert.equal(error.details, 'diagnostic detail')
    return true
  })
})

test('createLoginPayload trims the username and omits an empty operator slug', () => {
  assert.deepEqual(createLoginPayload({ username: '  booth-admin ', password: 'secret', operatorSlug: '  frame-studio ' }), {
    username: 'booth-admin',
    password: 'secret',
    operator_slug: 'frame-studio',
  })
  assert.deepEqual(createLoginPayload({ username: 'booth-admin', password: 'secret', operatorSlug: ' ' }), {
    username: 'booth-admin',
    password: 'secret',
  })
})

test('createLoginPayload never emits an email field', () => {
  assert.deepEqual(createLoginPayload({ username: '  booth-admin ', password: 'secret' }), {
    username: 'booth-admin',
    password: 'secret',
  })
})
