import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { root } from './repo-root.js'

test('the deployment packages and offline migration tools have independent entry points', () => {
  assert.equal(JSON.parse(readFileSync(join(root, 'package.json'), 'utf8')).name, 'frame-admin')
  assert.ok(existsSync(join(root, 'tools/migration-export.ts')))
  assert.ok(existsSync(join(root, 'miniapp/package.json')))
  assert.ok(existsSync(join(root, 'field-miniapp/package.json')))
  assert.ok(existsSync(join(root, 'web-frontend/package.json')))
  assert.ok(existsSync(join(root, 'web-backend/go.mod')))
})
