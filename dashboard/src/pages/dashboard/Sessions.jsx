import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api, asArray, prettyJSON, PROVIDER_DOT } from '../../api.js'
import CopyButton from '../../components/CopyButton.jsx'
import Dropdown from '../../components/Dropdown.jsx'
import { useDashboard } from './DashboardLayout.jsx'
import { ChevronRightIcon, TrashIcon } from '../../icons.jsx'

const BUILT_IN_TEST_COMMAND = [
  'docker run --rm --user "$(id -u):$(id -g)" \\',
  '  -v "$PWD:/workspace" \\',
  '  ghcr.io/nimbus-emulator/emulator:1.1.0 test --module /workspace \\',
  '  --junit /workspace/junit.xml \\',
  '  --evidence /workspace/nimbus-evidence.tar.gz \\',
  '  -- go test ./... -v',
].join('\n')

const STATUS_STYLE = {
  queued: 'border-stone-300 bg-stone-100 text-stone-700 dark:border-stone-700 dark:bg-stone-800 dark:text-stone-300',
  running: 'border-blue-500/30 bg-blue-500/10 text-blue-700 dark:text-blue-400',
  passed: 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400',
  failed: 'border-red-400/30 bg-red-500/10 text-red-700 dark:text-red-400',
  canceled: 'border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400',
}

function Status({ value }) {
  return (
    <span className={`inline-flex rounded-full border px-2 py-0.5 text-xs font-medium ${STATUS_STYLE[value] || STATUS_STYLE.queued}`}>
      {value}
    </span>
  )
}

function formatTime(value) {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

function elapsed(session) {
  const start = new Date(session.started_at).getTime()
  const end = new Date(session.ended_at || Date.now()).getTime()
  if (!Number.isFinite(start) || !Number.isFinite(end)) return '—'
  const seconds = Math.max(0, Math.round((end - start) / 1000))
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  return `${minutes}m ${seconds % 60}s`
}

function SessionList() {
  const navigate = useNavigate()
  const { workspace } = useDashboard()
  const [sessions, setSessions] = useState([])
  const [status, setStatus] = useState('')
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [showCreate, setShowCreate] = useState(false)
  const [form, setForm] = useState({ name: '', source: 'dashboard', ref: '', retention_h: 168 })
  const [saving, setSaving] = useState(false)

  const load = useCallback(async () => {
    try {
      const query = new URLSearchParams({ limit: '200' })
      if (status) query.set('status', status)
      const data = await api(`/api/v1/sessions?${query}`)
      setSessions(asArray(data, 'sessions'))
      setError('')
    } catch (e) {
      setError(e.message)
    } finally {
      setLoading(false)
    }
  }, [status])

  useEffect(() => {
    load()
    const timer = setInterval(load, 3000)
    return () => clearInterval(timer)
  }, [load, workspace])

  const create = async (event) => {
    event.preventDefault()
    setSaving(true)
    try {
      const data = await api('/api/v1/sessions', {
        method: 'POST',
        body: {
          name: form.name,
          source: form.source,
          ref: form.ref,
          retention_s: Math.max(1, Number(form.retention_h)) * 3600,
          metadata: { created_from: 'dashboard' },
        },
      })
      navigate(`/dashboard/sessions/${data.session.id}`)
    } catch (e) {
      setError(e.message)
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <div>
          <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">Test sessions</h2>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
            Durable CI/test evidence, topology changes, request traces, and audit events for {workspace}.
          </p>
        </div>
        <div className="ml-auto flex items-center gap-2">
          <Dropdown
            className="w-36"
            value={status}
            options={[
              { value: '', label: 'All statuses' },
              ...['queued', 'running', 'passed', 'failed', 'canceled'].map((value) => ({ value, label: value })),
            ]}
            onChange={setStatus}
            ariaLabel="Session status"
            align="right"
          />
          <button type="button" className="btn-primary" onClick={() => setShowCreate((value) => !value)}>
            {showCreate ? 'Close' : 'New session'}
          </button>
        </div>
      </div>

      <section className="card p-5" aria-labelledby="built-in-test-runner-title">
        <div className="flex flex-wrap items-start gap-3">
          <div className="min-w-0 flex-1">
            <h3 id="built-in-test-runner-title" className="font-semibold text-stone-900 dark:text-stone-100">
              Built-in Terratest runner
            </h3>
            <p className="mt-1 max-w-3xl text-sm leading-6 text-stone-600 dark:text-stone-400">
              The emulator image includes Nimbus, Go, and OpenTofu. Mount a Terraform module and run its Terratest suite in a disposable, isolated Nimbus instance with JUnit and full evidence output.
            </p>
          </div>
          <CopyButton text={BUILT_IN_TEST_COMMAND} />
        </div>
        <pre className="scroll-slim mt-4 overflow-x-auto rounded-lg bg-stone-950 p-4 text-xs leading-5 text-stone-100"><code>{BUILT_IN_TEST_COMMAND}</code></pre>
        <p className="mt-3 text-xs leading-5 text-stone-500 dark:text-stone-400">
          macOS/Linux command. Test code runs only through this explicit disposable-container invocation; the dashboard cannot remotely execute repository code. Review the generated artifacts locally after the container exits.
        </p>
      </section>

      {showCreate && (
        <form className="card grid gap-4 p-4 md:grid-cols-4" onSubmit={create}>
          <label className="md:col-span-2">
            <span className="label">Name</span>
            <input className="input" required value={form.name} onChange={(event) => setForm({ ...form, name: event.target.value })} placeholder="PR 142 infrastructure tests" />
          </label>
          <label>
            <span className="label">Source</span>
            <input className="input" value={form.source} onChange={(event) => setForm({ ...form, source: event.target.value })} placeholder="github" />
          </label>
          <label>
            <span className="label">Retention hours</span>
            <input className="input" min="1" type="number" value={form.retention_h} onChange={(event) => setForm({ ...form, retention_h: event.target.value })} />
          </label>
          <label className="md:col-span-3">
            <span className="label">Source ref</span>
            <input className="input" value={form.ref} onChange={(event) => setForm({ ...form, ref: event.target.value })} placeholder="refs/pull/142/head" />
          </label>
          <div className="flex items-end justify-end">
            <button className="btn-primary" disabled={saving}>{saving ? 'Creating…' : 'Start session'}</button>
          </div>
        </form>
      )}

      {error && <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{error}</div>}

      <div className="card overflow-hidden">
        <div className="overflow-x-auto">
          <table className="w-full min-w-[760px] text-left text-sm">
            <thead className="border-b border-stone-200 bg-stone-50 text-xs uppercase tracking-wide text-stone-500 dark:border-stone-800 dark:bg-stone-900/60 dark:text-stone-400">
              <tr><th className="px-4 py-3">Session</th><th className="px-4 py-3">Status</th><th className="px-4 py-3">Started</th><th className="px-4 py-3">Duration</th><th className="px-4 py-3">Evidence</th><th className="w-10 px-4 py-3" /></tr>
            </thead>
            <tbody className="divide-y divide-stone-100 dark:divide-stone-800/70">
              {!loading && sessions.length === 0 && <tr><td className="px-4 py-12 text-center text-stone-500 dark:text-stone-400" colSpan="6">No sessions match this workspace and status.</td></tr>}
              {sessions.map((session) => (
                <tr key={session.id} className="hover:bg-stone-50 dark:hover:bg-stone-800/30">
                  <td className="px-4 py-3"><Link className="font-medium text-stone-900 hover:text-amber-700 dark:text-stone-100 dark:hover:text-amber-400" to={`/dashboard/sessions/${session.id}`}>{session.name}</Link><p className="mt-0.5 font-mono text-xs text-stone-400">{session.id}</p>{(session.source || session.ref) && <p className="mt-1 text-xs text-stone-500">{[session.source, session.ref].filter(Boolean).join(' · ')}</p>}</td>
                  <td className="px-4 py-3"><Status value={session.status} />{session.exit_code !== undefined && <p className="mt-1 text-xs text-stone-500">exit {session.exit_code}</p>}</td>
                  <td className="px-4 py-3 text-stone-600 dark:text-stone-300">{formatTime(session.started_at)}</td>
                  <td className="px-4 py-3 text-stone-600 dark:text-stone-300">{elapsed(session)}</td>
                  <td className="px-4 py-3 text-xs text-stone-500"><span>{session.request_count} requests</span><span className="mx-1">·</span><span>{session.audit_count} audits</span><br /><span>{session.final_resource_count || session.baseline_resource_count} resources</span></td>
                  <td className="px-4 py-3"><Link aria-label={`Open ${session.name}`} to={`/dashboard/sessions/${session.id}`}><ChevronRightIcon className="h-4 w-4 text-stone-400" /></Link></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}

function SessionDetail({ sessionId }) {
  const navigate = useNavigate()
  const { workspace } = useDashboard()
  const [session, setSession] = useState(null)
  const [requests, setRequests] = useState([])
  const [audits, setAudits] = useState([])
  const [topology, setTopology] = useState(null)
  const [tab, setTab] = useState('requests')
  const [error, setError] = useState('')
  const [working, setWorking] = useState(false)

  const load = useCallback(async () => {
    try {
      const [sessionData, requestData, auditData, topologyData] = await Promise.all([
        api(`/api/v1/sessions/${encodeURIComponent(sessionId)}`),
        api(`/api/v1/sessions/${encodeURIComponent(sessionId)}/requests?limit=500`),
        api(`/api/v1/sessions/${encodeURIComponent(sessionId)}/audit?limit=500`),
        api(`/api/v1/sessions/${encodeURIComponent(sessionId)}/topology`),
      ])
      setSession(sessionData.session)
      setRequests(asArray(requestData, 'requests'))
      setAudits(asArray(auditData, 'entries'))
      setTopology(topologyData)
      setError('')
    } catch (e) {
      setError(e.message)
    }
  }, [sessionId])

  useEffect(() => {
    load()
    const timer = setInterval(() => {
      if (!session || session.status === 'running' || session.status === 'queued') load()
    }, 2500)
    return () => clearInterval(timer)
  }, [load, session?.status, workspace])

  const finish = async (status) => {
    setWorking(true)
    try {
      await api(`/api/v1/sessions/${encodeURIComponent(sessionId)}`, { method: 'PATCH', body: { status, exit_code: status === 'passed' ? 0 : 1 } })
      await load()
    } catch (e) {
      setError(e.message)
    } finally {
      setWorking(false)
    }
  }

  const download = async () => {
    setWorking(true)
    try {
      const response = await api(`/api/v1/sessions/${encodeURIComponent(sessionId)}/evidence`, { raw: true })
      const href = URL.createObjectURL(await response.blob())
      const anchor = document.createElement('a')
      anchor.href = href
      anchor.download = `nimbus-session-${sessionId}.tar.gz`
      document.body.appendChild(anchor)
      anchor.click()
      anchor.remove()
      URL.revokeObjectURL(href)
    } catch (e) {
      setError(e.message)
    } finally {
      setWorking(false)
    }
  }

  const remove = async () => {
    if (!window.confirm(`Delete session ${sessionId} and its correlated request/audit evidence?`)) return
    setWorking(true)
    try {
      await api(`/api/v1/sessions/${encodeURIComponent(sessionId)}`, { method: 'DELETE' })
      navigate('/dashboard/sessions')
    } catch (e) {
      setError(e.message)
      setWorking(false)
    }
  }

  const diffCounts = useMemo(() => {
    const diff = topology?.diff || {}
    return {
      added: asArray(diff, 'added_resources').length,
      changed: asArray(diff, 'changed_resources').length,
      removed: asArray(diff, 'removed_resources').length,
      links: asArray(diff, 'added_links').length + asArray(diff, 'removed_links').length,
    }
  }, [topology])

  if (!session) return <div className="space-y-4"><Link className="text-sm text-amber-700 dark:text-amber-400" to="/dashboard/sessions">← All sessions</Link>{error ? <div className="card p-6 text-red-600">{error}</div> : <div className="card p-6 text-stone-500">Loading session…</div>}</div>

  return (
    <div className="space-y-4">
      <Link className="text-sm text-amber-700 hover:underline dark:text-amber-400" to="/dashboard/sessions">← All sessions</Link>
      <div className="card p-5">
        <div className="flex flex-wrap items-start gap-3">
          <div><div className="flex items-center gap-2"><h2 className="text-xl font-semibold text-stone-900 dark:text-stone-100">{session.name}</h2><Status value={session.status} /></div><p className="mt-1 font-mono text-xs text-stone-400">{session.id}</p><p className="mt-2 text-sm text-stone-500">{[session.source, session.ref, session.commit_sha].filter(Boolean).join(' · ') || 'No source metadata'}</p></div>
          <div className="ml-auto flex flex-wrap gap-2"><button type="button" className="btn-secondary" disabled={working} onClick={download}>Download evidence</button>{['running', 'queued'].includes(session.status) && <><button type="button" className="btn-secondary" disabled={working} onClick={() => finish('passed')}>Mark passed</button><button type="button" className="btn-danger" disabled={working} onClick={() => finish('failed')}>Mark failed</button></>}<button type="button" className="btn-danger" disabled={working} onClick={remove}><TrashIcon className="h-4 w-4" /> Delete</button></div>
        </div>
        <div className="mt-5 grid gap-3 sm:grid-cols-2 lg:grid-cols-5">{[
          ['Started', formatTime(session.started_at)], ['Duration', elapsed(session)], ['Requests', session.request_count], ['Audits', session.audit_count], ['Expires', formatTime(session.expires_at)],
        ].map(([label, value]) => <div key={label} className="rounded-lg border border-stone-200 p-3 dark:border-stone-800"><p className="label">{label}</p><p className="mt-1 text-sm font-medium text-stone-800 dark:text-stone-200">{value}</p></div>)}</div>
      </div>

      {error && <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{error}</div>}

      <div className="flex gap-1 border-b border-stone-200 dark:border-stone-800">{[['requests', `Requests (${requests.length})`], ['audit', `Audit (${audits.length})`], ['topology', `Topology (+${diffCounts.added} ~${diffCounts.changed} −${diffCounts.removed})`], ['metadata', 'Metadata']].map(([value, label]) => <button key={value} type="button" onClick={() => setTab(value)} className={`border-b-2 px-3 py-2 text-sm font-medium ${tab === value ? 'border-amber-600 text-amber-800 dark:text-amber-400' : 'border-transparent text-stone-500 hover:text-stone-800 dark:hover:text-stone-200'}`}>{label}</button>)}</div>

      {tab === 'requests' && <div className="card divide-y divide-stone-100 dark:divide-stone-800">{requests.length === 0 ? <p className="p-8 text-center text-sm text-stone-500">No correlated provider requests yet. Send X-Nimbus-Session: {session.id}.</p> : requests.map((request) => <div key={request.id} className="grid gap-2 px-4 py-3 text-sm md:grid-cols-[90px_1fr_80px_90px]"><span className="font-mono font-medium">{request.method}</span><span className="min-w-0 truncate font-mono text-xs">{request.path}</span><span className={Number(request.status) >= 400 ? 'text-red-600 dark:text-red-400' : 'text-emerald-600 dark:text-emerald-400'}>{request.status}</span><span className="text-stone-500">{request.latency_ms}ms</span></div>)}</div>}

      {tab === 'audit' && <div className="card divide-y divide-stone-100 dark:divide-stone-800">{audits.length === 0 ? <p className="p-8 text-center text-sm text-stone-500">No correlated mutations.</p> : audits.map((entry) => <div key={entry.id} className="px-4 py-3"><div className="flex flex-wrap items-center gap-2 text-sm"><span className={`h-2 w-2 rounded-full ${PROVIDER_DOT[entry.provider] || 'bg-stone-400'}`} /><span className="font-mono text-xs">{entry.action}</span><span className="ml-auto text-stone-500">{entry.status}</span></div><p className="mt-1 text-xs text-stone-500">{entry.principal || 'anonymous'} · {formatTime(entry.ts)}</p></div>)}</div>}

      {tab === 'topology' && <div className="grid gap-4 md:grid-cols-2"><div className="card p-4"><p className="label">Resource changes</p><div className="mt-3 grid grid-cols-3 gap-2 text-center">{[['Added', diffCounts.added, 'text-emerald-600 dark:text-emerald-400'], ['Changed', diffCounts.changed, 'text-amber-600'], ['Removed', diffCounts.removed, 'text-red-600']].map(([label, value, color]) => <div key={label} className="rounded-lg bg-stone-50 p-3 dark:bg-stone-900"><p className={`text-2xl font-semibold ${color}`}>{value}</p><p className="text-xs text-stone-500">{label}</p></div>)}</div></div><div className="card p-4"><p className="label">Topology snapshots</p><p className="mt-3 text-sm text-stone-600 dark:text-stone-300">Baseline: {topology?.baseline?.resources?.length || 0} resources / {topology?.baseline?.links?.length || 0} links</p><p className="mt-2 text-sm text-stone-600 dark:text-stone-300">Final/current: {topology?.final?.resources?.length || 0} resources / {topology?.final?.links?.length || 0} links</p><p className="mt-2 text-sm text-stone-600 dark:text-stone-300">Changed links: {diffCounts.links}</p></div><pre className="card scroll-slim max-h-[32rem] overflow-auto p-4 font-mono text-xs md:col-span-2">{prettyJSON(topology?.diff || {})}</pre></div>}

      {tab === 'metadata' && <pre className="card scroll-slim max-h-[32rem] overflow-auto p-4 font-mono text-xs">{prettyJSON({ ...session, metadata: session.metadata })}</pre>}
    </div>
  )
}

export default function Sessions() {
  const { sessionId } = useParams()
  return sessionId ? <SessionDetail sessionId={sessionId} /> : <SessionList />
}
