import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const DOMAIN_KEYS = ['ADMIN_DOMAIN', 'API_DOMAIN', 'PUBLIC_BASE_DOMAIN']
const URL_KEYS = ['FLOWIE_CONTROL_URL', 'FLOWIE_MANAGEMENT_RPC_URL']
const REQUIRED_KEYS = [
  'ADMIN_DOMAIN',
  'API_DOMAIN',
  'PUBLIC_BASE_DOMAIN',
  'ACME_EMAIL',
  'DATABASE_URL',
  'CONFIG_DATABASE_URL',
  'JWT_SECRET',
  'MQTT_BROKER',
  'MQTT_USER',
  'MQTT_PASSWORD',
  'FLOWIE_CONTROL_URL',
  'FLOWIE_MANAGEMENT_RPC_URL',
  'FLOWIE_MANAGEMENT_PRINCIPAL',
  'FLOWIE_DEFAULT_DOMAIN_PASSWORD',
  'FLOWIE_AUTH_SERVICE_ID',
  'FLOWIE_AUTH_SERVICE_DOMAIN',
  'FLOWIE_AUTH_SERVICE_TOKEN',
]
const SECRET_KEYS = [
  'JWT_SECRET',
  'MQTT_PASSWORD',
  'FLOWIE_DEFAULT_DOMAIN_PASSWORD',
  'FLOWIE_AUTH_SERVICE_TOKEN',
  'FRAME_BOOTSTRAP_ADMIN_PASSWORD',
]

export class ConfigError extends Error {}

function unquote(value) {
  const trimmed = value.trim()
  if (trimmed.length >= 2 && trimmed.startsWith('"') && trimmed.endsWith('"')) {
    try {
      return JSON.parse(trimmed)
    } catch {
      throw new ConfigError('invalid quoted value')
    }
  }
  if (trimmed.length >= 2 && trimmed.startsWith("'") && trimmed.endsWith("'")) {
    return trimmed.slice(1, -1).replaceAll("\\'", "'")
  }
  return trimmed
}

export function parseEnv(text) {
  const values = {}
  for (const [index, rawLine] of text.replaceAll('\r\n', '\n').split('\n').entries()) {
    const line = rawLine.trim()
    if (!line || line.startsWith('#')) continue
    const match = /^(?:export\s+)?([A-Z][A-Z0-9_]*)=(.*)$/.exec(line)
    if (!match) throw new ConfigError(`invalid environment line ${index + 1}`)
    const [, key, rawValue] = match
    if (Object.hasOwn(values, key)) throw new ConfigError(`duplicate environment key ${key}`)
    try {
      values[key] = unquote(rawValue)
    } catch (error) {
      if (error instanceof ConfigError) throw new ConfigError(`${error.message} for ${key}`)
      throw error
    }
  }
  return values
}

function hasPlaceholder(value) {
  return /(?:replace-with|changeme|example\.com|example\.test)/i.test(value)
}

function ensureDomain(values, key) {
  const value = values[key]
  if (!value || /[\s/:?#]/.test(value)) throw new ConfigError(`${key} must be a bare DNS name`)
  try {
    const parsed = new URL(`https://${value}`)
    if (parsed.hostname !== value || parsed.pathname !== '/' || parsed.search || parsed.hash) {
      throw new Error('not a bare hostname')
    }
  } catch {
    throw new ConfigError(`${key} must be a bare DNS name`)
  }
}

function ensureUrl(values, key) {
  try {
    const parsed = new URL(values[key])
    if (parsed.protocol !== 'https:' || !parsed.hostname || parsed.username || parsed.password || parsed.hash) {
      throw new Error('unsafe URL')
    }
    if (key === 'FLOWIE_CONTROL_URL' && (parsed.pathname !== '/' || parsed.search)) throw new Error('control URL must be an origin')
    if (key === 'FLOWIE_MANAGEMENT_RPC_URL' && (parsed.pathname === '/' || parsed.search)) throw new Error('RPC URL must contain a path')
  } catch {
    throw new ConfigError(`${key} must be an HTTPS URL with the required path shape and without credentials or fragments`)
  }
}

export function validateConfig(values) {
  for (const key of REQUIRED_KEYS) {
    if (!values[key]) throw new ConfigError(`${key} is required`)
  }
  for (const [key, value] of Object.entries(values)) {
    if (hasPlaceholder(value)) throw new ConfigError(`${key} still contains a placeholder`)
    if (value.includes('\r') || value.includes('\n')) throw new ConfigError(`${key} contains a line break`)
  }
  for (const key of DOMAIN_KEYS) ensureDomain(values, key)
  if (values.ADMIN_DOMAIN === values.API_DOMAIN) throw new ConfigError('ADMIN_DOMAIN and API_DOMAIN must differ')
  for (const key of URL_KEYS) ensureUrl(values, key)
  const controlOrigin = new URL(values.FLOWIE_CONTROL_URL).origin
  if (new URL(values.FLOWIE_MANAGEMENT_RPC_URL).origin !== controlOrigin) {
    throw new ConfigError('FLOWIE_MANAGEMENT_RPC_URL must use the FLOWIE_CONTROL_URL origin')
  }
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(values.ACME_EMAIL)) throw new ConfigError('ACME_EMAIL must be an email address')
  if (values.JWT_SECRET.length < 32) throw new ConfigError('JWT_SECRET must contain at least 32 characters')
  if (values.MQTT_PASSWORD.length < 12) throw new ConfigError('MQTT_PASSWORD must contain at least 12 characters')
  if (values.FLOWIE_DEFAULT_DOMAIN_PASSWORD.length < 12) throw new ConfigError('FLOWIE_DEFAULT_DOMAIN_PASSWORD must contain at least 12 characters')
  if (values.FLOWIE_AUTH_SERVICE_TOKEN.length < 16) throw new ConfigError('FLOWIE_AUTH_SERVICE_TOKEN must contain at least 16 characters')
  if (values.FRAME_BOOTSTRAP_ADMIN_PASSWORD && values.FRAME_BOOTSTRAP_ADMIN_PASSWORD.length < 12) {
    throw new ConfigError('FRAME_BOOTSTRAP_ADMIN_PASSWORD must contain at least 12 characters when supplied')
  }
  const seenSecrets = new Map()
  for (const key of SECRET_KEYS) {
    const value = values[key]
    if (!value) continue
    if (seenSecrets.has(value)) throw new ConfigError(`${key} must not reuse another server secret`)
    seenSecrets.set(value, key)
  }
  return values
}

export function summary(values) {
  const configuredSecrets = SECRET_KEYS.filter((key) => Boolean(values[key])).length
  return [
    'EU deployment configuration valid.',
    `Admin domain: ${values.ADMIN_DOMAIN}`,
    `API domain: ${values.API_DOMAIN}`,
    `Server-only secret values configured: ${configuredSecrets} (redacted)`,
  ].join('\n')
}

function usage() {
  return 'Usage: node deploy/eu/validate-config.mjs --config-file <path>'
}

async function main(argv) {
  const envIndex = argv.indexOf('--config-file')
  if (envIndex < 0 || !argv[envIndex + 1] || argv.length !== envIndex + 2) {
    throw new ConfigError(usage())
  }
  let text
  try {
    text = await readFile(argv[envIndex + 1], 'utf8')
  } catch {
    throw new ConfigError('cannot read the environment file')
  }
  const values = validateConfig(parseEnv(text))
  process.stdout.write(`${summary(values)}\n`)
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`Deployment configuration invalid: ${error instanceof ConfigError ? error.message : 'validation failed'}\n`)
    process.exitCode = 1
  })
}
