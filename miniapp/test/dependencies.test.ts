import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { test } from 'node:test'

const require = createRequire(import.meta.url)

test('legacy query-string consumer retains UTF-8 decoding and query serialization', () => {
  const query = require('query-string')
  assert.equal(query.parse('name=%E7%85%A7%E7%89%87').name, '照片')
  assert.equal(query.parse(query.stringify({ name: '照片', page: '2' })).page, '2')
})

test('legacy got and cacheable-request retain HTTP cache behavior with patched cache policy', async () => {
  const got = require('got')
  let requests = 0
  const server = createServer((_req, res) => {
    requests++
    res.writeHead(200, { 'Cache-Control': 'public, max-age=60' })
    res.end('cached response')
  })
  await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve))
  try {
    const address = server.address()
    assert.ok(address && typeof address !== 'string')
    const url = `http://127.0.0.1:${address.port}/compatibility`
    const cache = new Map()
    assert.equal((await got(url, { cache, retries: 0 })).body, 'cached response')
    assert.equal((await got(url, { cache, retries: 0 })).body, 'cached response')
    assert.equal(requests, 1)
  } finally {
    server.closeAllConnections()
    await new Promise<void>((resolve, reject) => server.close(error => error ? reject(error) : resolve()))
  }
})
