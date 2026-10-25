import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import { readFile } from 'node:fs/promises'
import { promisify } from 'node:util'
import { join } from 'node:path'
import { test } from 'node:test'
import { root } from '../legacy-node/src/paths.js'

const run = promisify(execFile)
const composeFile = join(root, 'deploy/eu/docker-compose.yml')
const exampleEnv = join(root, 'deploy/eu/.env.example')
const postgresInitFile = join(root, 'deploy/eu/postgres-init.sql')
const nginxConfigFile = join(root, 'deploy/eu/nginx/nginx.conf')
const mqttTemplateFile = join(root, 'deploy/eu/nginx/mqtt.conf.template')
const mqttEntrypointFile = join(root, 'deploy/eu/nginx/mqtt-entrypoint.sh')

async function composeSource() {
  return readFile(composeFile, 'utf8')
}

test('EU Compose owns PostgreSQL, Flowie, backend, web frontend, and mini artifacts', async () => {
  const source = await composeSource()
  const servicesBlock = source.match(/^services:\s*$([\s\S]*?)^volumes:\s*$/m)?.[1] ?? ''
  const services = [...servicesBlock.matchAll(/^  ([a-z][a-z0-9-]*):\s*$/gm)].map((match) => match[1])

  for (const service of ['postgres', 'flowie', 'backend', 'frontend', 'mini']) {
    assert.ok(services.includes(service), `missing ${service} service`)
  }
})

test('EU Compose source keeps Flowie on loopback host networking and gates the backend on healthy Flowie', async () => {
  const source = await composeSource()

  assert.match(source, /network_mode:\s*host/)
  assert.match(source, /FLOWIE_CONTROL_HOSTNAME}:127\.0\.0\.1/)
  assert.match(source, /flowie:\s*\r?\n\s+condition:\s*service_healthy/)
  assert.match(source, /flowie-data-init:\s*\r?\n\s+condition:\s*service_completed_successfully/)
  assert.match(source, /chown -R 10001:10001 \/state/)
  assert.match(source, /FRAME_MINIAPP_API_ORIGIN:\s*https:\/\/\$\{API_DOMAIN}/)
})

test('fresh EU PostgreSQL initializes the Flowie control schema before health succeeds', async () => {
  const source = await composeSource()
  const initSql = await readFile(postgresInitFile, 'utf8')

  assert.match(source, /\.\/postgres-init\.sql:\/docker-entrypoint-initdb\.d\/10-flowie-control\.sql:ro/)
  assert.match(initSql, /CREATE SCHEMA IF NOT EXISTS flowie_control AUTHORIZATION flowie_control;/)
})

test('EU edge terminates native MQTT TLS before proxying to private Flowie TCP', async () => {
  const [compose, nginx, mqtt, entrypoint] = await Promise.all([
    composeSource(), readFile(nginxConfigFile, 'utf8'),
    readFile(mqttTemplateFile, 'utf8'), readFile(mqttEntrypointFile, 'utf8'),
  ])
  assert.match(compose, /MQTT_TLS_PORT:\s*\$\{MQTT_TLS_PORT\}/)
  assert.match(compose, /FLOWIE_MQTT_PORT:\s*\$\{FLOWIE_MQTT_PORT\}/)
  assert.match(compose, /\.\/nginx\/nginx\.conf:\/etc\/nginx\/nginx\.conf:ro/)
  assert.match(compose, /\.\/nginx\/mqtt\.conf\.template:\/etc\/nginx\/mqtt\.conf\.template:ro/)
  assert.match(nginx, /stream\s*\{\s*include \/etc\/nginx\/stream\.d\/\*\.conf;/)
  assert.match(mqtt, /listen \$\{MQTT_TLS_PORT\} ssl;/)
  assert.match(mqtt, /proxy_pass 127\.0\.0\.1:\$\{FLOWIE_MQTT_PORT\};/)
  assert.match(mqtt, /ssl_certificate \/etc\/letsencrypt\/live\/\$\{ADMIN_DOMAIN\}\/fullchain\.pem;/)
  assert.match(entrypoint, /exec \/docker-entrypoint\.sh "\$@"/)
})

test('Docker Compose resolves the executable EU service model', async (t) => {
  try {
    await run('docker', ['compose', 'version'])
  } catch (error: any) {
    if (error?.code === 'ENOENT') {
      t.skip('Docker CLI is unavailable on this development host; EU validation runs this test with Docker')
      return
    }
    throw error
  }

  const result = await run('docker', [
    'compose',
    '--env-file', exampleEnv,
    '--profile', 'edge',
    '-f', composeFile,
    'config',
    '--format', 'json',
  ], {
    encoding: 'utf8',
    env: { ...process.env, FRAME_ADMIN_ENV_FILE: exampleEnv },
  })
  const model = JSON.parse(result.stdout)

  for (const service of ['postgres', 'flowie', 'backend', 'frontend', 'mini']) {
    assert.ok(model.services[service], `resolved model is missing ${service}`)
  }
  assert.equal(model.services.flowie.network_mode, 'host')
  assert.equal(model.services.backend.depends_on.flowie.condition, 'service_healthy')
  assert.equal(model.services.flowie.depends_on['flowie-data-init'].condition, 'service_completed_successfully')
  assert.equal(model.services.backend.network_mode, 'host')
  assert.equal(model.services.edge.network_mode, 'host')
  assert.equal(model.services.edge.environment.MQTT_TLS_PORT, '8883')
  const extraHosts = model.services.backend.extra_hosts
  const hostname = model.services.backend.environment.FLOWIE_CONTROL_HOSTNAME
  assert.ok(
    Array.isArray(extraHosts) ? extraHosts.some((entry: string) => entry.startsWith(`${hostname}=`) && entry.endsWith('127.0.0.1')) : extraHosts[hostname] === '127.0.0.1',
    'backend must resolve the Flowie certificate hostname to loopback',
  )
})
