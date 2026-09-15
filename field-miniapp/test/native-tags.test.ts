import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'

test('miniapp pages use Taro-native layout tags', async () => {
  const root = join(process.cwd(), 'src', 'pages')
  const files = ['home/index.tsx', 'device/index.tsx', 'login/index.tsx', 'ticket/index.tsx']
  for (const file of files) {
    const source = await readFile(join(root, file), 'utf8')
    assert.equal(/<(?:div|section|span|strong|label)(?:\s|>)/i.test(source), false, `${file} contains an HTML layout tag unsupported by the miniapp compiler`)
  }
})
