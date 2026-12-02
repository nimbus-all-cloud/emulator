import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const dashboardRoot = fileURLToPath(new URL('..', import.meta.url))

test('dashboard mounts the fidelity workspace', async () => {
  const [app, layout, page] = await Promise.all([
    readFile(`${dashboardRoot}/src/App.jsx`, 'utf8'),
    readFile(`${dashboardRoot}/src/pages/dashboard/DashboardLayout.jsx`, 'utf8'),
    readFile(`${dashboardRoot}/src/pages/dashboard/Fidelity.jsx`, 'utf8'),
  ])
  assert.match(app, /path="fidelity"/)
  assert.match(layout, /labelKey: 'nav\.fidelity'/)
  assert.match(page, /Capture, replay, and live replication/)
})

test('fidelity page covers lifecycle, evidence, and replication controls', async () => {
  const page = await readFile(`${dashboardRoot}/src/pages/dashboard/Fidelity.jsx`, 'utf8')
  for (const endpoint of [
    '/api/v1/fidelity/captures',
    '/api/v1/fidelity/replays',
    '/api/v1/fidelity/replication/sources',
    '/inventory',
    '/diffs',
    '/runs',
  ]) assert.match(page, new RegExp(endpoint.replaceAll('/', '\\/')))
  assert.match(page, /authorization_configured/)
  assert.doesNotMatch(page, /source\.authorization_env/)
  assert.match(page, /Replay isolated/)
  assert.match(page, /Prune missing source-owned resources/)
  assert.match(page, /canMutate && capture\.status/)
  assert.match(page, /source\.mode === 'push' && canMutate/)
  assert.match(page, /Viewer access is read-only/)
})
