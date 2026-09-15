import { mkdir, readFile, writeFile } from 'node:fs/promises'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const target = process.argv[2] || 'weapp'
const root = join(dirname(fileURLToPath(import.meta.url)), '..', 'dist', target)
const app = JSON.parse(await readFile(join(root, 'app.json'), 'utf8'))

for (const page of app.pages || []) {
  const stylesheet = join(root, `${page}.wxss`)
  await mkdir(dirname(stylesheet), { recursive: true })
  try {
    await writeFile(stylesheet, '', { flag: 'wx' })
  } catch (error) {
    if (error?.code !== 'EEXIST') throw error
  }
}

process.stdout.write(`Ensured page WXSS files for ${target}.\n`)
