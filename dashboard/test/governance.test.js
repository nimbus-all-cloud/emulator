import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const dashboardRoot = fileURLToPath(new URL('..', import.meta.url))

test('dashboard mounts the governance workspace', async () => {
  const [app, layout, page] = await Promise.all([
    readFile(`${dashboardRoot}/src/App.jsx`, 'utf8'),
    readFile(`${dashboardRoot}/src/pages/dashboard/DashboardLayout.jsx`, 'utf8'),
    readFile(`${dashboardRoot}/src/pages/dashboard/Governance.jsx`, 'utf8'),
  ])
  assert.match(app, /path="governance"/)
  assert.match(layout, /labelKey: 'nav\.governance'/)
  assert.match(page, /Workspace quotas, usage chargeback/)
})

test('governance page covers controls, exports, SIEM, and diagnostics', async () => {
  const page = await readFile(`${dashboardRoot}/src/pages/dashboard/Governance.jsx`, 'utf8')
  for (const endpoint of [
    '/api/v1/governance/status',
    '/api/v1/governance/quota',
    '/api/v1/governance/usage',
    '/api/v1/governance/locks',
    '/api/v1/governance/retention/runs',
    '/api/v1/governance/siem/sinks',
    '/api/v1/governance/support-bundle',
  ]) assert.match(page, new RegExp(endpoint.replaceAll('/', '\\/')))
  assert.match(page, /format: kind/)
  assert.match(page, /X-Nimbus-Lock-Owner/)
  assert.match(page, /headers: owner/)
  assert.match(page, /HMAC-SHA256/)
  assert.match(page, /principal\?\.role === 'admin'/)
})
