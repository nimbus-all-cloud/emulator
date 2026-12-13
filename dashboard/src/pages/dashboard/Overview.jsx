import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { api, asArray, asProviderMap, formatMoney } from '../../api.js'
import { useFeatures } from '../../features.jsx'
import { usePolling } from '../../hooks.js'
import { loadOrder, moveCard, saveOrder } from '../../overviewLayout.js'
import {
  ActivityIcon,
  BlocksIcon,
  CostIcon,
  GaugeIcon,
  GridIcon,
  ListIcon,
  SettingsIcon,
  ShieldIcon,
  TopologyIcon,
} from '../../icons.jsx'

function number(value, digits = 0) {
  const n = Number(value)
  if (!Number.isFinite(n)) return '—'
  return n.toLocaleString(undefined, { maximumFractionDigits: digits })
}

const CARDS = [
  {
    to: 'resources',
    navKey: 'nav.resources',
    icon: ListIcon,
    accent: 'text-sky-600 dark:text-sky-400',
    endpoint: '/api/v1/resources',
    primary: (envelope) => asArray(envelope, 'resources', 'items').length,
  },
  {
    to: 'topology',
    navKey: 'nav.topology',
    icon: TopologyIcon,
    accent: 'text-indigo-600 dark:text-indigo-400',
    endpoint: '/api/v1/links',
    primary: (envelope) => asArray(envelope, 'links', 'items').length,
  },
  {
    to: 'services',
    navKey: 'nav.services',
    icon: GridIcon,
    accent: 'text-emerald-600 dark:text-emerald-400',
    endpoint: '/api/v1/services',
    primary: (envelope) => asArray(envelope, 'services', 'items').length,
  },
  {
    to: 'requests',
    navKey: 'nav.requests',
    icon: ActivityIcon,
    accent: 'text-amber-600 dark:text-amber-400',
    endpoint: '/api/v1/requests',
    primary: (envelope) => asArray(envelope, 'requests', 'items').length,
  },
  {
    to: 'observability',
    navKey: 'nav.observability',
    icon: ActivityIcon,
    accent: 'text-rose-600 dark:text-rose-400',
    endpoint: '/api/v1/analytics/requests?window=24h',
    primary: (envelope) => number(envelope?.totals?.requests),
    secondary: (envelope) => {
      const err = number(envelope?.totals?.errors)
      return err === '—' ? undefined : `${err} errors`
    },
  },
  {
    to: 'governance',
    navKey: 'nav.governance',
    icon: ShieldIcon,
    accent: 'text-violet-600 dark:text-violet-400',
    endpoint: '/api/v1/governance/status',
    primary: (envelope) => number(envelope?.current?.resources),
    secondary: (envelope) => {
      const quota = asArray(envelope, 'quota')[0]
      const max = Number(quota?.max_resources)
      return Number.isFinite(max) ? `of ${number(max)} max` : undefined
    },
  },
  {
    to: 'fidelity',
    navKey: 'nav.fidelity',
    icon: GaugeIcon,
    accent: 'text-cyan-600 dark:text-cyan-400',
    endpoint: '/api/v1/fidelity/captures',
    primary: (envelope) => asArray(envelope, 'captures', 'items').length,
  },
  {
    to: 'sessions',
    navKey: 'nav.sessions',
    icon: ListIcon,
    accent: 'text-teal-600 dark:text-teal-400',
    endpoint: '/api/v1/sessions',
    primary: (envelope) => asArray(envelope, 'sessions', 'items').length,
  },
  {
    to: 'cost',
    navKey: 'nav.cost',
    icon: CostIcon,
    accent: 'text-orange-600 dark:text-orange-400',
    endpoint: '/api/v1/cost/summary',
    primary: (envelope) => formatMoney(envelope?.total_monthly),
  },
  {
    to: 'terraform',
    navKey: 'nav.terraform',
    icon: BlocksIcon,
    accent: 'text-purple-600 dark:text-purple-400',
    static: true,
  },
  {
    to: 'marketplace',
    navKey: 'nav.marketplace',
    icon: BlocksIcon,
    accent: 'text-blue-600 dark:text-blue-400',
    endpoint: '/api/v1/marketplace/modules',
    primary: (envelope) => number(envelope?.total ?? asArray(envelope, 'modules').length),
  },
  {
    to: 'chaos',
    navKey: 'nav.chaos',
    icon: ActivityIcon,
    accent: 'text-red-600 dark:text-red-400',
    endpoint: '/api/v1/chaos/rules',
    primary: (envelope) => asArray(envelope, 'rules').length,
  },
  {
    to: 'workspaces',
    navKey: 'nav.workspaces',
    icon: GridIcon,
    accent: 'text-slate-600 dark:text-slate-400',
    endpoint: '/api/v1/workspaces',
    primary: (envelope) => asArray(envelope, 'workspaces', 'items').length,
  },
  {
    to: 'settings',
    navKey: 'nav.settings',
    icon: SettingsIcon,
    accent: 'text-stone-600 dark:text-stone-400',
    static: true,
  },
]

function OverviewCard({ card, envelope, provider, dragProps, isDropTarget, draggable = true }) {
  const { t } = useTranslation()
  const value = card.primary ? card.primary(envelope) : undefined
  const secondary = card.secondary ? card.secondary(envelope) : undefined
  const available = card.static || value !== undefined
  return (
    <div
      draggable={draggable}
      {...(draggable ? dragProps : undefined)}
      className={`rounded-xl transition ${isDropTarget ? 'ring-2 ring-sky-500 ring-offset-2 dark:ring-offset-stone-950' : ''}`}
    >
    <Link
      to={`/dashboard/${card.to}`}
      className={`group flex h-full ${draggable ? 'cursor-grab active:cursor-grabbing' : ''} flex-col rounded-xl border border-stone-200/90 bg-white/90 p-5 shadow-xs backdrop-blur-xs transition-all duration-200 hover:border-cyan-500/40 hover:shadow-md dark:border-stone-800 dark:bg-stone-900/80 dark:hover:border-cyan-500/40 dark:hover:shadow-[0_0_20px_-5px_rgba(6,182,212,0.15)]`}
    >
      <div className="flex items-start justify-between gap-4">
        <div className={`flex h-9 w-9 items-center justify-center rounded-lg bg-stone-100 dark:bg-stone-800 ${card.accent}`}>
          <card.icon className="h-5 w-5" />
        </div>
        <card.icon />
      </div>
      <div className="mt-4">
        <p className="text-sm font-medium text-stone-500 dark:text-stone-400">{t(card.navKey)}</p>
        <p className="mt-1 truncate text-3xl font-semibold text-stone-900 dark:text-stone-50">
          {available ? value : '—'}
        </p>
        {secondary ? <p className="mt-1 text-xs text-stone-400 dark:text-stone-500">{secondary}</p> : null}
      </div>
      <p className="mt-3 text-sm text-stone-500 dark:text-stone-400">{t(`overview.card.${card.to}`)}</p>
      <span className="mt-4 inline-flex items-center gap-1 text-sm font-medium group-hover:underline">
        {t('overview.open')}
        <span aria-hidden>→</span>
      </span>
    </Link>
    </div>
  )
}

const CARD_FEATURES = {
  topology: 'dashboard_topology',
  terraform: 'dashboard_terraform_import',
  marketplace: 'dashboard_marketplace',
}

export default function Overview() {
  const { t } = useTranslation()
  const features = useFeatures()
  const layoutEnabled = features.dashboard_overview_layout !== false
  const [stats, setStats] = useState({})
  const [lastUpdated, setLastUpdated] = useState(null)
  const [order, setOrder] = useState(() =>
    loadOrder(typeof localStorage === 'undefined' ? null : localStorage, CARDS.map((c) => c.to))
  )
  const [dragKey, setDragKey] = useState(null)
  const [dropTarget, setDropTarget] = useState(null)

  const cardsByKey = Object.fromEntries(CARDS.map((card) => [card.to, card]))

  const reorder = (fromKey, targetKey) => {
    if (!fromKey || fromKey === targetKey) return
    setOrder((prev) => {
      const next = moveCard(prev, fromKey, targetKey)
      saveOrder(typeof localStorage === 'undefined' ? null : localStorage, next)
      return next
    })
    setDropTarget(null)
  }

  const load = async () => {
    const envelopes = await Promise.allSettled(
      CARDS.filter((card) => card.endpoint).map((card) => api(card.endpoint))
    )
    const next = {}
    CARDS.filter((card) => card.endpoint).forEach((card, index) => {
      const result = envelopes[index]
      next[card.to] = result.status === 'fulfilled' ? result.value : undefined
    })
    setStats(next)
    setLastUpdated(new Date())
  }

  usePolling(load, 30000)

  return (
    <div className="mx-auto max-w-6xl px-6 py-8">
      <div className="mb-8 flex flex-wrap items-end justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold text-stone-900 dark:text-stone-50">{t('overview.title')}</h1>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">{t('overview.subtitle')}</p>
        </div>
        {lastUpdated ? (
          <p className="text-xs text-stone-400 dark:text-stone-500">
            {t('overview.lastUpdated', { time: lastUpdated.toLocaleTimeString() })}
          </p>
        ) : (
          <p className="text-xs text-stone-400 dark:text-stone-500">{t('overview.loading')}</p>
        )}
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
        {order.map((key) => {
          const card = cardsByKey[key]
          if (!card) return null
          const featureKey = CARD_FEATURES[card.to]
          if (featureKey && features[featureKey] === false) return null
          return (
            <OverviewCard
              key={card.to}
              card={card}
              envelope={stats[card.to]}
              draggable={layoutEnabled}
              isDropTarget={layoutEnabled && dropTarget === card.to && dragKey !== card.to}
              dragProps={{
                onDragStart: (event) => {
                  setDragKey(card.to)
                  event.dataTransfer.effectAllowed = 'move'
                  event.dataTransfer.setData('text/plain', card.to)
                },
                onDragOver: (event) => {
                  event.preventDefault()
                  event.dataTransfer.dropEffect = 'move'
                  if (dragKey && dragKey !== card.to) setDropTarget(card.to)
                },
                onDragLeave: () => {
                  if (dropTarget === card.to) setDropTarget(null)
                },
                onDrop: (event) => {
                  event.preventDefault()
                  reorder(event.dataTransfer.getData('text/plain') || dragKey, card.to)
                },
                onDragEnd: () => {
                  setDragKey(null)
                  setDropTarget(null)
                },
              }}
            />
          )
        })}
      </div>
    </div>
  )
}
