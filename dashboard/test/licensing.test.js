import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const root = fileURLToPath(new URL('..', import.meta.url))

test('settings exposes signed license state, grace, caps and feature entitlements', async () => {
  const [component, settings] = await Promise.all([
    readFile(`${root}/src/pages/dashboard/License.jsx`, 'utf8'),
    readFile(`${root}/src/pages/dashboard/Settings.jsx`, 'utf8'),
  ])
  assert.match(settings, /<License\s*\/>/)
  assert.match(component, /api\('\/api\/v1\/license'\)/)
  for (const field of ['state', 'enforcement', 'grace_ends_at', 'read_only', 'max_workspaces', 'features']) {
    assert.match(component, new RegExp(`status\\.${field}`))
  }
  assert.match(component, /reads, exports, and cleanup remain available/i)
})
