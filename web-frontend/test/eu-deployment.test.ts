import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const euCompose = readFileSync(new URL('../../deploy/eu/docker-compose.yml', import.meta.url), 'utf8')
const euEdge = readFileSync(new URL('../../deploy/eu/nginx/default.conf.template', import.meta.url), 'utf8')
const euEnvExample = readFileSync(new URL('../../deploy/eu/.env.example', import.meta.url), 'utf8')

test('EU SPA build uses a relative same-origin API gateway for embedded browsers', () => {
  assert.match(euCompose, /VITE_API_BASE_URL:\s*\/gateway/)
  assert.doesNotMatch(euCompose, /VITE_WS_BASE_URL:/)
  assert.doesNotMatch(euCompose, /CONTENT_(?:URL|PATH):/)
  assert.match(euEnvExample, /^STORAGE_DRIVER=s3$/m)
  assert.match(euEnvExample, /^S3_ENDPOINT=https:\/\//m)
})

test('EU admin edge rewrites same-origin gateway API paths to the Go backend', () => {
  assert.match(euEdge, /server_name \$ADMIN_DOMAIN;[\s\S]*location \^~ \/gateway\/[\s\S]*rewrite \^\/gateway\/\(\.\*\)\$ \/api\/\$1 break;[\s\S]*proxy_pass http:\/\/\$backend_upstream;/)
  assert.doesNotMatch(euEdge, /proxy_set_header Upgrade|location \/api\/v1\/ws/)
})

test('EU admin edge reaches private backend and frontend listeners through host loopback', () => {
  assert.match(euCompose, /backend:[\s\S]*?network_mode:\s*host[\s\S]*?BACKEND_LISTEN_HOST:\s*127\.0\.0\.1/)
  assert.match(euCompose, /frontend:[\s\S]*?127\.0\.0\.1:4173:80/)
  assert.match(euEdge, /set \$backend_upstream 127\.0\.0\.1:8081;/)
  assert.match(euEdge, /set \$frontend_upstream 127\.0\.0\.1:4173;/)
  assert.match(euEdge, /proxy_pass http:\/\/\$backend_upstream;/)
  assert.match(euEdge, /proxy_pass http:\/\/\$frontend_upstream;/)
})

test('EU business edge retires public mini and field artifacts', () => {
  assert.match(euEdge, /location \^~ \/mini-artifacts\/ \{\s*return 404;/)
  assert.match(euEdge, /location \^~ \/field-artifacts\/ \{\s*return 404;/)
})

test('EU TLS edge enables HSTS on both public HTTPS hosts', () => {
  assert.equal((euEdge.match(/add_header Strict-Transport-Security/g) ?? []).length, 2)
  assert.match(euEdge, /add_header Strict-Transport-Security "max-age=31536000; includeSubDomains" always;/)
})

test('EU miniapp provider environment is templated and passed only through the backend env file', () => {
  for (const key of ['FRAME_WECHAT_APP_ID', 'FRAME_WECHAT_APP_SECRET', 'FRAME_ALIPAY_APP_ID', 'FRAME_ALIPAY_PRIVATE_KEY', 'FRAME_ALIPAY_PUBLIC_KEY']) {
    assert.match(euEnvExample, new RegExp(`^${key}=replace-with-`, 'm'))
  }
  assert.match(euCompose, /backend:[\s\S]*?env_file:\s*- \$\{FRAME_ADMIN_ENV_FILE:-\.env\}/)
})
