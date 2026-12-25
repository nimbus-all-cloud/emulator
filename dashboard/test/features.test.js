import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import {
  destinationEnabled,
  routeFeatures,
  SIDE_MENU_DESTINATIONS,
  visibleDestinations,
} from '../src/sideMenu.js'

const EXPECTED_SIDE_MENU = {
  overview: 'dashboard_side_menu_overview',
  resources: 'dashboard_side_menu_resources',
  topology: 'dashboard_side_menu_topology',
  services: 'dashboard_side_menu_services',
  requests: 'dashboard_side_menu_requests',
  observability: 'dashboard_side_menu_observability',
  governance: 'dashboard_side_menu_governance',
  fidelity: 'dashboard_side_menu_fidelity',
  sessions: 'dashboard_side_menu_sessions',
  cost: 'dashboard_side_menu_cost',
  terraform: 'dashboard_side_menu_terraform',
  marketplace: 'dashboard_side_menu_marketplace',
  chaos: 'dashboard_side_menu_chaos',
  workspaces: 'dashboard_side_menu_workspaces',
  settings: 'dashboard_side_menu_settings',
}

const featuresPath = fileURLToPath(new URL('../src/features.jsx', import.meta.url))
const appPath = fileURLToPath(new URL('../src/App.jsx', import.meta.url))
const layoutPath = fileURLToPath(new URL('../src/pages/dashboard/DashboardLayout.jsx', import.meta.url))
const overviewPath = fileURLToPath(new URL('../src/pages/dashboard/Overview.jsx', import.meta.url))
const resourcesPath = fileURLToPath(new URL('../src/pages/dashboard/Resources.jsx', import.meta.url))
const serviceIconPath = fileURLToPath(new URL('../src/components/ServiceIcon.jsx', import.meta.url))

test('dashboard exposes all Flagsmith feature keys with safe defaults', async () => {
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
    ...Object.values(EXPECTED_SIDE_MENU),
  ]) {
    assert.match(source, new RegExp(`${key}:\\s*true`))
  }
  assert.match(source, /marketplace_engine_comparison_reports:\s*false/)
  assert.match(source, /public_conformance_score_portal:\s*false/)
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
  assert.match(app, /SIDE_MENU_DESTINATIONS/)
  assert.match(app, /FeatureGateRoute flags=\{routeFeatures\(destination\('overview'\)\)\}/)
  assert.match(layout, /visibleDestinations/)
  for (const { path, aliases = [] } of SIDE_MENU_DESTINATIONS) {
    for (const route of [path, ...aliases]) {
      assert.match(app, new RegExp(`path="${route}" element=\\{<FeatureGateRoute flags=\\{routeFeatures\\(destination\\('${path}'\\)\\)\\}`))
    }
  }
  assert.match(layout, /dashboard_sidebar/)
  assert.match(overview, /dashboard_overview_layout/)
  assert.match(resources, /dashboard_service_catalog/)
  assert.match(resources, /dashboard_resource_selection/)
  assert.match(serviceIcon, /dashboard_service_icons/)
})


test('side-menu registry is complete, unique, and includes the session deep link', () => {
  assert.equal(SIDE_MENU_DESTINATIONS.length, 15)
  assert.deepEqual(
    Object.fromEntries(SIDE_MENU_DESTINATIONS.map(({ path, menuKey }) => [path, menuKey])),
    EXPECTED_SIDE_MENU,
  )
  assert.equal(new Set(SIDE_MENU_DESTINATIONS.map(({ menuKey }) => menuKey)).size, 15)
  assert.deepEqual(SIDE_MENU_DESTINATIONS.find(({ path }) => path === 'sessions').aliases, ['sessions/:sessionId'])
})

test('each side-menu key independently controls only its menu item and routes', () => {
  const enabled = Object.fromEntries(Object.values(EXPECTED_SIDE_MENU).map((key) => [key, true]))
  assert.deepEqual(visibleDestinations(enabled), SIDE_MENU_DESTINATIONS)

  for (const destination of SIDE_MENU_DESTINATIONS) {
    const features = { ...enabled, [destination.menuKey]: false }
    assert.deepEqual(
      visibleDestinations(features).map(({ path }) => path),
      SIDE_MENU_DESTINATIONS.filter(({ path }) => path !== destination.path).map(({ path }) => path),
    )
    assert.equal(destinationEnabled(features, destination), false)
    for (const other of SIDE_MENU_DESTINATIONS) {
      if (other !== destination) assert.equal(destinationEnabled(features, other), true)
    }
  }
})

test('module gates compose with topology, terraform, and marketplace menu gates', () => {
  for (const [path, moduleKey] of [
    ['topology', 'dashboard_topology'],
    ['terraform', 'dashboard_terraform_import'],
    ['marketplace', 'dashboard_marketplace'],
  ]) {
    const destination = SIDE_MENU_DESTINATIONS.find((item) => item.path === path)
    assert.deepEqual(routeFeatures(destination), [EXPECTED_SIDE_MENU[path], moduleKey])
    assert.equal(destinationEnabled({ [EXPECTED_SIDE_MENU[path]]: true, [moduleKey]: true }, destination), true)
    assert.equal(destinationEnabled({ [EXPECTED_SIDE_MENU[path]]: false, [moduleKey]: true }, destination), false)
    assert.equal(destinationEnabled({ [EXPECTED_SIDE_MENU[path]]: true, [moduleKey]: false }, destination), false)
  }
})
