import { lstat, readFile, readdir } from 'node:fs/promises'
import { dirname, join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const TARGETS = ['weapp', 'alipay']
const SECRET_PATTERN = /(?:JWT_SECRET|MQTT_(?:USER|PASSWORD)|FRAME_(?:WECHAT|ALIPAY)_(?:APP_SECRET|PRIVATE_KEY|PUBLIC_KEY)|AWS_SECRET_ACCESS_KEY|DATABASE_URL|FLOWIE_(?:CONTROL_URL|MANAGEMENT|DEFAULT_DOMAIN_PASSWORD|AUTH_SERVICE_TOKEN)|BEGIN [A-Z ]*PRIVATE KEY)/i
const FORBIDDEN_FILE_PATTERN = /(?:^|[._-])(?:\.env|secret|private[-_]?key|credentials?)(?:$|[._-])|\.(?:pem|key|p12|pfx)$/i

export class ArtifactError extends Error {}

async function filesUnder(directory) {
  const entries = await readdir(directory, { withFileTypes: true })
  const files = []
  for (const entry of entries) {
    const path = join(directory, entry.name)
    if (entry.isSymbolicLink()) throw new ArtifactError('artifact contains a symbolic link')
    if (entry.isDirectory()) files.push(...await filesUnder(path))
    else if (entry.isFile()) files.push(path)
    else throw new ArtifactError('artifact contains an unsupported filesystem entry')
  }
  return files
}

async function checkTarget(root, target) {
  const targetRoot = join(root, target)
  let stat
  try {
    stat = await lstat(targetRoot)
  } catch {
    throw new ArtifactError(`${target} artifact directory is missing`)
  }
  if (!stat.isDirectory()) throw new ArtifactError(`${target} artifact is not a directory`)
  for (const required of ['app.js', 'app.json']) {
    try {
      const requiredStat = await lstat(join(targetRoot, required))
      if (!requiredStat.isFile()) throw new Error('not a file')
    } catch {
      throw new ArtifactError(`${target} artifact is missing ${required}`)
    }
  }
  try {
    const app = JSON.parse(await readFile(join(targetRoot, 'app.json'), 'utf8'))
    if (!Array.isArray(app.pages) || app.pages.length === 0) throw new Error('pages missing')
  } catch {
    throw new ArtifactError(`${target} app.json has no valid page list`)
  }
  const files = await filesUnder(targetRoot)
  for (const file of files) {
    const name = relative(targetRoot, file)
    if (FORBIDDEN_FILE_PATTERN.test(name)) throw new ArtifactError(`${target} artifact contains a forbidden credential file`)
    let content
    try {
      const fileStat = await lstat(file)
      if (fileStat.size > 10 * 1024 * 1024) throw new Error('too large')
      content = await readFile(file, 'utf8')
    } catch (error) {
      if (error instanceof ArtifactError) throw error
      throw new ArtifactError(`${target} artifact contains an unreadable or oversized file`)
    }
    if (SECRET_PATTERN.test(content)) throw new ArtifactError(`${target} artifact contains server-only secret material`)
  }
  return files.length
}

export async function checkArtifacts(root) {
  const counts = {}
  for (const target of TARGETS) counts[target] = await checkTarget(root, target)
  return counts
}

function parseArgs(argv) {
  if (argv.length === 0) return join(dirname(fileURLToPath(import.meta.url)), 'dist')
  if (argv.length === 2 && argv[0] === '--root' && argv[1]) return argv[1]
  throw new ArtifactError('Usage: node miniapp/check-artifacts.mjs [--root <dist-root>]')
}

async function main(argv) {
  const root = parseArgs(argv)
  const counts = await checkArtifacts(root)
  process.stdout.write(`Miniapp artifact check passed. weapp: ${counts.weapp} files; alipay: ${counts.alipay} files.\n`)
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  main(process.argv.slice(2)).catch((error) => {
    process.stderr.write(`Miniapp artifact check failed: ${error instanceof ArtifactError ? error.message : 'validation failed'}\n`)
    process.exitCode = 1
  })
}
