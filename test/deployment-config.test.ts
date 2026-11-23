import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { promisify } from 'node:util'
import { join } from 'node:path'
import { test } from 'node:test'
import { root } from './repo-root.js'

const run = promisify(execFile)
const script = join(root, 'deploy/eu/validate-config.mjs')

const validEnv = `
FRAME_ADMIN_IMAGE_TAG=dev
ADMIN_DOMAIN=admin.frame.local
API_DOMAIN=api.frame.local
PUBLIC_BASE_DOMAIN=frame.local
WEBAUTHN_RP_NAME=Frame Admin
ACME_EMAIL=ops@frame.local
DATABASE_URL=postgresql://frame_admin:dedicated-test-secret@localhost:5432/frame_admin?sslmode=verify-full&sslrootcert=/run/secrets/postgres-ca.pem
STORAGE_DRIVER=s3
S3_ENDPOINT=https://files.frame.local
S3_ACCESS_KEY=frame-admin-data
S3_SECRET_KEY=long-unique-rustfs-data-secret
S3_BUCKET=gallery
JWT_SECRET=0123456789abcdef0123456789abcdef0123456789abcdef
FRAME_BOOTSTRAP_ADMIN_USERNAME=admin
FRAME_BOOTSTRAP_ADMIN_PASSWORD=another-long-bootstrap-password
MQTT_BROKER=mqtt.frame.local
MQTT_USER=frame-admin
MQTT_PASSWORD=long-mqtt-password
MQTT_CLIENT_ID=frame-admin-backend
POSTGRES_DB=flowie_control
POSTGRES_USER=flowie_control
POSTGRES_PASSWORD=a-long-unique-postgres-password
POSTGRES_PORT=5432
PICIMPACT_DOMAIN=booth
FLOWIE_SERVER_IMAGE=flowie-server:84e31d3-eu-live-20260904
FLOWIE_DATA_DIR=/srv/frame-admin/flowie
FLOWIE_CONTROL_HOSTNAME=flowie.frame.local
FLOWIE_CONTROL_PORT=8443
FLOWIE_MQTT_PORT=18883
MQTT_TLS_PORT=8883
FLOWIE_CONTROL_URL=https://flowie.frame.local
FLOWIE_MANAGEMENT_RPC_URL=https://flowie.frame.local/rpc
FLOWIE_MANAGEMENT_PRINCIPAL=frame-admin
FLOWIE_DEFAULT_DOMAIN_PASSWORD=long-flowie-domain-password
FLOWIE_AUTH_SERVICE_ID=frame-auth
FLOWIE_AUTH_SERVICE_DOMAIN=auth.frame.local
FLOWIE_AUTH_SERVICE_TOKEN=long-flowie-token
`

async function withEnv(contents: string, args: string[] = []) {
  const directory = await mkdtemp(join(process.env.TEMP ?? process.env.TMP ?? '.', 'frame-deploy-config-'))
  const file = join(directory, '.env')
  await writeFile(file, contents, 'utf8')
  try {
    return await run(process.execPath, [script, '--config-file', file, ...args], { encoding: 'utf8' })
  } finally {
    await rm(directory, { recursive: true, force: true })
  }
}

test('EU deployment config accepts a complete server-only environment without echoing secrets', async () => {
  const result = await withEnv(validEnv)
  assert.match(result.stdout, /configuration valid/i)
  assert.doesNotMatch(result.stdout, /0123456789abcdef/)
  assert.doesNotMatch(result.stdout, /another-long-bootstrap-password/)
  assert.doesNotMatch(result.stdout, /long-unique-rustfs-data-secret/)
  assert.doesNotMatch(result.stdout, /dedicated-test-secret/)
  assert.match(result.stdout, /admin\.frame\.local/)
})

test('EU deployment requires dedicated PostgreSQL with verified TLS and rejects the old settings database', async () => {
  for (const changed of [
    validEnv.replace(/^DATABASE_URL=.*$/m, 'DATABASE_URL=/data/picimpact.db'),
    validEnv.replace('/frame_admin?', '/flowie_control?'),
    validEnv.replace('sslmode=verify-full', 'sslmode=disable'),
    validEnv + 'CONFIG_DATABASE_URL=/data/picimpact_config.db\n',
  ]) {
    await assert.rejects(withEnv(changed), (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /DATABASE_URL/)
      assert.doesNotMatch(error.stderr, /dedicated-test-secret/)
      return true
    })
  }
})

test('EU deployment config requires RustFS S3 and an HTTPS origin without exposing credentials', async () => {
  for (const changed of [
    validEnv.replace('STORAGE_DRIVER=s3', 'STORAGE_DRIVER=local'),
    validEnv.replace('STORAGE_DRIVER=s3\n', ''),
  ]) {
    await assert.rejects(withEnv(changed), (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /STORAGE_DRIVER/)
      return true
    })
  }
  await assert.rejects(
    withEnv(validEnv.replace('S3_ENDPOINT=https://files.frame.local', 'S3_ENDPOINT=https://user:secret@files.frame.local/path')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /S3_ENDPOINT/)
      assert.doesNotMatch(error.stderr, /user:secret/)
      return true
    },
  )
  await assert.rejects(
    withEnv(validEnv.replace('S3_SECRET_KEY=long-unique-rustfs-data-secret', 'S3_SECRET_KEY=short')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /S3_SECRET_KEY/)
      assert.doesNotMatch(error.stderr, /short/)
      return true
    },
  )
})

test('EU deployment config rejects placeholders and unsafe domains without echoing values', async () => {
  await assert.rejects(
    withEnv(validEnv.replace('JWT_SECRET=0123456789abcdef0123456789abcdef0123456789abcdef', 'JWT_SECRET=replace-with-a-long-random-jwt-secret')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /JWT_SECRET/i)
      assert.doesNotMatch(error.stderr, /replace-with-a-long-random-jwt-secret/)
      return true
    },
  )
  await assert.rejects(
    withEnv(validEnv.replace('ADMIN_DOMAIN=admin.frame.local', 'ADMIN_DOMAIN=https://admin.frame.local/path')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /ADMIN_DOMAIN/i)
      assert.doesNotMatch(error.stderr, /https:\/\/admin\.frame\.local\/path/)
      return true
    },
  )
})

test('EU deployment config rejects duplicate keys and weak JWT secrets', async () => {
  await assert.rejects(
    withEnv(validEnv.replace('PUBLIC_BASE_DOMAIN=frame.local', 'PUBLIC_BASE_DOMAIN=frame.local\nADMIN_DOMAIN=duplicate.frame.local')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /duplicate/i)
      return true
    },
  )
  await assert.rejects(
    withEnv(validEnv.replace('JWT_SECRET=0123456789abcdef0123456789abcdef0123456789abcdef', 'JWT_SECRET=short')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /JWT_SECRET/i)
      return true
    },
  )
})

test('EU deployment config keeps Flowie management RPC on the configured control origin', async () => {
  await assert.rejects(
    withEnv(validEnv.replace('FLOWIE_MANAGEMENT_RPC_URL=https://flowie.frame.local/rpc', 'FLOWIE_MANAGEMENT_RPC_URL=https://other.frame.local/rpc')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /FLOWIE_MANAGEMENT_RPC_URL/i)
      assert.doesNotMatch(error.stderr, /other\.frame\.local/)
      return true
    },
  )
})

test('EU deployment config requires an immutable Flowie image without leaking it', async () => {
  await assert.rejects(
    withEnv(validEnv.replace('FLOWIE_SERVER_IMAGE=flowie-server:84e31d3-eu-live-20260904', 'FLOWIE_SERVER_IMAGE=registry.internal/flowie:latest')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /FLOWIE_SERVER_IMAGE/i)
      assert.doesNotMatch(error.stderr, /registry\.internal/)
      return true
    },
  )
  await assert.rejects(
    withEnv(validEnv.replace('FLOWIE_DATA_DIR=/srv/frame-admin/flowie', 'FLOWIE_DATA_DIR=relative/flowie')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /FLOWIE_DATA_DIR/i)
      assert.doesNotMatch(error.stderr, /relative\/flowie/)
      return true
    },
  )
})

test('EU deployment config rejects invalid private service ports and weak PostgreSQL secrets', async () => {
  await assert.rejects(
    withEnv(validEnv.replace('FLOWIE_MQTT_PORT=18883', 'FLOWIE_MQTT_PORT=0')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /FLOWIE_MQTT_PORT/i)
      return true
    },
  )
  await assert.rejects(
    withEnv(validEnv.replace('MQTT_TLS_PORT=8883', 'MQTT_TLS_PORT=18883')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /MQTT_TLS_PORT/i)
      return true
    },
  )
  await assert.rejects(
    withEnv(validEnv.replace('MQTT_TLS_PORT=8883', 'MQTT_TLS_PORT=8443')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /MQTT_TLS_PORT/i)
      return true
    },
  )
  await assert.rejects(
    withEnv(validEnv.replace('POSTGRES_PASSWORD=a-long-unique-postgres-password', 'POSTGRES_PASSWORD=weak')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /POSTGRES_PASSWORD/i)
      assert.doesNotMatch(error.stderr, /weak/)
      return true
    },
  )
})

test('EU deployment config requires the Flowie control database identity and business domain', async () => {
  await assert.rejects(
    withEnv(validEnv.replace('POSTGRES_DB=flowie_control', 'POSTGRES_DB=other_database')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /POSTGRES_DB/i)
      return true
    },
  )
  await assert.rejects(
    withEnv(validEnv.replace('PICIMPACT_DOMAIN=booth', 'PICIMPACT_DOMAIN=booth/dev')),
    (error: any) => {
      assert.equal(error.code, 1)
      assert.match(error.stderr, /PICIMPACT_DOMAIN/i)
      assert.doesNotMatch(error.stderr, /booth\/dev/)
      return true
    },
  )
})
