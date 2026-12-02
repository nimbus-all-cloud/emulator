import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const pagePath = fileURLToPath(new URL('../src/pages/dashboard/Chaos.jsx', import.meta.url))

test('chaos dashboard exposes ordered stateful scenario lifecycle', async () => {
  const page = await readFile(pagePath, 'utf8')
  assert.match(page, /\/api\/v1\/chaos\/scenarios/)
  assert.match(page, /\/scenarios\/\$\{scenario\.id\}\/reset/)
  assert.match(page, /Add stateful scenario/)
  assert.match(page, /scenario\.state\.transition/)
  assert.match(page, /scenario\.state\.completed/)
  assert.match(page, /Repeat after final phase/)
  assert.match(page, /status: 503/)
})
