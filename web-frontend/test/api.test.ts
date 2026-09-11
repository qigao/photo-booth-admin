import assert from 'node:assert/strict'
import { test } from 'node:test'
import { ApiClient, ApiError, createLoginPayload, resolveApiUrl, type LoginCredentials } from '../src/api'

test('resolveApiUrl joins a backend origin and versioned path safely', () => {
  assert.equal(resolveApiUrl('https://api.example.test/', '/api/v1/auth/me'), 'https://api.example.test/api/v1/auth/me')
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

test('ApiClient exposes backend error status and message', async () => {
  const client = new ApiClient({
    baseUrl: 'https://api.example.test',
    fetcher: async () => new Response(JSON.stringify({ error: 'session expired' }), { status: 401 }),
  })

  await assert.rejects(() => client.get('/api/v1/auth/me'), (error: unknown) => {
    assert.ok(error instanceof ApiError)
    assert.equal(error.status, 401)
    assert.equal(error.message, 'session expired')
    return true
  })
})

test('createLoginPayload trims identifiers and omits an empty operator slug', () => {
  assert.deepEqual(createLoginPayload({ email: '  admin@example.com ', password: 'secret', operatorSlug: '  frame-studio ' }), {
    email: 'admin@example.com',
    password: 'secret',
    operator_slug: 'frame-studio',
  })
  assert.deepEqual(createLoginPayload({ email: 'admin@example.com', password: 'secret', operatorSlug: ' ' }), {
    email: 'admin@example.com',
    password: 'secret',
  })
})

test('createLoginPayload accepts a username without an email address', () => {
  const credentials = { email: '', username: '  booth-admin ', password: 'secret' } as LoginCredentials & { username: string }
  assert.deepEqual(createLoginPayload(credentials), {
    username: 'booth-admin',
    password: 'secret',
  })
})
