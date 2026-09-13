import { fileURLToPath } from 'node:url'

export class SmokeError extends Error {}

function usage() {
  return 'Usage: node deploy/eu/smoke.mjs --backend-url <origin> --frontend-url <origin> [--require-ready]'
}

function parseOrigin(value, key) {
  let parsed
  try {
    parsed = new URL(value)
  } catch {
    throw new SmokeError(`${key} must be an HTTP(S) origin`)
  }
  if (!['http:', 'https:'].includes(parsed.protocol) || !parsed.hostname || parsed.username || parsed.password || parsed.search || parsed.hash || (parsed.pathname !== '/' && parsed.pathname !== '')) {
    throw new SmokeError(`${key} must be an HTTP(S) origin without credentials or a path`)
  }
  return parsed.origin
}

function parseArgs(argv) {
  const values = { requireReady: false, backendURL: '', frontendURL: '' }
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index]
    if (arg === '--require-ready') {
      values.requireReady = true
      continue
    }
    if (arg === '--backend-url' || arg === '--frontend-url') {
      const value = argv[++index]
      if (!value) throw new SmokeError(usage())
      if (arg === '--backend-url') values.backendURL = parseOrigin(value, 'backend URL')
      else values.frontendURL = parseOrigin(value, 'frontend URL')
      continue
    }
    throw new SmokeError(usage())
  }
  if (!values.backendURL || !values.frontendURL) throw new SmokeError(usage())
  return values
}

async function request(origin, path) {
  let response
  try {
    response = await fetch(new URL(path, `${origin}/`), {
      redirect: 'manual',
      signal: AbortSignal.timeout(5000),
    })
  } catch {
    throw new SmokeError(`${path} could not be reached`)
  }
  let body
  try {
    body = await response.text()
  } catch {
    throw new SmokeError(`${path} returned an unreadable response`)
  }
  if (body.length > 1024 * 1024) throw new SmokeError(`${path} returned an oversized response`)
  return { response, body }
}

function jsonBody(result, path) {
  try {
    return JSON.parse(result.body)
  } catch {
    throw new SmokeError(`${path} did not return JSON`)
  }
}

async function checkBackend(origin, requireReady) {
  const health = await request(origin, '/health')
  const healthJSON = jsonBody(health, '/health')
  if (health.response.status !== 200 || healthJSON?.status !== 'ok') throw new SmokeError('/health is not healthy')

  const ready = await request(origin, '/ready')
  const readyJSON = jsonBody(ready, '/ready')
  if (![200, 503].includes(ready.response.status) || !['ready', 'not_ready'].includes(readyJSON?.status) || !readyJSON?.checks || typeof readyJSON.checks !== 'object') {
    throw new SmokeError('/ready returned an invalid readiness contract')
  }
  if (requireReady && ready.response.status !== 200) throw new SmokeError('/ready is not ready')

  const metrics = await request(origin, '/metrics')
  if (metrics.response.status !== 200 || !metrics.response.headers.get('content-type')?.includes('text/plain')) throw new SmokeError('/metrics is unavailable')
  if (!metrics.body.includes('picimpact_api_requests_total') || !metrics.body.includes('picimpact_mqtt_connected')) throw new SmokeError('/metrics is missing required counters')
  if (/(?:password|secret|authorization|bearer|mqtt[_-](?:user|password)|credential)/i.test(metrics.body)) throw new SmokeError('/metrics contains secret-like output')
  return { health: health.response.status, ready: ready.response.status, readyState: readyJSON.status, metrics: metrics.response.status }
}

async function checkFrontend(origin) {
  const index = await request(origin, '/')
  if (index.response.status !== 200 || !index.response.headers.get('content-type')?.includes('text/html')) throw new SmokeError('frontend root did not return HTML')
  if (!/<div[^>]+id=["']root["']/i.test(index.body) || !/(?:src|href)=["'][^"']*\/assets\//i.test(index.body)) throw new SmokeError('frontend root is missing the SPA mount or asset reference')
  return index.response.status
}

export async function runSmoke(argv) {
  const options = parseArgs(argv)
  const backend = await checkBackend(options.backendURL, options.requireReady)
  const frontend = await checkFrontend(options.frontendURL)
  return { backend, frontend }
}

async function main(argv) {
  const result = await runSmoke(argv)
  process.stdout.write([
    'Deployment smoke passed.',
    `Backend /health: ${result.backend.health}`,
    `Backend /ready: ${result.backend.ready} (${result.backend.readyState})`,
    `Backend /metrics: ${result.backend.metrics}`,
    `Frontend /: ${result.frontend}`,
  ].join('\n') + '\n')
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`Deployment smoke failed: ${error instanceof SmokeError ? error.message : 'validation failed'}\n`)
    process.exitCode = 1
  })
}
