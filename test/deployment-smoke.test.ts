import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http'
import { once } from 'node:events'
import { promisify } from 'node:util'
import { join } from 'node:path'
import { test } from 'node:test'
import { root } from '../legacy-node/src/paths.js'

const run = promisify(execFile)
const script = join(root, 'deploy/eu/smoke.mjs')

function write(response: ServerResponse, status: number, body: string, contentType: string) {
  response.writeHead(status, { 'content-type': contentType })
  response.end(body)
}

async function startServer(handler: (request: IncomingMessage, response: ServerResponse) => void) {
  const server = createServer(handler)
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  const address = server.address()
  assert.ok(address && typeof address === 'object')
  return { server, origin: `http://127.0.0.1:${address.port}` }
}

test('EU deployment smoke checks backend health/readiness/metrics and the frontend SPA', async () => {
  const backend = await startServer((request, response) => {
    if (request.url === '/health') return write(response, 200, '{"status":"ok"}', 'application/json')
    if (request.url === '/ready') return write(response, 503, '{"status":"not_ready","checks":{"database":{"status":"ready"},"storage":{"status":"ready"},"flowie_management":{"status":"unavailable"},"mqtt":{"status":"disconnected"}}}', 'application/json')
    if (request.url === '/metrics') return write(response, 200, '# HELP picimpact_api_requests_total\npicimpact_api_requests_total 1\n# TYPE picimpact_mqtt_connected gauge\npicimpact_mqtt_connected 0\n', 'text/plain; version=0.0.4')
    return write(response, 404, '{}', 'application/json')
  })
  const frontend = await startServer((request, response) => {
    if (request.url === '/' || request.url === '/index.html') return write(response, 200, '<!doctype html><html><body><div id="root"></div><script type="module" src="/assets/index.js"></script></body></html>', 'text/html; charset=utf-8')
    return write(response, 404, 'missing', 'text/plain')
  })
  try {
    const result = await run(process.execPath, [script, '--backend-url', backend.origin, '--frontend-url', frontend.origin], { encoding: 'utf8' })
    assert.match(result.stdout, /deployment smoke passed/i)
    assert.match(result.stdout, /503.*not_ready/i)
    assert.doesNotMatch(result.stdout, /password|token|secret/i)
  } finally {
    await Promise.all([once(backend.server.close(), 'close'), once(frontend.server.close(), 'close')])
  }
})

test('EU deployment smoke can require readiness and rejects leaked secret-like metrics', async () => {
  const backend = await startServer((request, response) => {
    if (request.url === '/health') return write(response, 200, '{"status":"ok"}', 'application/json')
    if (request.url === '/ready') return write(response, 503, '{"status":"not_ready","checks":{}}', 'application/json')
    if (request.url === '/metrics') return write(response, 200, '# HELP api_password_total\napi_password_total 1\n', 'text/plain')
    return write(response, 404, '{}', 'application/json')
  })
  const frontend = await startServer((_request, response) => write(response, 200, '<div id="root"></div><script src="/assets/index.js"></script>', 'text/html'))
  try {
    await assert.rejects(
      run(process.execPath, [script, '--backend-url', backend.origin, '--frontend-url', frontend.origin, '--require-ready'], { encoding: 'utf8' }),
      (error: any) => {
        assert.equal(error.code, 1)
        assert.match(error.stderr, /ready|metrics/i)
        assert.doesNotMatch(error.stderr, /api_password_total/)
        return true
      },
    )
  } finally {
    await Promise.all([once(backend.server.close(), 'close'), once(frontend.server.close(), 'close')])
  }
})

test('EU deployment smoke can verify the same-origin gateway auth boundary', async () => {
  const backend = await startServer((request, response) => {
    if (request.url === '/health') return write(response, 200, '{"status":"ok"}', 'application/json')
    if (request.url === '/ready') return write(response, 200, '{"status":"ready","checks":{}}', 'application/json')
    if (request.url === '/metrics') return write(response, 200, '# HELP picimpact_api_requests_total\npicimpact_api_requests_total 1\n# TYPE picimpact_mqtt_connected gauge\npicimpact_mqtt_connected 1\n', 'text/plain')
    return write(response, 404, '{}', 'application/json')
  })
  const frontend = await startServer((request, response) => {
    if (request.url === '/' || request.url === '/index.html') return write(response, 200, '<!doctype html><html><body><div id="root"></div><script type="module" src="/assets/index.js"></script></body></html>', 'text/html; charset=utf-8')
    if (request.url === '/gateway/v1/auth/me') return write(response, 401, '{"error":"Authorization header or auth cookie required"}', 'application/json')
    if (request.url === '/gateway/v1/ws') return write(response, 401, '{"error":"Invalid token"}', 'application/json')
    return write(response, 404, 'missing', 'text/plain')
  })
  try {
    const result = await run(process.execPath, [script, '--backend-url', backend.origin, '--frontend-url', frontend.origin, '--check-gateway'], { encoding: 'utf8' })
    assert.match(result.stdout, /gateway.*401/i)
  } finally {
    await Promise.all([once(backend.server.close(), 'close'), once(frontend.server.close(), 'close')])
  }
})
