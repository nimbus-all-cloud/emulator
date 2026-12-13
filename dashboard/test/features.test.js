import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const featuresPath = fileURLToPath(new URL('../src/features.jsx', import.meta.url))
const appPath = fileURLToPath(new URL('../src/App.jsx', import.meta.url))
const layoutPath = fileURLToPath(new URL('../src/pages/dashboard/DashboardLayout.jsx', import.meta.url))
const overviewPath = fileURLToPath(new URL('../src/pages/dashboard/Overview.jsx', import.meta.url))
const resourcesPath = fileURLToPath(new URL('../src/pages/dashboard/Resources.jsx', import.meta.url))
const serviceIconPath = fileURLToPath(new URL('../src/components/ServiceIcon.jsx', import.meta.url))

test('dashboard exposes all 8 Flagsmith module feature keys with safe defaults', async () => {
  const source = await readFile(featuresPath, 'utf8')
  for (const key of [
    'dashboard',
    'dashboard_topology',
    'dashboard_terraform_import',
    'dashboard_sidebar',
    'dashboard_service_icons',
    'dashboard_service_catalog',
    'dashboard_resource_selection',
    'dashboard_overview_layout',
    'dashboard_marketplace',
  ]) {
    assert.match(source, new RegExp(`${key}:\\s*true`))
  }
  assert.match(source, /api\('\/api\/v1\/features'\)/)
  assert.match(source, /useAuth/)
  assert.match(source, /canPoll\s*=\s*!authLoading\s*&&\s*\(!authEnabled\s*\|\|\s*Boolean\(principal\)\)/)
})

test('dashboard components wire every Flagsmith module flag', async () => {
  const [app, layout, overview, resources, serviceIcon] = await Promise.all([
    readFile(appPath, 'utf8'),
    readFile(layoutPath, 'utf8'),
    readFile(overviewPath, 'utf8'),
    readFile(resourcesPath, 'utf8'),
    readFile(serviceIconPath, 'utf8'),
  ])

  assert.match(app, /FeaturesProvider/)
  assert.match(app, /dashboard_topology/)
  assert.match(app, /dashboard_terraform_import/)
  assert.match(app, /dashboard_marketplace/)
  assert.match(layout, /dashboard_sidebar/)
  assert.match(overview, /dashboard_overview_layout/)
  assert.match(resources, /dashboard_service_catalog/)
  assert.match(resources, /dashboard_resource_selection/)
  assert.match(serviceIcon, /dashboard_service_icons/)
})
