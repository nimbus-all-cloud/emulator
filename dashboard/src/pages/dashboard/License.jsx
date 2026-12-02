import { useEffect, useState } from 'react'
import { api } from '../../api.js'

const FEATURE_LABELS = {
  'team.workspaces': 'Named workspaces',
  'team.state_pods': 'State pods',
  'team.chaos': 'Chaos & clock',
  'team.sessions_previews': 'Sessions & previews',
  'team.observability': 'Request analytics',
  'enterprise.identity_directory': 'Identity & directory',
  'enterprise.governance': 'Governance',
  'enterprise.fidelity_replication': 'Fidelity & replication',
  'enterprise.ha': 'High availability',
  'enterprise.operator': 'Kubernetes operator',
  'enterprise.airgap': 'Air-gap delivery',
}

const STATE_STYLES = {
  active: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300',
  grace: 'bg-amber-100 text-amber-800 dark:bg-amber-950/50 dark:text-amber-300',
  expired: 'bg-red-100 text-red-700 dark:bg-red-950/50 dark:text-red-300',
  invalid: 'bg-red-100 text-red-700 dark:bg-red-950/50 dark:text-red-300',
  community: 'bg-stone-100 text-stone-600 dark:bg-stone-800 dark:text-stone-300',
}

function date(value) {
  if (!value) return 'Never'
  const parsed = new Date(value)
  return Number.isNaN(parsed.valueOf()) ? value : parsed.toLocaleString()
}

export default function License() {
  const [status, setStatus] = useState(null)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    api('/api/v1/license')
      .then((value) => active && setStatus(value))
      .catch((cause) => active && setError(cause.message))
    return () => {
      active = false
    }
  }, [])

  return (
    <div className="card p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h3 className="font-medium text-stone-900 dark:text-stone-100">License & entitlements</h3>
          <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
            Signed tier, offline grace, workspace limit, and effective commercial capabilities.
          </p>
        </div>
        {status && (
          <div className="flex gap-2">
            <span className={`rounded-full px-2.5 py-1 text-xs font-semibold uppercase ${STATE_STYLES[status.state] || STATE_STYLES.community}`}>
              {status.state}
            </span>
            <span className="rounded-full bg-stone-100 px-2.5 py-1 text-xs font-semibold uppercase text-stone-600 dark:bg-stone-800 dark:text-stone-300">
              {status.enforcement}
            </span>
          </div>
        )}
      </div>

      {error && <p className="mt-4 text-sm text-red-600 dark:text-red-300">License status unavailable: {error}</p>}
      {!status && !error && <p className="mt-4 text-sm text-stone-500 dark:text-stone-400">Loading license status…</p>}
      {status && (
        <>
          {status.error && (
            <div className="mt-4 rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
              {status.error}
            </div>
          )}
          {status.state === 'grace' && (
            <div className="mt-4 rounded-lg border border-amber-300 bg-amber-50 px-3 py-2 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300">
              Offline grace is active until {date(status.grace_ends_at)}. Renew before paid mutations become read-only.
            </div>
          )}
          {status.read_only && (
            <div className="mt-4 rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
              Paid mutations are read-only. Existing reads, exports, and cleanup remain available.
            </div>
          )}
          <dl className="mt-4 grid gap-3 text-sm sm:grid-cols-2">
            <div>
              <dt className="text-xs uppercase tracking-wide text-stone-400">Tier / subject</dt>
              <dd className="mt-1 font-medium text-stone-800 dark:text-stone-200">{status.tier} · {status.subject}</dd>
            </div>
            <div>
              <dt className="text-xs uppercase tracking-wide text-stone-400">License ID</dt>
              <dd className="mt-1 break-all font-mono text-xs text-stone-700 dark:text-stone-300">{status.license_id || 'Implicit Community'}</dd>
            </div>
            <div>
              <dt className="text-xs uppercase tracking-wide text-stone-400">Expires</dt>
              <dd className="mt-1 text-stone-700 dark:text-stone-300">{date(status.expires_at)}</dd>
            </div>
            <div>
              <dt className="text-xs uppercase tracking-wide text-stone-400">Named workspace cap</dt>
              <dd className="mt-1 text-stone-700 dark:text-stone-300">{status.max_workspaces ? status.max_workspaces : 'Unlimited when entitled'}</dd>
            </div>
          </dl>
          <div className="mt-4">
            <p className="text-xs uppercase tracking-wide text-stone-400">Effective commercial features</p>
            <div className="mt-2 flex flex-wrap gap-2">
              {(status.features || []).length === 0 ? (
                <span className="text-sm text-stone-500 dark:text-stone-400">Community core only</span>
              ) : (
                status.features.map((feature) => (
                  <span key={feature} className="rounded-md bg-blue-500/10 px-2 py-1 text-xs text-blue-700 dark:bg-blue-500/20 dark:text-blue-300">
                    {FEATURE_LABELS[feature] || feature}
                  </span>
                ))
              )}
            </div>
          </div>
          <p className="mt-4 text-xs text-stone-500 dark:text-stone-400">
            Enforcement defaults to off for upgrades. Use warn before enforce. <a className="text-blue-600 underline dark:text-blue-400" href="/docs/licensing">License guide</a>
          </p>
        </>
      )}
    </div>
  )
}
