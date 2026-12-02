import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const sessionsPath = fileURLToPath(new URL('../src/pages/dashboard/Sessions.jsx', import.meta.url))

test('test sessions exposes the explicit built-in Terratest runner command', async () => {
  const source = await readFile(sessionsPath, 'utf8')

  assert.match(source, /Built-in Terratest runner/)
  assert.match(source, /ghcr\.io\/nimbus-emulator\/emulator:1\.1\.0 test --module \/workspace/)
  assert.match(source, /--junit \/workspace\/junit\.xml/)
  assert.match(source, /--evidence \/workspace\/nimbus-evidence\.tar\.gz/)
  assert.match(source, /<CopyButton text=\{BUILT_IN_TEST_COMMAND\}/)
  assert.match(source, /dashboard cannot remotely execute repository code/)
})
