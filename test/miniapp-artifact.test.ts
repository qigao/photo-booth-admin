import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises'
import { promisify } from 'node:util'
import { join } from 'node:path'
import { test } from 'node:test'
import { root } from '../legacy-node/src/paths.js'

const run = promisify(execFile)
const script = join(root, 'miniapp/check-artifacts.mjs')

async function makeArtifactRoot(extra: Record<string, string> = {}) {
  const directory = await mkdtemp(join(process.env.TEMP ?? process.env.TMP ?? '.', 'frame-miniapp-artifact-'))
  for (const target of ['weapp', 'alipay']) {
    const targetRoot = join(directory, target)
    await mkdir(join(targetRoot, 'pages', 'home'), { recursive: true })
    await writeFile(join(targetRoot, 'app.js'), 'const apiOrigin = "https://miniapp.frame.local";', 'utf8')
    await writeFile(join(targetRoot, 'app.json'), '{"pages":["pages/home/index"]}', 'utf8')
    await writeFile(join(targetRoot, 'pages', 'home', 'index.js'), 'export default {}', 'utf8')
  }
  for (const [relative, content] of Object.entries(extra)) {
    await mkdir(join(directory, relative, '..'), { recursive: true })
    await writeFile(join(directory, relative), content, 'utf8')
  }
  return directory
}

test('miniapp artifact check accepts both targets and only reports redacted status', async () => {
  const directory = await makeArtifactRoot()
  try {
    const result = await run(process.execPath, [script, '--root', directory], { encoding: 'utf8' })
    assert.match(result.stdout, /artifact check passed/i)
    assert.match(result.stdout, /weapp.*alipay/is)
  } finally {
    await rm(directory, { recursive: true, force: true })
  }
})

test('miniapp artifact check rejects server secrets and missing targets without echoing values', async () => {
  const secret = 'FRAME_WECHAT_APP_SECRET=do-not-ship-this'
  const directory = await makeArtifactRoot({ 'weapp/config.js': secret })
  try {
    await assert.rejects(
      run(process.execPath, [script, '--root', directory], { encoding: 'utf8' }),
      (error: any) => {
        assert.equal(error.code, 1)
        assert.match(error.stderr, /weapp|server-only/i)
        assert.doesNotMatch(error.stderr, /do-not-ship-this/)
        return true
      },
    )
  } finally {
    await rm(directory, { recursive: true, force: true })
  }

  const missing = await makeArtifactRoot()
  await rm(join(missing, 'alipay'), { recursive: true, force: true })
  try {
    await assert.rejects(
      run(process.execPath, [script, '--root', missing], { encoding: 'utf8' }),
      (error: any) => {
        assert.equal(error.code, 1)
        assert.match(error.stderr, /alipay/i)
        return true
      },
    )
  } finally {
    await rm(missing, { recursive: true, force: true })
  }
})
