import { useCallback, useEffect, useState } from 'react'
import { Link, NavLink, Outlet, useOutletContext } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api, asArray, getWorkspace, setWorkspace as persistWorkspace } from '../../api.js'
import { useAuth } from '../../auth.jsx'
import { useFeatures } from '../../features.jsx'
import Dropdown from '../../components/Dropdown.jsx'
import LanguageSwitcher from '../../components/LanguageSwitcher.jsx'
import ThemeToggle from '../../components/ThemeToggle.jsx'
import { useLocalStorage, usePolling } from '../../hooks.js'
import {
  ActivityIcon,
  BlocksIcon,
  CloudIcon,
  CodeIcon,
  CostIcon,
  DockerIcon,
  GaugeIcon,
  GridIcon,
  ListIcon,
  MenuIcon,
  SettingsIcon,
  ShieldIcon,
  TopologyIcon,
  XIcon,
} from '../../icons.jsx'
import {
  isDesktopSidebarViewport,
  isEditableShortcutTarget,
  isSidebarToggleShortcut,
  SIDEBAR_SHORTCUT_LABEL,
} from '../../sidebar.js'

const NAV = [
  { to: 'overview', labelKey: 'nav.overview', icon: GaugeIcon },
  { to: 'resources', labelKey: 'nav.resources', icon: ListIcon },
  { to: 'topology', labelKey: 'nav.topology', icon: TopologyIcon, feature: 'dashboard_topology' },
  { to: 'services', labelKey: 'nav.services', icon: GridIcon },
  { to: 'requests', labelKey: 'nav.requests', icon: ActivityIcon },
  { to: 'observability', labelKey: 'nav.observability', icon: ActivityIcon },
  { to: 'governance', labelKey: 'nav.governance', icon: ShieldIcon },
  { to: 'fidelity', labelKey: 'nav.fidelity', icon: CodeIcon },
  { to: 'sessions', labelKey: 'nav.sessions', icon: ActivityIcon },
  { to: 'cost', labelKey: 'nav.cost', icon: CostIcon },
  { to: 'terraform', labelKey: 'nav.terraform', icon: CodeIcon, feature: 'dashboard_terraform_import' },
  { to: 'marketplace', labelKey: 'nav.marketplace', icon: BlocksIcon, feature: 'dashboard_marketplace' },
  { to: 'chaos', labelKey: 'nav.chaos', icon: ActivityIcon },
  { to: 'workspaces', labelKey: 'nav.workspaces', icon: BlocksIcon },
  { to: 'settings', labelKey: 'nav.settings', icon: SettingsIcon },
]

const PROVIDERS = [
  { key: 'all', labelKey: 'shell.all' },
  { key: 'aws', label: 'AWS' },
  { key: 'azure', label: 'Azure' },
  { key: 'gcp', label: 'GCP' },
]

export function useDashboard() {
  return useOutletContext()
}

export default function DashboardLayout() {
  const { t } = useTranslation()
  const { enabled, principal } = useAuth()
  const features = useFeatures()
  const sidebarToggleEnabled = features.dashboard_sidebar !== false
  const visibleNav = NAV.filter((item) => !item.feature || features[item.feature] !== false)
  const [provider, setProvider] = useState('all')
  const [workspace, setWorkspace] = useState(getWorkspace)
  const [workspaces, setWorkspaces] = useState([{ name: 'default' }])
  const [health, setHealth] = useState(null)
  const [healthError, setHealthError] = useState(false)
  const [sidebarOpen, setSidebarOpen] = useState(false)
  const [sidebarHidden, setSidebarHidden] = useLocalStorage('nimbus-dashboard-sidebar-hidden', false)

  const loadWorkspaces = useCallback(() => {
    if (!enabled || !principal) {
      setWorkspaces([{ name: 'default' }])
      return Promise.resolve()
    }
    return api('/api/v1/workspaces')
      .then((data) => {
        const items = asArray(data, 'workspaces')
        if (!items.length) return
        setWorkspaces(items)
        const current = getWorkspace()
        if (!items.some((item) => item.name === current)) {
          persistWorkspace(items[0].name)
          setWorkspace(items[0].name)
        }
      })
      .catch(() => {})
  }, [enabled, principal])

  useEffect(() => {
    loadWorkspaces()
    const handleListChange = () => loadWorkspaces()
    const handleWorkspaceChange = (event) => setWorkspace(event.detail || getWorkspace())
    window.addEventListener('nimbus:workspaces-changed', handleListChange)
    window.addEventListener('nimbus:workspace', handleWorkspaceChange)
    return () => {
      window.removeEventListener('nimbus:workspaces-changed', handleListChange)
      window.removeEventListener('nimbus:workspace', handleWorkspaceChange)
    }
  }, [loadWorkspaces])

  useEffect(() => {
    const handleKeyDown = (event) => {
      if (event.key === 'Escape') {
        setSidebarOpen(false)
        return
      }
      if (!sidebarToggleEnabled || !isSidebarToggleShortcut(event) || isEditableShortcutTarget(event.target)) return
      event.preventDefault()
      if (isDesktopSidebarViewport()) {
        setSidebarHidden(!sidebarHidden)
      } else {
        setSidebarOpen((open) => !open)
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [setSidebarHidden, sidebarHidden, sidebarToggleEnabled])

  const changeWorkspace = (next) => {
    persistWorkspace(next)
    setWorkspace(next)
    // Pages own independent polling/cache state. A reload guarantees no row
    // from the previous workspace remains visible during the transition.
    window.location.reload()
  }

  usePolling(() => {
    api('/api/v1/health')
      .then((h) => {
        setHealth(h)
        setHealthError(false)
      })
      .catch(() => setHealthError(true))
  }, 10000)

  const healthy = !healthError && health && (health.status === 'ok' || health.status === 'healthy')
  const dockerAvailable = Boolean(health?.docker_available)

  return (
    <div className="flex min-h-screen bg-stone-50 font-sans text-stone-800 transition-colors duration-200 dark:bg-[#10131a] dark:text-[#e1e2ec]">
      {/* Sidebar */}
      <aside
        id="dashboard-sidebar"
        aria-label={t('shell.primaryNavigation')}
        className={`fixed inset-y-0 left-0 z-40 w-60 transform border-r border-stone-200 bg-white shadow-xl transition-transform duration-200 ease-out motion-reduce:transition-none dark:border-[#272a32] dark:bg-[#10131a] lg:shadow-none ${
          sidebarOpen ? 'translate-x-0' : '-translate-x-full'
        } ${sidebarHidden ? 'lg:-translate-x-full' : 'lg:translate-x-0'}`}
      >
        <div className="flex h-full flex-col">
          <div className="flex items-center justify-between border-b border-stone-200/80 px-5 py-4 dark:border-[#272a32]/80">
            <Link to="/" className="flex items-center gap-2.5">
              <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-gradient-to-tr from-[#06b6d4] to-[#4cd7f6] text-[#003640] shadow-sm shadow-[#06b6d4]/30">
                <span className="material-symbols-outlined text-[20px]">cloud</span>
              </div>
              <div>
                <span className="font-display text-base font-bold tracking-tight text-stone-900 dark:text-[#e1e2ec]">Nimbus</span>
                <span className="block font-mono text-[10px] font-semibold tracking-wider text-cyan-700 dark:text-[#4cd7f6]">OPERATIONS v2.4</span>
              </div>
            </Link>
            <button
              type="button"
              className="rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:text-[#869397] dark:hover:bg-[#1d1f27] dark:hover:text-[#e1e2ec] lg:hidden"
              onClick={() => setSidebarOpen(false)}
              aria-label={t('shell.closeSidebar')}
            >
              <XIcon className="h-5 w-5" />
            </button>
            <button
              type="button"
              className="hidden rounded-lg p-1.5 text-stone-500 hover:bg-stone-100 dark:text-[#869397] dark:hover:bg-[#1d1f27] dark:hover:text-[#e1e2ec] lg:inline-flex"
              onClick={() => setSidebarHidden(true)}
              aria-label={t('shell.hideMenu')}
              aria-controls="dashboard-sidebar"
              aria-keyshortcuts="Control+B Meta+B"
              title={t('shell.hideTitle', { shortcut: SIDEBAR_SHORTCUT_LABEL })}
            >
              <XIcon className="h-5 w-5" />
            </button>
          </div>

          <div className="px-4 pt-4">
            <p className="label">{t('shell.provider')}</p>
            <div className="grid grid-cols-4 gap-1 rounded-lg border border-stone-200 bg-stone-100 p-1 dark:border-[#272a32] dark:bg-[#0b0e15]">
              {PROVIDERS.map((p) => (
                <button
                  key={p.key}
                  type="button"
                  onClick={() => setProvider(p.key)}
                  className={`rounded-md px-2 py-1.5 font-mono text-xs font-medium transition-colors ${
                    provider === p.key
                      ? 'bg-[#06b6d4] font-semibold text-[#003640] shadow-sm'
                      : 'text-stone-600 hover:text-stone-900 dark:text-[#869397] dark:hover:text-[#e1e2ec]'
                  }`}
                >
                  {p.labelKey ? t(p.labelKey) : p.label}
                </button>
              ))}
            </div>
          </div>

          <nav className="scroll-slim mt-4 min-h-0 flex-1 space-y-0.5 overflow-y-auto px-3 pb-3">
            {visibleNav.map(({ to, labelKey, icon: Icon }) => (
              <NavLink
                key={to}
                to={to}
                onClick={() => setSidebarOpen(false)}
                className={({ isActive }) =>
                  `flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-all ${
                    isActive
                      ? 'bg-[#06b6d4]/15 font-semibold text-[#4cd7f6] shadow-[0_0_16px_-4px_rgba(6,182,212,0.3)]'
                      : 'text-stone-600 hover:bg-stone-100 hover:text-stone-900 dark:text-[#bcc9cd] dark:hover:bg-[#1d1f27] dark:hover:text-[#e1e2ec]'
                  }`
                }
              >
                <Icon className="h-4.5 w-4.5 h-[18px] w-[18px]" />
                {t(labelKey)}
              </NavLink>
            ))}
          </nav>

          <div className="flex items-center justify-between gap-2 border-t border-stone-200 px-5 py-4 text-xs text-stone-500 dark:border-[#272a32] dark:text-[#869397]">
            <div>
              <a href="/docs" className="hover:text-stone-900 dark:hover:text-[#e1e2ec]">
                {t('shell.documentation')}
              </a>
              {health?.version && <span className="ml-2 font-mono text-[11px] text-[#4cd7f6]">v{health.version}</span>}
            </div>
            <kbd className="shrink-0 whitespace-nowrap rounded border border-stone-200 bg-stone-100 px-1.5 py-0.5 font-mono text-[10px] text-stone-500 dark:border-[#272a32] dark:bg-[#0b0e15] dark:text-[#869397]" title={t('shell.toggleTitle')}>
              {SIDEBAR_SHORTCUT_LABEL}
            </kbd>
          </div>
        </div>
      </aside>
      {sidebarOpen && (
        <div
          className="fixed inset-0 z-30 bg-black/60 backdrop-blur-sm lg:hidden"
          onClick={() => setSidebarOpen(false)}
          aria-hidden="true"
        />
      )}

      {/* Main column */}
      <div
        className={`flex min-w-0 flex-1 flex-col transition-[margin] duration-200 ease-out motion-reduce:transition-none ${
          sidebarHidden ? 'lg:ml-0' : 'lg:ml-60'
        }`}
      >
        <header className="sticky top-0 z-20 flex items-center gap-3 border-b border-stone-200 bg-white/90 px-4 py-3 shadow-sm backdrop-blur-md dark:border-[#272a32] dark:bg-[#10131a]/90 sm:px-6">
          <button
            type="button"
            className="rounded-lg p-2 text-stone-500 hover:bg-stone-200/60 dark:text-[#869397] dark:hover:bg-[#1d1f27] dark:hover:text-[#e1e2ec] lg:hidden"
            onClick={() => setSidebarOpen(true)}
            aria-label={t('shell.openSidebar')}
            aria-controls="dashboard-sidebar"
            aria-expanded={sidebarOpen}
            aria-keyshortcuts="Control+B Meta+B"
          >
            <MenuIcon className="h-5 w-5" />
          </button>
          {sidebarToggleEnabled && (
            <button
              type="button"
              className="hidden items-center gap-2 rounded-lg p-2 text-stone-500 hover:bg-stone-200/60 dark:text-[#869397] dark:hover:bg-[#1d1f27] dark:hover:text-[#e1e2ec] lg:inline-flex"
              onClick={() => setSidebarHidden(!sidebarHidden)}
              aria-label={sidebarHidden ? t('shell.showMenu') : t('shell.hideMenu')}
              aria-controls="dashboard-sidebar"
              aria-expanded={!sidebarHidden}
              aria-keyshortcuts="Control+B Meta+B"
              title={sidebarHidden
                ? t('shell.showTitle', { shortcut: SIDEBAR_SHORTCUT_LABEL })
                : t('shell.hideTitle', { shortcut: SIDEBAR_SHORTCUT_LABEL })}
            >
              <MenuIcon className="h-5 w-5" />
            </button>
          )}
          <h1 className="hidden text-base font-semibold capitalize text-stone-900 dark:text-stone-100 sm:block">
            {provider === 'all' ? t('shell.allProviders') : provider}
          </h1>
          <div className="ml-auto flex items-center gap-2">
            <Dropdown
              className="w-28 sm:w-44"
              triggerClassName="py-1.5 text-xs"
              value={workspace}
              onChange={changeWorkspace}
              ariaLabel={t('shell.activeWorkspace')}
              title={t('shell.workspaceTitle')}
              align="right"
              options={workspaces.map((item) => ({
                value: item.name,
                label: item.display_name || (item.name === 'default' ? t('shell.defaultWorkspace') : item.name),
              }))}
            />
            {/* Docker availability */}
            <span
              title={dockerAvailable ? t('shell.dockerAvailable') : t('shell.dockerUnavailable')}
              className={`hidden items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium sm:inline-flex ${
                dockerAvailable
                  ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
                  : 'border-stone-300 text-stone-500 dark:border-stone-700 dark:text-stone-400'
              }`}
            >
              <DockerIcon className="h-3.5 w-3.5" />
              <span className="hidden sm:inline">{dockerAvailable ? t('shell.docker') : t('shell.noDocker')}</span>
            </span>
            {/* Health badge */}
            <span
              title={healthError
                ? t('shell.gatewayUnreachable')
                : health
                  ? t('shell.uptime', { seconds: Math.round(health.uptime_s || 0) })
                  : t('shell.checkingHealth')}
              className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${
                healthy
                  ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
                  : healthError
                    ? 'border-red-400/40 bg-red-500/10 text-red-600 dark:text-red-400'
                    : 'border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400'
              }`}
            >
              <span className={`h-1.5 w-1.5 rounded-full ${healthy ? 'bg-emerald-500' : healthError ? 'bg-red-500' : 'bg-amber-500'}`} />
              <span className="hidden sm:inline">
                {healthy ? t('shell.healthy') : healthError ? t('shell.offline') : t('shell.checking')}
              </span>
            </span>
            <LanguageSwitcher compact />
            <ThemeToggle />
          </div>
        </header>

        <main className="min-w-0 flex-1 px-4 py-6 sm:px-6">
          <Outlet context={{ provider, health, workspace }} />
        </main>
      </div>
    </div>
  )
}
