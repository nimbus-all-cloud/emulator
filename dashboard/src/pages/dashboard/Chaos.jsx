import { useCallback, useEffect, useState } from 'react'
import { api, asArray } from '../../api.js'
import Dropdown from '../../components/Dropdown.jsx'
import { PlusIcon, RefreshIcon, TrashIcon, GaugeIcon } from '../../icons.jsx'

// Chaos engineering page: fault-injection rules + deterministic clock
// controls, backed by /api/v1/chaos/*. Route path: /dashboard/chaos
// (wired by the orchestrator post-merge; this file only renders the page).

const EMPTY_RULE = {
  namespace: '',
  provider: '',
  service: '',
  path_pattern: '',
  latency_ms: '',
  error_rate: '',
  error_status: '',
  error_body: '',
}

const EMPTY_SCENARIO = {
  name: '',
  namespace: '',
  provider: 'aws',
  service: 's3',
  path_pattern: '',
  repeat: false,
  steps: JSON.stringify([
    { name: 'healthy', calls: 2 },
    { name: 'outage', calls: 1, status: 503, body: '{"error":"planned outage"}' },
    { name: 'healed', calls: 1 },
  ], null, 2),
}

function describeRule(r) {
  const scope = [r.namespace && `ns:${r.namespace}`, r.provider, r.service, r.path_pattern]
    .filter(Boolean)
    .join(' · ')
  return scope || 'global (all calls)'
}

export default function Chaos() {
  const [rules, setRules] = useState([])
  const [scenarios, setScenarios] = useState([])
  const [clock, setClock] = useState(null)
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [form, setForm] = useState(EMPTY_RULE)
  const [scenarioForm, setScenarioForm] = useState(EMPTY_SCENARIO)
  const [freezeAt, setFreezeAt] = useState('')
  const [rate, setRate] = useState('')

  const refresh = useCallback(async () => {
    try {
      const [rulesData, scenarioData, clockData] = await Promise.all([
        api('/api/v1/chaos/rules'),
        api('/api/v1/chaos/scenarios'),
        api('/api/v1/chaos/clock'),
      ])
      setRules(asArray(rulesData, 'rules'))
      setScenarios(asArray(scenarioData, 'scenarios'))
      setClock(clockData)
      setError('')
    } catch (e) {
      setError(e.message)
    }
  }, [])

  useEffect(() => {
    refresh()
    const id = setInterval(refresh, 5000)
    return () => clearInterval(id)
  }, [refresh])

  const addRule = async (ev) => {
    ev.preventDefault()
    setMessage('')
    try {
      const body = {}
      if (form.namespace.trim()) body.namespace = form.namespace.trim()
      if (form.provider) body.provider = form.provider
      if (form.service.trim()) body.service = form.service.trim()
      if (form.path_pattern.trim()) body.path_pattern = form.path_pattern.trim()
      if (form.latency_ms !== '') body.latency_ms = Number(form.latency_ms)
      if (form.error_rate !== '') body.error_rate = Number(form.error_rate)
      if (form.error_status !== '') body.error_status = Number(form.error_status)
      if (form.error_body.trim()) body.error_body = form.error_body
      await api('/api/v1/chaos/rules', { method: 'POST', body })
      setForm(EMPTY_RULE)
      setMessage('Rule added')
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const toggleRule = async (rule) => {
    try {
      await api(`/api/v1/chaos/rules/${rule.id}`, {
        method: 'PATCH',
        body: { enabled: !rule.enabled },
      })
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const deleteRule = async (rule) => {
    try {
      await api(`/api/v1/chaos/rules/${rule.id}`, { method: 'DELETE' })
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const addScenario = async (event) => {
    event.preventDefault()
    setError('')
    setMessage('')
    try {
      const steps = JSON.parse(scenarioForm.steps)
      if (!Array.isArray(steps)) throw new Error('Scenario steps must be a JSON array')
      await api('/api/v1/chaos/scenarios', {
        method: 'POST',
        body: {
          name: scenarioForm.name.trim(),
          namespace: scenarioForm.namespace.trim(),
          provider: scenarioForm.provider,
          service: scenarioForm.service.trim(),
          path_pattern: scenarioForm.path_pattern.trim(),
          repeat: scenarioForm.repeat,
          steps,
        },
      })
      setScenarioForm(EMPTY_SCENARIO)
      setMessage('Stateful scenario added')
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const toggleScenario = async (scenario) => {
    try {
      await api(`/api/v1/chaos/scenarios/${scenario.id}`, {
        method: 'PATCH',
        body: { enabled: !scenario.enabled },
      })
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const resetScenario = async (scenario) => {
    try {
      await api(`/api/v1/chaos/scenarios/${scenario.id}/reset`, { method: 'POST' })
      setMessage(`Scenario “${scenario.name}” reset`)
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const deleteScenario = async (scenario) => {
    try {
      await api(`/api/v1/chaos/scenarios/${scenario.id}`, { method: 'DELETE' })
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const freezeClock = async (at) => {
    setMessage('')
    try {
      const body = { frozen: true }
      if (at) body.time = new Date(at).toISOString()
      await api('/api/v1/chaos/clock', { method: 'POST', body })
      setMessage(at ? `Clock frozen at ${new Date(at).toISOString()}` : 'Clock frozen at current time')
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const scaleClock = async (ev) => {
    ev.preventDefault()
    setMessage('')
    try {
      await api('/api/v1/chaos/clock', { method: 'POST', body: { rate: Number(rate) } })
      setMessage(`Clock rate set to ${rate}x`)
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const resetClock = async () => {
    setMessage('')
    try {
      await api('/api/v1/chaos/clock', { method: 'DELETE' })
      setMessage('Clock reset to real time')
      refresh()
    } catch (e) {
      setError(e.message)
    }
  }

  const clockActive = clock && (clock.frozen || (clock.rate && clock.rate !== 1))

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <span
          className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${
            clockActive
              ? 'border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400'
              : 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
          }`}
        >
          <span className={`h-1.5 w-1.5 rounded-full ${clockActive ? 'bg-amber-500' : 'bg-emerald-500'}`} />
          {clockActive
            ? clock.frozen
              ? `Clock frozen at ${clock.time}`
              : `Clock scaled ${clock.rate}x`
            : 'Real time'}
        </span>
        <p className="text-sm text-stone-500 dark:text-stone-400">
          {rules.length} rule{rules.length === 1 ? '' : 's'} · {scenarios.length} stateful scenario{scenarios.length === 1 ? '' : 's'}
        </p>
        <button type="button" className="btn-secondary ml-auto" onClick={refresh}>
          <RefreshIcon className="h-4 w-4" />
          Refresh
        </button>
      </div>

      {message && (
        <div className="rounded-lg border border-emerald-300 bg-emerald-50 px-4 py-2 text-sm text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300">{message}</div>
      )}
      {error && (
        <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          {error}
        </div>
      )}

      {/* --- deterministic scenarios --- */}
      <form onSubmit={addScenario} className="card p-5">
        <h3 className="font-medium text-stone-900 dark:text-stone-100">Add stateful scenario</h3>
        <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
          Run ordered phases by matching-call count. Status 0 or omitted passes through; 400–599 returns a scripted fault. A completed non-repeating scenario heals automatically.
        </p>
        <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <div>
            <label className="label" htmlFor="scenario-name">Name</label>
            <input id="scenario-name" className="input" required maxLength="120" placeholder="s3-transient-outage" value={scenarioForm.name} onChange={(event) => setScenarioForm({ ...scenarioForm, name: event.target.value })} />
          </div>
          <div>
            <label className="label" htmlFor="scenario-provider">Provider</label>
            <Dropdown id="scenario-provider" value={scenarioForm.provider} options={[
              { value: 'aws', label: 'aws' },
              { value: 'azure', label: 'azure' },
              { value: 'gcp', label: 'gcp' },
            ]} onChange={(value) => setScenarioForm({ ...scenarioForm, provider: value })} />
          </div>
          <div>
            <label className="label" htmlFor="scenario-service">Service</label>
            <input id="scenario-service" className="input" required placeholder="s3" value={scenarioForm.service} onChange={(event) => setScenarioForm({ ...scenarioForm, service: event.target.value })} />
          </div>
          <div>
            <label className="label" htmlFor="scenario-path">Path pattern</label>
            <input id="scenario-path" className="input" placeholder="/bucket/* (optional)" value={scenarioForm.path_pattern} onChange={(event) => setScenarioForm({ ...scenarioForm, path_pattern: event.target.value })} />
          </div>
          <div>
            <label className="label" htmlFor="scenario-namespace">Namespace</label>
            <input id="scenario-namespace" className="input" placeholder="global" value={scenarioForm.namespace} onChange={(event) => setScenarioForm({ ...scenarioForm, namespace: event.target.value })} />
          </div>
          <label className="flex items-center gap-2 self-end pb-2 text-sm text-stone-700 dark:text-stone-300">
            <input type="checkbox" checked={scenarioForm.repeat} onChange={(event) => setScenarioForm({ ...scenarioForm, repeat: event.target.checked })} />
            Repeat after final phase
          </label>
        </div>
        <div className="mt-3">
          <label className="label" htmlFor="scenario-steps">Ordered steps (JSON)</label>
          <textarea id="scenario-steps" className="input mt-1 min-h-48 font-mono text-xs" required spellCheck="false" value={scenarioForm.steps} onChange={(event) => setScenarioForm({ ...scenarioForm, steps: event.target.value })} />
        </div>
        <div className="mt-4 flex justify-end">
          <button type="submit" className="btn-primary"><PlusIcon className="h-4 w-4" />Add scenario</button>
        </div>
      </form>

      <div className="card overflow-x-auto">
        <table className="w-full min-w-max">
          <thead className="border-b border-stone-100 dark:border-stone-800/60">
            <tr>
              <th className="th">Scenario</th><th className="th">Scope</th><th className="th">Progress</th><th className="th">Enabled</th><th className="th"><span className="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">
            {scenarios.length === 0 && <tr><td colSpan="5" className="px-4 py-10 text-center text-sm text-stone-500">No stateful scenarios configured.</td></tr>}
            {scenarios.map((scenario) => (
              <tr key={scenario.id} className={scenario.enabled ? '' : 'opacity-50'}>
                <td className="td"><p className="font-medium text-stone-800 dark:text-stone-200">{scenario.name}</p><p className="text-xs text-stone-400">{scenario.steps.length} phases{scenario.repeat ? ' · repeats' : ''}</p></td>
                <td className="td font-mono text-xs text-stone-600 dark:text-stone-400">{describeRule(scenario)}</td>
                <td className="td text-xs text-stone-600 dark:text-stone-400">{scenario.state.completed ? 'Completed · healed' : `${scenario.state.transition || 'phase'} · call ${scenario.state.step_call + 1}`}<span className="ml-1 text-stone-400">({scenario.state.total_calls} total)</span></td>
                <td className="td"><button type="button" onClick={() => toggleScenario(scenario)} className={`relative inline-flex h-5 w-9 items-center rounded-full transition-colors ${scenario.enabled ? 'bg-emerald-500' : 'bg-stone-300 dark:bg-stone-700'}`} title={scenario.enabled ? 'Disable scenario' : 'Enable scenario'}><span className="inline-block h-3.5 w-3.5 rounded-full bg-white transition-transform" style={{ transform: scenario.enabled ? 'translateX(18px)' : 'translateX(4px)' }} /></button></td>
                <td className="td"><div className="flex justify-end gap-2"><button type="button" className="btn-secondary px-2 py-1 text-xs" onClick={() => resetScenario(scenario)}><RefreshIcon className="h-3.5 w-3.5" />Reset</button><button type="button" className="text-stone-400 hover:text-red-600" onClick={() => deleteScenario(scenario)} title="Delete scenario"><TrashIcon className="h-4 w-4" /></button></div></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {/* --- deterministic clock --- */}
      <div className="card p-5">
        <div className="flex items-center gap-2">
          <GaugeIcon className="h-4 w-4 text-stone-400" />
          <h3 className="font-medium text-stone-900 dark:text-stone-100">Deterministic clock</h3>
        </div>
        <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
          Freezes or scales every state timestamp (created_at, …). Current clock:{' '}
          <span className="font-mono text-xs">{clock ? clock.time : '…'}</span>
        </p>
        <div className="mt-4 flex flex-wrap items-end gap-3">
          <div>
            <label className="label" htmlFor="freeze-at">Freeze at</label>
            <input
              id="freeze-at"
              type="datetime-local"
              className="input w-56"
              value={freezeAt}
              onChange={(e) => setFreezeAt(e.target.value)}
            />
          </div>
          <button type="button" className="btn-secondary" onClick={() => freezeClock(freezeAt)}>
            {freezeAt ? 'Freeze at selected time' : 'Freeze now'}
          </button>
          <form onSubmit={scaleClock} className="flex items-end gap-2">
            <div>
              <label className="label" htmlFor="clock-rate">Rate</label>
              <input
                id="clock-rate"
                type="number"
                step="any"
                min="0"
                placeholder="e.g. 10"
                className="input w-28"
                value={rate}
                onChange={(e) => setRate(e.target.value)}
              />
            </div>
            <button type="submit" className="btn-secondary" disabled={rate === ''}>
              Scale
            </button>
          </form>
          <button type="button" className="btn-danger" onClick={resetClock} disabled={!clockActive}>
            Reset to real time
          </button>
        </div>
      </div>

      {/* --- add rule --- */}
      <form onSubmit={addRule} className="card p-5">
        <h3 className="font-medium text-stone-900 dark:text-stone-100">Add fault-injection rule</h3>
        <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
          Empty matchers are wildcards. The most specific matching rule wins (namespace → service →
          path → provider). Namespace matches the X-Nimbus-Namespace header; empty means global.
        </p>
        <div className="mt-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <div>
            <label className="label" htmlFor="rule-ns">Namespace</label>
            <input
              id="rule-ns"
              className="input"
              placeholder="global"
              value={form.namespace}
              onChange={(e) => setForm({ ...form, namespace: e.target.value })}
            />
          </div>
          <div>
            <label className="label" htmlFor="rule-provider">Provider</label>
            <Dropdown
              id="rule-provider"
              value={form.provider}
              options={[
                { value: '', label: 'any' },
                { value: 'aws', label: 'aws' },
                { value: 'azure', label: 'azure' },
                { value: 'gcp', label: 'gcp' },
              ]}
              onChange={(value) => setForm({ ...form, provider: value })}
            />
          </div>
          <div>
            <label className="label" htmlFor="rule-service">Service</label>
            <input
              id="rule-service"
              className="input"
              placeholder="e.g. s3"
              value={form.service}
              onChange={(e) => setForm({ ...form, service: e.target.value })}
            />
          </div>
          <div>
            <label className="label" htmlFor="rule-path">Path pattern</label>
            <input
              id="rule-path"
              className="input"
              placeholder="/bucket/*"
              value={form.path_pattern}
              onChange={(e) => setForm({ ...form, path_pattern: e.target.value })}
            />
          </div>
          <div>
            <label className="label" htmlFor="rule-latency">Latency (ms)</label>
            <input
              id="rule-latency"
              type="number"
              min="0"
              className="input"
              placeholder="0"
              value={form.latency_ms}
              onChange={(e) => setForm({ ...form, latency_ms: e.target.value })}
            />
          </div>
          <div>
            <label className="label" htmlFor="rule-rate">Error rate (0–1)</label>
            <input
              id="rule-rate"
              type="number"
              min="0"
              max="1"
              step="any"
              className="input"
              placeholder="0"
              value={form.error_rate}
              onChange={(e) => setForm({ ...form, error_rate: e.target.value })}
            />
          </div>
          <div>
            <label className="label" htmlFor="rule-status">Error status</label>
            <input
              id="rule-status"
              type="number"
              min="100"
              max="599"
              className="input"
              placeholder="503"
              value={form.error_status}
              onChange={(e) => setForm({ ...form, error_status: e.target.value })}
            />
          </div>
          <div>
            <label className="label" htmlFor="rule-body">Error body</label>
            <input
              id="rule-body"
              className="input"
              placeholder='{"error":"chaos injected"}'
              value={form.error_body}
              onChange={(e) => setForm({ ...form, error_body: e.target.value })}
            />
          </div>
        </div>
        <div className="mt-4 flex justify-end">
          <button type="submit" className="btn-primary">
            <PlusIcon className="h-4 w-4" />
            Add rule
          </button>
        </div>
      </form>

      {/* --- rules table --- */}
      <div className="card overflow-x-auto">
        <table className="w-full min-w-max">
          <thead className="border-b border-stone-100 dark:border-stone-800/60">
            <tr>
              <th className="th">Scope</th>
              <th className="th">Latency</th>
              <th className="th">Error</th>
              <th className="th">Enabled</th>
              <th className="th">Created</th>
              <th className="th"><span className="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">
            {rules.length === 0 && (
              <tr>
                <td colSpan="6" className="px-4 py-12 text-center text-sm text-stone-500 dark:text-stone-400">
                  No chaos rules. Provider calls pass through untouched until you add one.
                </td>
              </tr>
            )}
            {rules.map((r) => (
              <tr key={r.id} className={r.enabled ? '' : 'opacity-50'}>
                <td className="td font-mono text-xs text-stone-700 dark:text-stone-300">
                  {describeRule(r)}
                </td>
                <td className="td text-sm text-stone-600 dark:text-stone-400">
                  {r.latency_ms ? `${r.latency_ms} ms` : '—'}
                </td>
                <td className="td text-sm text-stone-600 dark:text-stone-400">
                  {r.error_rate
                    ? `${Math.round(r.error_rate * 100)}% → ${r.error_status || 503}`
                    : '—'}
                </td>
                <td className="td">
                  <button
                    type="button"
                    onClick={() => toggleRule(r)}
                    className={`relative inline-flex h-5 w-9 items-center rounded-full transition-colors ${
                      r.enabled ? 'bg-emerald-500' : 'bg-stone-300 dark:bg-stone-700'
                    }`}
                    title={r.enabled ? 'Disable rule' : 'Enable rule'}
                  >
                    <span
                      className="inline-block h-3.5 w-3.5 rounded-full bg-white transition-transform"
                      style={{ transform: r.enabled ? 'translateX(18px)' : 'translateX(4px)' }}
                    />
                  </button>
                </td>
                <td className="td text-xs text-stone-400">
                  {r.created_at ? new Date(r.created_at).toLocaleString() : ''}
                </td>
                <td className="td text-right">
                  <button
                    type="button"
                    onClick={() => deleteRule(r)}
                    className="text-stone-400 transition-colors hover:text-red-600 dark:hover:text-red-400"
                    title="Delete rule"
                  >
                    <TrashIcon className="h-4 w-4" />
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}
