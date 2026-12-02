import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, asArray, prettyJSON } from '../../api.js'
import { useAuth } from '../../auth.jsx'
import Dropdown from '../../components/Dropdown.jsx'
import { DownloadIcon, PlusIcon, RefreshIcon, TrashIcon } from '../../icons.jsx'
import { useDashboard } from './DashboardLayout.jsx'

const EMPTY_CAPTURE = {
  name: '', description: '', source: 'emulator', provider: '', service: '', method: '', path_pattern: '',
  ignore_json_paths: '', unordered_json_paths: '',
}
const EMPTY_SOURCE = {
  name: '', provider: '', mode: 'push', url: '', authorization_env: '', interval_seconds: 300,
  prune: false, conflict_policy: 'skip', enabled: true,
}

function Badge({ value }) {
  const tone = ['completed', 'stopped'].includes(value)
    ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
    : ['failed', 'partial'].includes(value)
      ? 'border-red-400/30 bg-red-500/10 text-red-700 dark:text-red-400'
      : 'border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400'
  return <span className={`inline-flex rounded-full border px-2 py-0.5 text-xs font-medium ${tone}`}>{value || 'never'}</span>
}

function formatTime(value) {
  if (!value) return '—'
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? value : parsed.toLocaleString()
}

function pointerList(value) {
  return value.split(',').map((item) => item.trim()).filter(Boolean)
}

function downloadBlob(blob, filename) {
  const href = URL.createObjectURL(blob)
  const anchor = document.createElement('a')
  anchor.href = href
  anchor.download = filename
  document.body.appendChild(anchor)
  anchor.click()
  anchor.remove()
  URL.revokeObjectURL(href)
}

export default function Fidelity() {
  const { enabled, principal } = useAuth()
  const { workspace } = useDashboard()
  const [captures, setCaptures] = useState([])
  const [replays, setReplays] = useState([])
  const [sources, setSources] = useState([])
  const [captureForm, setCaptureForm] = useState(EMPTY_CAPTURE)
  const [sourceForm, setSourceForm] = useState(EMPTY_SOURCE)
  const [selectedReplay, setSelectedReplay] = useState(null)
  const [diffs, setDiffs] = useState([])
  const [selectedSource, setSelectedSource] = useState(null)
  const [replicationRuns, setReplicationRuns] = useState([])
  const [inventoryFiles, setInventoryFiles] = useState({})
  const [workspaceRole, setWorkspaceRole] = useState('')
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState(false)

  const deploymentAdmin = !enabled || principal?.role === 'admin'
  const canManageSources = deploymentAdmin || workspaceRole === 'admin'
  const canMutate = !enabled || deploymentAdmin || (
    ['developer', 'admin'].includes(principal?.role) && ['developer', 'admin'].includes(workspaceRole)
  )

  const flash = (text) => {
    setMessage(text)
    window.setTimeout(() => setMessage(''), 3000)
  }

  const load = useCallback(async () => {
    try {
      const [captureData, replayData, sourceData] = await Promise.all([
        api('/api/v1/fidelity/captures?limit=200'),
        api('/api/v1/fidelity/replays?limit=200'),
        api('/api/v1/fidelity/replication/sources'),
      ])
      setCaptures(asArray(captureData, 'captures'))
      setReplays(asArray(replayData, 'replays'))
      setSources(asArray(sourceData, 'sources'))
      if (enabled && principal) {
        try {
          const data = await api('/api/v1/workspaces')
          setWorkspaceRole(asArray(data, 'workspaces').find((item) => item.name === workspace)?.role || '')
        } catch {
          setWorkspaceRole('')
        }
      }
      setError('')
    } catch (reason) {
      setError(reason.message)
    }
  }, [enabled, principal, workspace])

  useEffect(() => { load() }, [load])

  const createCapture = async (event) => {
    event.preventDefault()
    setBusy(true)
    try {
      await api('/api/v1/fidelity/captures', {
        method: 'POST',
        body: {
          ...captureForm,
          ignore_json_paths: pointerList(captureForm.ignore_json_paths),
          unordered_json_paths: pointerList(captureForm.unordered_json_paths),
        },
      })
      setCaptureForm(EMPTY_CAPTURE)
      await load()
      flash('Capture started. Matching emulator traffic is now recorded.')
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const stopCapture = async (capture) => {
    setBusy(true)
    try {
      await api(`/api/v1/fidelity/captures/${encodeURIComponent(capture.id)}/stop`, { method: 'POST' })
      await load()
      flash(`Stopped ${capture.name}.`)
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const deleteCapture = async (capture) => {
    if (!window.confirm(`Delete capture ${capture.name}, all replay runs, and diff evidence?`)) return
    try {
      await api(`/api/v1/fidelity/captures/${encodeURIComponent(capture.id)}`, { method: 'DELETE' })
      if (selectedReplay?.capture_id === capture.id) {
        setSelectedReplay(null)
        setDiffs([])
      }
      await load()
    } catch (reason) {
      setError(reason.message)
    }
  }

  const exportCapture = async (capture) => {
    try {
      const response = await api(`/api/v1/fidelity/captures/${encodeURIComponent(capture.id)}/export`, { raw: true })
      downloadBlob(await response.blob(), `nimbus-${capture.name}.json`)
    } catch (reason) {
      setError(reason.message)
    }
  }

  const replayCapture = async (capture) => {
    setBusy(true)
    try {
      const run = await api(`/api/v1/fidelity/captures/${encodeURIComponent(capture.id)}/replay`, { method: 'POST', body: {} })
      await load()
      await inspectReplay(run)
      flash(`Replay finished: ${run.matched}/${run.total} matched.`)
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const inspectReplay = async (run) => {
    setSelectedReplay(run)
    try {
      const data = await api(`/api/v1/fidelity/replays/${encodeURIComponent(run.id)}/diffs`)
      setDiffs(asArray(data, 'diffs'))
    } catch (reason) {
      setError(reason.message)
    }
  }

  const createSource = async (event) => {
    event.preventDefault()
    setBusy(true)
    try {
      const body = {
        ...sourceForm,
        interval_seconds: sourceForm.mode === 'pull' ? Number(sourceForm.interval_seconds) : 0,
        url: sourceForm.mode === 'pull' ? sourceForm.url : '',
        authorization_env: sourceForm.mode === 'pull' ? sourceForm.authorization_env : '',
      }
      await api('/api/v1/fidelity/replication/sources', { method: 'POST', body })
      setSourceForm(EMPTY_SOURCE)
      await load()
      flash('Replication source created.')
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const syncSource = async (source) => {
    setBusy(true)
    try {
      const run = await api(`/api/v1/fidelity/replication/sources/${encodeURIComponent(source.id)}/sync`, { method: 'POST' })
      await load()
      await inspectSource(source)
      flash(`Replication ${run.status}: ${run.imported} imported, ${run.updated} updated.`)
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const pushInventory = async (source) => {
    const file = inventoryFiles[source.id]
    if (!file) {
      setError(`Choose an inventory-v1 JSON file for ${source.name}.`)
      return
    }
    setBusy(true)
    try {
      const body = JSON.parse(await file.text())
      const run = await api(`/api/v1/fidelity/replication/sources/${encodeURIComponent(source.id)}/inventory`, { method: 'POST', body })
      await load()
      await inspectSource(source)
      flash(`Inventory ${run.status}: ${run.imported} imported, ${run.updated} updated, ${run.pruned} pruned.`)
    } catch (reason) {
      setError(reason.message)
    } finally {
      setBusy(false)
    }
  }

  const inspectSource = async (source) => {
    setSelectedSource(source)
    try {
      const data = await api(`/api/v1/fidelity/replication/sources/${encodeURIComponent(source.id)}/runs?limit=100`)
      setReplicationRuns(asArray(data, 'runs'))
    } catch (reason) {
      setError(reason.message)
    }
  }

  const deleteSource = async (source) => {
    if (!window.confirm(`Delete source ${source.name}? Mirrored resources will remain as local resources.`)) return
    try {
      await api(`/api/v1/fidelity/replication/sources/${encodeURIComponent(source.id)}`, { method: 'DELETE' })
      if (selectedSource?.id === source.id) {
        setSelectedSource(null)
        setReplicationRuns([])
      }
      await load()
    } catch (reason) {
      setError(reason.message)
    }
  }

  const score = useMemo(() => {
    if (!selectedReplay?.total) return '—'
    return `${Math.round((selectedReplay.matched / selectedReplay.total) * 100)}%`
  }, [selectedReplay])

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start gap-3">
        <div>
          <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">Capture, replay, and live replication</h2>
          <p className="mt-1 max-w-3xl text-sm text-stone-500 dark:text-stone-400">
            Record sanitized workspace traffic, replay it in disposable Nimbus state, inspect structural diffs, and mirror normalized inventories without storing cloud credentials.
          </p>
        </div>
        <button type="button" className="btn-secondary ml-auto" onClick={load}><RefreshIcon className="h-4 w-4" /> Refresh</button>
      </div>
      {error && <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{error}</div>}
      {message && <div className="rounded-lg border border-emerald-300 bg-emerald-50 px-4 py-2 text-sm text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300">{message}</div>}

      <section className="space-y-3">
        <div><h3 className="font-semibold">Sanitized captures</h3><p className="text-sm text-stone-500">Use <code>nimbus capture</code> for real-cloud traffic; this form records matching emulator calls.</p></div>
        {canMutate ? <form className="card grid gap-3 p-4 md:grid-cols-4" onSubmit={createCapture}>
          <label><span className="label">Name</span><input className="input" required value={captureForm.name} onChange={(event) => setCaptureForm({ ...captureForm, name: event.target.value })} /></label>
          <label><span className="label">Provider</span><Dropdown value={captureForm.provider} options={[{ value: '', label: 'Any' }, { value: 'aws', label: 'AWS' }, { value: 'azure', label: 'Azure' }, { value: 'gcp', label: 'GCP' }]} onChange={(value) => setCaptureForm({ ...captureForm, provider: value })} /></label>
          <label><span className="label">Service</span><input className="input" value={captureForm.service} onChange={(event) => setCaptureForm({ ...captureForm, service: event.target.value })} placeholder="s3" /></label>
          <label><span className="label">Method</span><Dropdown value={captureForm.method} options={[{ value: '', label: 'Any' }, ...['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE'].map((method) => ({ value: method, label: method }))]} onChange={(value) => setCaptureForm({ ...captureForm, method: value })} /></label>
          <label className="md:col-span-2"><span className="label">Path pattern</span><input className="input" value={captureForm.path_pattern} onChange={(event) => setCaptureForm({ ...captureForm, path_pattern: event.target.value })} placeholder="/buckets/*" /></label>
          <label><span className="label">Ignore JSON pointers</span><input className="input" value={captureForm.ignore_json_paths} onChange={(event) => setCaptureForm({ ...captureForm, ignore_json_paths: event.target.value })} placeholder="/timestamp, /requestId" /></label>
          <label><span className="label">Unordered arrays</span><input className="input" value={captureForm.unordered_json_paths} onChange={(event) => setCaptureForm({ ...captureForm, unordered_json_paths: event.target.value })} placeholder="/items" /></label>
          <div className="md:col-span-4 flex justify-end"><button className="btn-primary" disabled={busy}><PlusIcon className="h-4 w-4" /> Start capture</button></div>
        </form> : <div className="card p-4 text-sm text-stone-500">Viewer access is read-only. A developer or administrator can start and replay captures.</div>}
        <div className="card overflow-x-auto">
          <table className="w-full min-w-[800px] text-left text-sm">
            <thead className="border-b border-stone-200 bg-stone-50 text-xs uppercase text-stone-500 dark:border-stone-800 dark:bg-stone-900/60"><tr><th className="px-4 py-3">Capture</th><th className="px-4 py-3">Filters</th><th className="px-4 py-3">Interactions</th><th className="px-4 py-3">Status</th><th className="px-4 py-3 text-right">Actions</th></tr></thead>
            <tbody className="divide-y divide-stone-100 dark:divide-stone-800">
              {captures.length === 0 && <tr><td colSpan="5" className="px-4 py-10 text-center text-stone-500">No captures in {workspace}.</td></tr>}
              {captures.map((capture) => <tr key={capture.id}>
                <td className="px-4 py-3"><p className="font-medium">{capture.name}</p><p className="font-mono text-xs text-stone-400">{capture.id}</p></td>
                <td className="px-4 py-3 text-xs text-stone-500">{[capture.provider, capture.service, capture.method, capture.path_pattern].filter(Boolean).join(' · ') || 'All traffic'}<br />{capture.source}</td>
                <td className="px-4 py-3">{capture.interaction_count}</td>
                <td className="px-4 py-3"><Badge value={capture.status} /><p className="mt-1 text-xs text-stone-400">{formatTime(capture.updated_at)}</p></td>
                <td className="px-4 py-3"><div className="flex justify-end gap-1">
                  {canMutate && capture.status === 'recording' && <button className="btn-secondary" type="button" onClick={() => stopCapture(capture)}>Stop</button>}
                  {canMutate && capture.status === 'stopped' && <button className="btn-primary" type="button" disabled={busy} onClick={() => replayCapture(capture)}>Replay isolated</button>}
                  <button type="button" className="rounded p-2 text-stone-500 hover:bg-stone-100 dark:hover:bg-stone-800" title="Export cassette" onClick={() => exportCapture(capture)}><DownloadIcon className="h-4 w-4" /></button>
                  {canMutate && <button type="button" className="rounded p-2 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/40" onClick={() => deleteCapture(capture)}><TrashIcon className="h-4 w-4" /></button>}
                </div></td>
              </tr>)}
            </tbody>
          </table>
        </div>
      </section>

      <section className="grid gap-4 xl:grid-cols-2">
        <div className="card overflow-hidden"><div className="border-b border-stone-200 px-4 py-3 dark:border-stone-800"><h3 className="font-semibold">Replay runs</h3></div><div className="max-h-80 overflow-auto divide-y divide-stone-100 dark:divide-stone-800">{replays.length === 0 && <p className="p-6 text-center text-sm text-stone-500">No replay evidence yet.</p>}{replays.map((run) => <button type="button" key={run.id} onClick={() => inspectReplay(run)} className="flex w-full items-center gap-3 px-4 py-3 text-left hover:bg-stone-50 dark:hover:bg-stone-800/30"><div className="min-w-0 flex-1"><p className="truncate font-mono text-xs">{run.id}</p><p className="mt-1 text-xs text-stone-500">{run.matched} matched · {run.mismatched} mismatched · {run.skipped} skipped · {run.errors} errors</p></div><Badge value={run.status} /></button>)}</div></div>
        <div className="card overflow-hidden"><div className="border-b border-stone-200 px-4 py-3 dark:border-stone-800"><h3 className="font-semibold">Structural diff evidence</h3>{selectedReplay && <p className="mt-1 text-xs text-stone-500">Score {score} · {selectedReplay.id}</p>}</div><div className="max-h-80 overflow-auto">{!selectedReplay && <p className="p-6 text-center text-sm text-stone-500">Select a replay run.</p>}{selectedReplay && diffs.length === 0 && <p className="p-6 text-center text-sm text-stone-500">No interaction diffs.</p>}{diffs.map((diff) => <div key={diff.id || diff.sequence} className="border-b border-stone-100 p-4 last:border-0 dark:border-stone-800"><div className="flex items-center gap-2"><Badge value={diff.outcome} /><span className="text-xs text-stone-500">interaction {diff.sequence} · {diff.latency_ms} ms</span></div>{diff.error && <p className="mt-2 text-xs text-red-600">{diff.error}</p>}{(diff.differences || []).map((difference, index) => <div key={`${difference.path}-${index}`} className="mt-2 rounded bg-stone-50 p-2 font-mono text-xs dark:bg-stone-900"><p>{difference.kind} {difference.path || '/'}</p><pre className="mt-1 overflow-auto whitespace-pre-wrap text-stone-500">expected {prettyJSON(difference.expected)}{`\n`}actual   {prettyJSON(difference.actual)}</pre></div>)}</div>)}</div></div>
      </section>

      <section className="space-y-3">
        <div><h3 className="font-semibold">Live inventory replication</h3><p className="text-sm text-stone-500">Push a versioned inventory or let a deployment administrator schedule a credential-reference-only HTTPS pull.</p></div>
        {canManageSources && <form className="card grid gap-3 p-4 md:grid-cols-4" onSubmit={createSource}>
          <label><span className="label">Name</span><input className="input" required value={sourceForm.name} onChange={(event) => setSourceForm({ ...sourceForm, name: event.target.value })} /></label>
          <label><span className="label">Mode</span><Dropdown value={sourceForm.mode} options={[{ value: 'push', label: 'Push' }, ...(deploymentAdmin ? [{ value: 'pull', label: 'Pull' }] : [])]} onChange={(value) => setSourceForm({ ...sourceForm, mode: value })} /></label>
          <label><span className="label">Provider</span><Dropdown value={sourceForm.provider} options={[{ value: '', label: 'Mixed' }, { value: 'aws', label: 'AWS' }, { value: 'azure', label: 'Azure' }, { value: 'gcp', label: 'GCP' }]} onChange={(value) => setSourceForm({ ...sourceForm, provider: value })} /></label>
          <label><span className="label">Conflict</span><Dropdown value={sourceForm.conflict_policy} options={[{ value: 'skip', label: 'Skip existing' }, { value: 'overwrite', label: 'Overwrite/transfer' }]} onChange={(value) => setSourceForm({ ...sourceForm, conflict_policy: value })} /></label>
          {sourceForm.mode === 'pull' && <><label className="md:col-span-2"><span className="label">HTTPS inventory URL</span><input className="input" required value={sourceForm.url} onChange={(event) => setSourceForm({ ...sourceForm, url: event.target.value })} /></label><label><span className="label">Authorization env name</span><input className="input" value={sourceForm.authorization_env} onChange={(event) => setSourceForm({ ...sourceForm, authorization_env: event.target.value })} placeholder="NIMBUS_REPLICATION_AUTH_AWS" /></label><label><span className="label">Interval seconds</span><input className="input" type="number" min="60" max="86400" value={sourceForm.interval_seconds} onChange={(event) => setSourceForm({ ...sourceForm, interval_seconds: event.target.value })} /></label></>}
          <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={sourceForm.prune} onChange={(event) => setSourceForm({ ...sourceForm, prune: event.target.checked })} /> Prune missing source-owned resources</label>
          <div className="md:col-span-3 flex justify-end"><button className="btn-primary" disabled={busy}><PlusIcon className="h-4 w-4" /> Create source</button></div>
        </form>}
        <div className="card divide-y divide-stone-100 dark:divide-stone-800">
          {sources.length === 0 && <p className="p-8 text-center text-sm text-stone-500">No replication sources in {workspace}.</p>}
          {sources.map((source) => <div key={source.id} className="p-4">
            <div className="flex flex-wrap items-center gap-3">
              <div className="min-w-0 flex-1"><p className="font-medium">{source.name} <span className="ml-1 rounded bg-stone-100 px-1.5 py-0.5 font-mono text-[10px] uppercase dark:bg-stone-800">{source.mode}</span></p><p className="font-mono text-xs text-stone-400">{source.id}</p><p className="mt-1 text-xs text-stone-500">{source.provider || 'mixed'} · {source.conflict_policy} conflicts · prune {source.prune ? 'on' : 'off'}{source.authorization_configured ? ' · authorization configured' : ''}{source.last_error ? ` · ${source.last_error}` : ''}</p></div>
              <Badge value={source.last_status} />
              {source.mode === 'pull' && deploymentAdmin && <button className="btn-primary" disabled={busy} type="button" onClick={() => syncSource(source)}>Sync now</button>}
              <button className="btn-secondary" type="button" onClick={() => inspectSource(source)}>Runs</button>
              {canManageSources && <button type="button" className="rounded p-2 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/40" onClick={() => deleteSource(source)}><TrashIcon className="h-4 w-4" /></button>}
            </div>
            {source.mode === 'push' && canMutate && <div className="mt-3 flex flex-wrap items-center gap-2"><input className="input max-w-md py-1.5 text-xs" type="file" accept="application/json,.json" onChange={(event) => setInventoryFiles({ ...inventoryFiles, [source.id]: event.target.files?.[0] })} /><button type="button" className="btn-secondary" disabled={busy} onClick={() => pushInventory(source)}>Push inventory-v1</button></div>}
          </div>)}
        </div>
        {selectedSource && <div className="card overflow-x-auto"><div className="border-b border-stone-200 px-4 py-3 dark:border-stone-800"><h4 className="font-semibold">Runs for {selectedSource.name}</h4></div><table className="w-full min-w-[760px] text-left text-sm"><thead className="text-xs uppercase text-stone-500"><tr><th className="px-4 py-3">Started</th><th className="px-4 py-3">Status</th><th className="px-4 py-3">Discovered</th><th className="px-4 py-3">Applied</th><th className="px-4 py-3">Conflicts</th><th className="px-4 py-3">Pruned</th><th className="px-4 py-3">Errors</th></tr></thead><tbody>{replicationRuns.map((run) => <tr key={run.id} className="border-t border-stone-100 dark:border-stone-800"><td className="px-4 py-3">{formatTime(run.started_at)}</td><td className="px-4 py-3"><Badge value={run.status} /></td><td className="px-4 py-3">{run.discovered}</td><td className="px-4 py-3">{run.imported + run.updated} <span className="text-xs text-stone-400">({run.registry_only} registry-only)</span></td><td className="px-4 py-3">{run.conflicted}</td><td className="px-4 py-3">{run.pruned}</td><td className="px-4 py-3">{run.errors}</td></tr>)}</tbody></table></div>}
      </section>
    </div>
  )
}
