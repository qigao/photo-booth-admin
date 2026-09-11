import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import { basename, join } from 'node:path'
import { test } from 'node:test'
import { legacyRoot, root } from '../legacy-node/src/paths.js'

test('legacy Node runtime is isolated from the three deployment packages', () => {
  assert.equal(basename(root), 'admin')
  assert.equal(basename(legacyRoot), 'legacy-node')
  assert.ok(existsSync(join(legacyRoot, 'src/server.ts')))
  assert.ok(existsSync(join(root, 'miniapp/package.json')))
  assert.ok(existsSync(join(root, 'web-frontend/package.json')))
  assert.ok(existsSync(join(root, 'web-backend/go.mod')))
})
