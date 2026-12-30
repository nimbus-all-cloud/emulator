export const SIDE_MENU_DESTINATIONS = Object.freeze([
  { path: 'overview', name: 'Overview', menuKey: 'dashboard_side_menu_overview' },
  { path: 'resources', name: 'Resources', menuKey: 'dashboard_side_menu_resources' },
  { path: 'topology', name: 'Topology', menuKey: 'dashboard_side_menu_topology', moduleKey: 'dashboard_topology' },
  { path: 'services', name: 'Services', menuKey: 'dashboard_side_menu_services' },
  { path: 'requests', name: 'Requests', menuKey: 'dashboard_side_menu_requests' },
  { path: 'observability', name: 'Observability', menuKey: 'dashboard_side_menu_observability' },
  { path: 'governance', name: 'Governance', menuKey: 'dashboard_side_menu_governance' },
  { path: 'fidelity', name: 'Fidelity', menuKey: 'dashboard_side_menu_fidelity' },
  { path: 'sessions', name: 'Sessions', menuKey: 'dashboard_side_menu_sessions', aliases: ['sessions/:sessionId'] },
  { path: 'cost', name: 'Cost', menuKey: 'dashboard_side_menu_cost' },
  { path: 'terraform', name: 'Terraform', menuKey: 'dashboard_side_menu_terraform', moduleKey: 'dashboard_terraform_import' },
  { path: 'marketplace', name: 'Module Marketplace', menuKey: 'dashboard_side_menu_marketplace', moduleKey: 'dashboard_marketplace' },
  { path: 'chaos', name: 'Chaos', menuKey: 'dashboard_side_menu_chaos' },
  { path: 'workspaces', name: 'Workspaces', menuKey: 'dashboard_side_menu_workspaces' },
  { path: 'settings', name: 'Settings', menuKey: 'dashboard_side_menu_settings' },
])

export function routeFeatures(destination) {
  return [destination.menuKey, destination.moduleKey].filter(Boolean)
}

export function destinationEnabled(features, destination) {
  return routeFeatures(destination).every((key) => features[key] !== false)
}

export function visibleDestinations(features) {
  return SIDE_MENU_DESTINATIONS.filter((destination) => destinationEnabled(features, destination))
}
