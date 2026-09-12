import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const euCompose = readFileSync(new URL('../../deploy/eu/docker-compose.yml', import.meta.url), 'utf8')
const euEdge = readFileSync(new URL('../../deploy/eu/nginx/default.conf.template', import.meta.url), 'utf8')

test('EU SPA build uses the admin origin for API and realtime requests', () => {
  assert.match(euCompose, /VITE_API_BASE_URL:\s*https:\/\/\$\{ADMIN_DOMAIN\}/)
  assert.match(euCompose, /VITE_WS_BASE_URL:\s*wss:\/\/\$\{ADMIN_DOMAIN\}/)
  assert.match(euCompose, /CONTENT_URL:\s*https:\/\/\$\{ADMIN_DOMAIN\}\/api\/v1\/media/)
})

test('EU admin edge proxies same-origin API and websocket paths to the Go backend', () => {
  assert.match(euEdge, /server_name \$ADMIN_DOMAIN;[\s\S]*location \^~ \/api\/[\s\S]*proxy_pass http:\/\/backend:8081;/)
  assert.match(euEdge, /location \^~ \/api\/[\s\S]*proxy_set_header Upgrade \$http_upgrade;[\s\S]*proxy_set_header Connection \$connection_upgrade;/)
})
