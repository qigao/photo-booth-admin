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
    '-f', composeFile,
    'config',
    '--format', 'json',
  ], { encoding: 'utf8' })
  const model = JSON.parse(result.stdout)

  for (const service of ['postgres', 'flowie', 'backend', 'frontend', 'mini']) {
    assert.ok(model.services[service], `resolved model is missing ${service}`)
  }
  assert.equal(model.services.flowie.network_mode, 'host')
  assert.equal(model.services.backend.depends_on.flowie.condition, 'service_healthy')
  assert.equal(model.services.flowie.depends_on['flowie-data-init'].condition, 'service_completed_successfully')
  assert.equal(model.services.backend.network_mode, 'host')
  const extraHosts = model.services.backend.extra_hosts
  const hostname = model.services.backend.environment.FLOWIE_CONTROL_HOSTNAME
  assert.ok(
    Array.isArray(extraHosts) ? extraHosts.some((entry: string) => entry.startsWith(`${hostname}=`) && entry.endsWith('127.0.0.1')) : extraHosts[hostname] === '127.0.0.1',
    'backend must resolve the Flowie certificate hostname to loopback',
  )
})
