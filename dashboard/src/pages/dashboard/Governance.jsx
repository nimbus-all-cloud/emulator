import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, asArray } from '../../api.js'
import { useAuth } from '../../auth.jsx'
import Dropdown from '../../components/Dropdown.jsx'
import { DownloadIcon, PlusIcon, RefreshIcon, ShieldIcon, TrashIcon } from '../../icons.jsx'
import { useDashboard } from './DashboardLayout.jsx'

const EMPTY_QUOTA = {
  max_resources: 0,
  max_requests_per_minute: 0,
  max_monthly_cost: 0,
  max_storage_bytes: 0,
  audit_retention_days: 0,
  request_retention_days: 0,
}
const EMPTY_LOCK = { provider: '', service: '', path_pattern: '', resource_id: '', owner: '', reason: '', ttl_seconds: 3600 }
const EMPTY_SINK = { name: '', url: '', format: 'json', secret: '', authorization: '', enabled: true, batch_size: 100 }

function dayOffset(days) {
  const date = new Date()
  date.setUTCDate(date.getUTCDate() + days)
  return date.toISOString().slice(0, 10)
}

function number(value, digits = 0) {
  return Number(value || 0).toLocaleString(undefined, { maximumFractionDigits: digits })
}

function SummaryCard({ label, value, detail }) {
  return (
    <div className="card p-4">
      <p className="text-xs font-medium uppercase tracking-wide text-stone-500 dark:text-stone-400">{label}</p>
      <p className="mt-1 text-2xl font-semibold text-stone-900 dark:text-stone-100">{value}</p>
      <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">{detail}</p>
    </div>
  )
}

function downloadBlob(blob, filename) {
  const href = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = href
  link.download = filename
  document.body.appendChild(link)
  link.click()
  link.remove()
  URL.revokeObjectURL(href)
}

export default function Governance() {
  const { enabled, principal } = useAuth()
  const { workspace } = useDashboard()
  const [status, setStatus] = useState(null)
  const [quota, setQuota] = useState(EMPTY_QUOTA)
  const [usage, setUsage] = useState({ rows: [], chargeback: [] })
  const [locks, setLocks] = useState([])
  const [retentionRuns, setRetentionRuns] = useState([])
  const [sinks, setSinks] = useState([])
  const [workspaceRole, setWorkspaceRole] = useState('')
  const [range, setRange] = useState({ from: dayOffset(-29), to: dayOffset(0) })
  const [lockForm, setLockForm] = useState(EMPTY_LOCK)
  const [sinkForm, setSinkForm] = useState(EMPTY_SINK)
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState(false)

  const deploymentAdmin = !enabled || principal?.role === 'admin'
  const canManage = deploymentAdmin || workspaceRole === 'admin'

  const flash = (value) => {
    setMessage(value)
    window.setTimeout(() => setMessage(''), 3000)
  }

  const load = useCallback(async () => {
    setError('')
    try {
      const params = new URLSearchParams(range)
      const [nextStatus, nextQuota, nextUsage, nextLocks, nextRuns] = await Promise.all([
        api('/api/v1/governance/status'),
        api('/api/v1/governance/quota'),
        api(`/api/v1/governance/usage?${params}`),
        api('/api/v1/governance/locks'),
        api('/api/v1/governance/retention/runs'),
      ])
      setStatus(nextStatus)
      setQuota({ ...EMPTY_QUOTA, ...(nextQuota || {}) })
      setUsage(nextUsage || { rows: [], chargeback: [] })
      setLocks(asArray(nextLocks, 'locks'))
      setRetentionRuns(asArray(nextRuns, 'runs'))
      if (enabled && principal) {
        try {
          const workspaces = await api('/api/v1/workspaces')
          setWorkspaceRole(asArray(workspaces, 'workspaces').find((item) => item.name === workspace)?.role || '')
        } catch {
          setWorkspaceRole('')
        }
      }
      if (deploymentAdmin) {
        const nextSinks = await api('/api/v1/governance/siem/sinks')
        setSinks(asArray(nextSinks, 'sinks'))
      } else {
        setSinks([])
      }
    } catch (reason) {
      setError(reason.message)
    }
  }, [deploymentAdmin, enabled, principal, range, workspace])

  useEffect(() => {
    load()
  }, [load])

  const current = status?.current || {}
  const chargeback = useMemo(() => usage?.chargeback?.[0] || {}, [usage])

  const saveQuota = async (event) => {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api('/api/v1/governance/quota', { method: 'PUT', body: quota })
      await load()
      flash('Workspace governance policy saved.')
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const createLock = async (event) => {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api('/api/v1/governance/locks', { method: 'POST', body: { ...lockForm, ttl_seconds: Number(lockForm.ttl_seconds) } })
      setLockForm(EMPTY_LOCK)
      await load()
      flash('Advisory lock acquired.')
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const deleteLock = async (id, owner, force = false) => {
    setError('')
    try {
      await api(`/api/v1/governance/locks/${encodeURIComponent(id)}${force ? '?force=true' : ''}`, {
        method: 'DELETE',
        headers: owner ? { 'X-Nimbus-Lock-Owner': owner } : {},
      })
      await load()
      flash('Lock released.')
    } catch (reason) {
      setError(reason.message)
    }
  }

  const runRetention = async () => {
    setBusy(true)
    setError('')
    try {
      const run = await api('/api/v1/governance/retention/runs', { method: 'POST' })
      await load()
      flash(`Retention removed ${number(run.audit_deleted)} audit and ${number(run.requests_deleted)} request rows.`)
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const createSink = async (event) => {
    event.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api('/api/v1/governance/siem/sinks', { method: 'POST', body: { ...sinkForm, batch_size: Number(sinkForm.batch_size) } })
      setSinkForm(EMPTY_SINK)
      await load()
      flash('SIEM destination created. Credentials will not be shown again.')
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const testSink = async (id) => {
    setError('')
    try {
      await api(`/api/v1/governance/siem/sinks/${encodeURIComponent(id)}/test`, { method: 'POST' })
      flash('Synthetic SIEM event delivered.')
    } catch (reason) {
      setError(reason.message)
    }
  }

  const deleteSink = async (id) => {
    if (!window.confirm('Delete this SIEM destination and its delivery history?')) return
    setError('')
    try {
      await api(`/api/v1/governance/siem/sinks/${encodeURIComponent(id)}`, { method: 'DELETE' })
      await load()
      flash('SIEM destination deleted.')
    } catch (reason) {
      setError(reason.message)
    }
  }

  const download = async (kind) => {
    setError('')
    try {
      const target = kind === 'support'
        ? '/api/v1/governance/support-bundle'
        : `/api/v1/governance/usage/export?${new URLSearchParams({ ...range, format: kind })}`
      const response = await api(target, { raw: true })
      const filename = kind === 'support' ? 'nimbus-support-bundle.tar.gz' : `nimbus-chargeback.${kind}`
      downloadBlob(await response.blob(), filename)
    } catch (reason) {
      setError(reason.message)
    }
  }

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-lg font-semibold text-stone-900 dark:text-stone-100">
            <ShieldIcon className="h-5 w-5 text-amber-700 dark:text-amber-500" /> Governance
          </h2>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
            Workspace quotas, usage chargeback, advisory locks, retention, SIEM export, and redacted diagnostics.
          </p>
        </div>
        <button type="button" className="btn-secondary ml-auto" onClick={load}><RefreshIcon className="h-4 w-4" />Refresh</button>
        {canManage && <button type="button" className="btn-secondary" onClick={() => download('support')}><DownloadIcon className="h-4 w-4" />Support bundle</button>}
      </div>

      {message && <div className="rounded-lg border border-emerald-300 bg-emerald-50 px-4 py-2 text-sm text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300">{message}</div>}
      {error && <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{error}</div>}

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <SummaryCard label="Resources" value={number(current.resources)} detail={quota.max_resources ? `${number(quota.max_resources)} allowed` : 'Unlimited'} />
        <SummaryCard label="Requests this minute" value={number(current.requests_this_minute)} detail={quota.max_requests_per_minute ? `${number(quota.max_requests_per_minute)} allowed` : 'Unlimited'} />
        <SummaryCard label="Estimated monthly" value={`$${number(current.monthly_cost, 2)}`} detail={quota.max_monthly_cost ? `$${number(quota.max_monthly_cost, 2)} ceiling` : 'No cost ceiling'} />
        <SummaryCard label="Registry storage" value={`${number(current.storage_bytes)} B`} detail={quota.max_storage_bytes ? `${number(quota.max_storage_bytes)} B allowed` : 'Unlimited'} />
      </div>

      <form onSubmit={saveQuota} className="card p-5">
        <div>
          <h3 className="font-semibold text-stone-900 dark:text-stone-100">Quota and retention policy</h3>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">Use zero for unlimited capacity or retain forever. Admission is serialized across replicas.</p>
        </div>
        <div className="mt-4 grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {[
            ['max_resources', 'Maximum resources', 'count'],
            ['max_requests_per_minute', 'Requests per minute', 'count'],
            ['max_monthly_cost', 'Monthly cost ceiling (USD)', '0.01'],
            ['max_storage_bytes', 'Registry storage bytes', 'count'],
            ['audit_retention_days', 'Audit retention days', 'count'],
            ['request_retention_days', 'Request retention days', 'count'],
          ].map(([key, label, step]) => (
            <div key={key}>
              <label className="label" htmlFor={`quota-${key}`}>{label}</label>
              <input id={`quota-${key}`} className="input" type="number" min="0" step={step === 'count' ? '1' : step} disabled={!canManage || busy} value={quota[key] ?? 0} onChange={(event) => setQuota({ ...quota, [key]: Number(event.target.value) })} />
            </div>
          ))}
        </div>
        {canManage && <div className="mt-4 flex justify-end"><button type="submit" className="btn-primary" disabled={busy}>Save policy</button></div>}
      </form>

      <section className="card overflow-hidden">
        <div className="flex flex-wrap items-end gap-3 border-b border-stone-200 p-5 dark:border-stone-800">
          <div className="mr-auto">
            <h3 className="font-semibold text-stone-900 dark:text-stone-100">Usage and chargeback</h3>
            <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">Provider calls, resource-hours, storage-hours, and estimated avoided cloud cost.</p>
          </div>
          <div><label className="label" htmlFor="usage-from">From</label><input id="usage-from" className="input" type="date" value={range.from} onChange={(event) => setRange({ ...range, from: event.target.value })} /></div>
          <div><label className="label" htmlFor="usage-to">To</label><input id="usage-to" className="input" type="date" value={range.to} onChange={(event) => setRange({ ...range, to: event.target.value })} /></div>
          <button type="button" className="btn-secondary" onClick={() => download('csv')}><DownloadIcon className="h-4 w-4" />CSV</button>
          <button type="button" className="btn-secondary" onClick={() => download('json')}><DownloadIcon className="h-4 w-4" />JSON</button>
        </div>
        <div className="grid gap-3 p-5 sm:grid-cols-2 xl:grid-cols-4">
          <SummaryCard label="Workspace hours" value={number(chargeback.workspace_hours, 2)} detail={workspace} />
          <SummaryCard label="Resource hours" value={number(chargeback.resource_hours, 2)} detail="Lifecycle ledger" />
          <SummaryCard label="Transferred" value={`${number(chargeback.transfer_bytes)} B`} detail={`${number(chargeback.requests)} calls`} />
          <SummaryCard label="Avoided cloud cost" value={`$${number(chargeback.estimated_avoided_cost_usd, 4)}`} detail="Static Nimbus pricing model" />
        </div>
        <div className="overflow-x-auto border-t border-stone-100 dark:border-stone-800">
          <table className="w-full min-w-[720px]"><thead><tr><th className="th">Day</th><th className="th">Service</th><th className="th">Requests</th><th className="th">Mutations</th><th className="th">Errors</th><th className="th">Average latency</th></tr></thead>
            <tbody className="divide-y divide-stone-100 dark:divide-stone-800">
              {asArray(usage, 'rows').length === 0 && <tr><td colSpan="6" className="px-4 py-8 text-center text-sm text-stone-500">No metered provider traffic in this range.</td></tr>}
              {asArray(usage, 'rows').map((row) => <tr key={`${row.workspace}/${row.day}/${row.provider}/${row.service}`}><td className="td">{row.day}</td><td className="td font-mono text-xs">{row.provider}/{row.service}</td><td className="td">{number(row.requests)}</td><td className="td">{number(row.mutations)}</td><td className={`td ${row.errors ? 'text-red-600 dark:text-red-400' : ''}`}>{number(row.errors)}</td><td className="td">{number(row.average_latency_ms, 2)} ms</td></tr>)}
            </tbody></table>
        </div>
      </section>

      <section className="card p-5">
        <h3 className="font-semibold text-stone-900 dark:text-stone-100">Advisory resource locks</h3>
        <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">Matching provider mutations return HTTP 423. Lock owners bypass their own lock with <code className="font-mono">X-Nimbus-Lock-Owner</code>.</p>
        <form onSubmit={createLock} className="mt-4 grid gap-3 md:grid-cols-2 xl:grid-cols-4">
          <div><label className="label" htmlFor="lock-provider">Provider</label><Dropdown id="lock-provider" value={lockForm.provider} options={[{ value: '', label: 'Any' }, { value: 'aws', label: 'AWS' }, { value: 'azure', label: 'Azure' }, { value: 'gcp', label: 'GCP' }]} onChange={(value) => setLockForm({ ...lockForm, provider: value })} /></div>
          <div><label className="label" htmlFor="lock-service">Service</label><input id="lock-service" className="input" placeholder="s3" value={lockForm.service} onChange={(event) => setLockForm({ ...lockForm, service: event.target.value })} /></div>
          <div><label className="label" htmlFor="lock-path">Path pattern</label><input id="lock-path" className="input font-mono" placeholder="/production-*" value={lockForm.path_pattern} onChange={(event) => setLockForm({ ...lockForm, path_pattern: event.target.value })} /></div>
          <div><label className="label" htmlFor="lock-resource">Resource ID</label><input id="lock-resource" className="input font-mono" placeholder="aws/s3/bucket/name" value={lockForm.resource_id} onChange={(event) => setLockForm({ ...lockForm, resource_id: event.target.value })} /></div>
          <div><label className="label" htmlFor="lock-owner">Owner</label><input id="lock-owner" className="input" placeholder={principal?.username || 'pipeline-a'} value={lockForm.owner} onChange={(event) => setLockForm({ ...lockForm, owner: event.target.value })} /></div>
          <div><label className="label" htmlFor="lock-ttl">TTL seconds</label><input id="lock-ttl" className="input" type="number" min="1" max="604800" value={lockForm.ttl_seconds} onChange={(event) => setLockForm({ ...lockForm, ttl_seconds: event.target.value })} /></div>
          <div className="md:col-span-2"><label className="label" htmlFor="lock-reason">Reason</label><input id="lock-reason" className="input" placeholder="Production fixture in use" value={lockForm.reason} onChange={(event) => setLockForm({ ...lockForm, reason: event.target.value })} /></div>
          <div className="md:col-span-2 xl:col-span-4"><button type="submit" className="btn-primary" disabled={busy || (!lockForm.path_pattern && !lockForm.resource_id)}><PlusIcon className="h-4 w-4" />Acquire lock</button></div>
        </form>
        <div className="mt-5 overflow-x-auto rounded-lg border border-stone-200 dark:border-stone-800">
          <table className="w-full min-w-[760px]"><thead><tr><th className="th">Scope</th><th className="th">Owner</th><th className="th">Reason</th><th className="th">Expires</th><th className="th"><span className="sr-only">Actions</span></th></tr></thead>
            <tbody className="divide-y divide-stone-100 dark:divide-stone-800">
              {locks.length === 0 && <tr><td colSpan="5" className="px-4 py-8 text-center text-sm text-stone-500">No active locks.</td></tr>}
              {locks.map((lock) => <tr key={lock.id}><td className="td font-mono text-xs">{[lock.provider || '*', lock.service || '*', lock.path_pattern || lock.resource_id].join(' / ')}</td><td className="td">{lock.owner}</td><td className="td text-stone-500">{lock.reason || '—'}</td><td className="td text-xs text-stone-500">{new Date(lock.expires_at).toLocaleString()}</td><td className="td text-right"><button type="button" className="rounded p-1.5 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/40" onClick={() => deleteLock(lock.id, lock.owner, deploymentAdmin && lock.owner !== principal?.username)} aria-label={`Release ${lock.id}`}><TrashIcon className="h-4 w-4" /></button></td></tr>)}
            </tbody></table>
        </div>
      </section>

      <section className="card p-5">
        <div className="flex flex-wrap items-start gap-3"><div><h3 className="font-semibold text-stone-900 dark:text-stone-100">Compliance retention</h3><p className="mt-1 text-sm text-stone-500 dark:text-stone-400">The scheduler runs hourly; administrators can also run the policy immediately.</p></div>{canManage && <button type="button" className="btn-secondary ml-auto" disabled={busy} onClick={runRetention}>Run now</button>}</div>
        <div className="mt-4 overflow-x-auto"><table className="w-full min-w-[600px]"><thead><tr><th className="th">Completed</th><th className="th">Run by</th><th className="th">Audit deleted</th><th className="th">Requests deleted</th></tr></thead><tbody className="divide-y divide-stone-100 dark:divide-stone-800">{retentionRuns.length === 0 && <tr><td colSpan="4" className="px-4 py-6 text-center text-sm text-stone-500">No retention runs yet.</td></tr>}{retentionRuns.map((run) => <tr key={run.id}><td className="td text-xs">{new Date(run.completed_at).toLocaleString()}</td><td className="td">{run.run_by}</td><td className="td">{number(run.audit_deleted)}</td><td className="td">{number(run.requests_deleted)}</td></tr>)}</tbody></table></div>
      </section>

      {deploymentAdmin && (
        <section className="card p-5">
          <h3 className="font-semibold text-stone-900 dark:text-stone-100">SIEM audit export</h3>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">Durable cursor delivery with retries, replica leases, optional authorization, and HMAC-SHA256 signatures.</p>
          <form onSubmit={createSink} className="mt-4 grid gap-3 md:grid-cols-2 xl:grid-cols-4">
            <div><label className="label" htmlFor="sink-name">Name</label><input id="sink-name" className="input" required value={sinkForm.name} onChange={(event) => setSinkForm({ ...sinkForm, name: event.target.value })} /></div>
            <div className="md:col-span-2"><label className="label" htmlFor="sink-url">HTTPS receiver URL</label><input id="sink-url" className="input font-mono" type="url" required placeholder="https://siem.example/v1/nimbus" value={sinkForm.url} onChange={(event) => setSinkForm({ ...sinkForm, url: event.target.value })} /></div>
            <div><label className="label" htmlFor="sink-format">Format</label><Dropdown id="sink-format" value={sinkForm.format} options={[{ value: 'json', label: 'JSON envelope' }, { value: 'jsonl', label: 'JSON Lines' }, { value: 'cef', label: 'CEF' }]} onChange={(value) => setSinkForm({ ...sinkForm, format: value })} /></div>
            <div><label className="label" htmlFor="sink-batch">Batch size</label><input id="sink-batch" className="input" type="number" min="1" max="1000" value={sinkForm.batch_size} onChange={(event) => setSinkForm({ ...sinkForm, batch_size: event.target.value })} /></div>
            <div><label className="label" htmlFor="sink-secret">HMAC secret</label><input id="sink-secret" className="input" type="password" autoComplete="new-password" value={sinkForm.secret} onChange={(event) => setSinkForm({ ...sinkForm, secret: event.target.value })} /></div>
            <div className="md:col-span-2"><label className="label" htmlFor="sink-auth">Authorization header</label><input id="sink-auth" className="input" type="password" autoComplete="new-password" placeholder="Bearer …" value={sinkForm.authorization} onChange={(event) => setSinkForm({ ...sinkForm, authorization: event.target.value })} /></div>
            <div className="md:col-span-2 xl:col-span-4"><button type="submit" className="btn-primary" disabled={busy}><PlusIcon className="h-4 w-4" />Add destination</button></div>
          </form>
          <div className="mt-5 space-y-2">
            {sinks.length === 0 && <p className="rounded-lg border border-dashed border-stone-300 px-4 py-6 text-center text-sm text-stone-500 dark:border-stone-700">No SIEM destinations configured.</p>}
            {sinks.map((sink) => <div key={sink.id} className="flex flex-wrap items-center gap-3 rounded-lg border border-stone-200 p-3 dark:border-stone-800"><div className={`h-2.5 w-2.5 rounded-full ${sink.enabled ? 'bg-emerald-500' : 'bg-stone-400'}`} /><div className="min-w-0 flex-1"><p className="text-sm font-medium">{sink.name} <span className="ml-1 rounded bg-stone-100 px-1.5 py-0.5 font-mono text-[10px] uppercase dark:bg-stone-800">{sink.format}</span></p><p className="truncate font-mono text-xs text-stone-500">{sink.url}</p><p className="mt-0.5 text-xs text-stone-500">Cursor {number(sink.cursor_id)} · {sink.secret_configured ? 'HMAC on' : 'unsigned'}{sink.last_error ? ` · ${sink.last_error}` : ''}</p></div><button type="button" className="btn-secondary" onClick={() => testSink(sink.id)}>Test</button><button type="button" className="rounded p-2 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/40" onClick={() => deleteSink(sink.id)} aria-label={`Delete ${sink.name}`}><TrashIcon className="h-4 w-4" /></button></div>)}
          </div>
        </section>
      )}
    </div>
  )
}
