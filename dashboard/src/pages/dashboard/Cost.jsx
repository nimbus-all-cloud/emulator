import { useMemo, useState } from 'react'
import { api, asArray, asProviderMap, formatMoney, providerLabel } from '../../api.js'
import { usePolling, useCountUp } from '../../hooks.js'
import { useDashboard } from './DashboardLayout.jsx'
import Dropdown from '../../components/Dropdown.jsx'
import { DownloadIcon, PlusIcon, RefreshIcon, TrashIcon } from '../../icons.jsx'

const PROVIDER_COLORS = { aws: '#FF9900', azure: '#0078D4', gcp: '#4285F4' }

// Hand-rolled SVG donut chart (no chart library).
function Donut({ segments }) {
  const total = segments.reduce((s, x) => s + x.value, 0)
  const R = 70
  const C = 2 * Math.PI * R
  let offset = 0
  return (
    <svg viewBox="0 0 200 200" className="mx-auto h-48 w-48" role="img" aria-label="Cost per provider donut chart">
      <circle cx="100" cy="100" r={R} fill="none" className="stroke-stone-200 dark:stroke-stone-800" strokeWidth="26" />
      {total > 0 &&
        segments.map((s) => {
          const frac = s.value / total
          const dash = `${frac * C} ${C}`
          const rot = (offset / total) * 360 - 90
          offset += s.value
          return (
            <circle
              key={s.key}
              cx="100"
              cy="100"
              r={R}
              fill="none"
              stroke={s.color}
              strokeWidth="26"
              strokeDasharray={dash}
              transform={`rotate(${rot} 100 100)`}
              strokeLinecap="butt"
            />
          )
        })}
      <text x="100" y="94" textAnchor="middle" className="fill-stone-500 dark:fill-stone-400" fontSize="12">
        monthly
      </text>
      <text x="100" y="116" textAnchor="middle" className="fill-stone-900 dark:fill-stone-100" fontSize="20" fontWeight="700">
        {formatMoney(total)}
      </text>
    </svg>
  )
}

export default function Cost() {
  const { provider } = useDashboard()
  const [summary, setSummary] = useState(null)
  const [error, setError] = useState('')

  const load = () => {
    api('/api/v1/cost/summary')
      .then((data) => {
        setSummary(data)
        setError('')
      })
      .catch((e) => setError(e.message))
  }
  usePolling(load, 20000)

  const perProvider = useMemo(() => {
    const m = asProviderMap(summary, 'per_provider', 'perProvider')
    return ['aws', 'azure', 'gcp'].map((p) => ({
      key: p,
      label: providerLabel(p),
      value: Number(m[p]) || 0,
      color: PROVIDER_COLORS[p],
    }))
  }, [summary])

  const perService = useMemo(() => {
    const raw = summary?.per_service ?? summary?.perService ?? {}
    if (Array.isArray(raw)) {
      return raw
        .map((x) => ({ key: x.service || x.key || x.name, value: Number(x.total ?? x.value ?? x.monthly) || 0 }))
        .sort((a, b) => b.value - a.value)
    }
    return Object.entries(raw)
      .map(([k, v]) => ({ key: k, value: Number(v) || 0 }))
      .sort((a, b) => b.value - a.value)
  }, [summary])

  const perResource = useMemo(() => {
    const list = asArray(summary, 'per_resource', 'perResource')
    return list
      .map((r) => ({
        id: r.id || `${r.provider}/${r.service}/${r.type}/${r.name}`,
        provider: r.provider,
        name: r.name,
        service: r.service,
        type: r.type,
        cost: Number(r.cost_monthly ?? r.monthly ?? r.cost) || 0,
      }))
      .filter((r) => provider === 'all' || r.provider === provider)
      .sort((a, b) => b.cost - a.cost)
  }, [summary, provider])

  const total = Number(summary?.total_monthly ?? summary?.totalMonthly) || 0
  const animated = useCountUp(total)
  const maxService = Math.max(1, ...perService.map((s) => s.value))

  const [estForm, setEstForm] = useState({ provider: 'aws', bucket: '', key: '' })
  const [estFiles, setEstFiles] = useState([])
  const [estSources, setEstSources] = useState([])
  const [estimate, setEstimate] = useState(null)
  const [estBusy, setEstBusy] = useState(false)
  const [estError, setEstError] = useState('')

  const listStateFiles = () => {
    if (!estForm.bucket) return
    setEstBusy(true)
    setEstError('')
    setEstimate(null)
    api(`/api/v1/cost/state-files?provider=${encodeURIComponent(estForm.provider)}&bucket=${encodeURIComponent(estForm.bucket)}`)
      .then((data) => {
        setEstFiles(Array.isArray(data?.objects) ? data.objects : [])
        if (data?.objects?.[0]) setEstForm((f) => (f.key ? f : { ...f, key: data.objects[0].key }))
      })
      .catch((e) => setEstError(e.message))
      .finally(() => setEstBusy(false))
  }

  const addStateSource = () => {
    if (!estForm.bucket || !estForm.key) return
    const src = { provider: estForm.provider, bucket: estForm.bucket, key: estForm.key }
    if (!estSources.some((s) => s.provider === src.provider && s.bucket === src.bucket && s.key === src.key)) {
      setEstSources([...estSources, src])
    }
  }

  const removeStateSource = (index) => setEstSources(estSources.filter((_, i) => i !== index))

  const runEstimate = () => {
    if (estSources.length === 0) return
    setEstBusy(true)
    setEstError('')
    setEstimate(null)
    api('/api/v1/cost/estimate-state', { method: 'POST', body: { sources: estSources } })
      .then((data) => setEstimate(data))
      .catch((e) => setEstError(e.message))
      .finally(() => setEstBusy(false))
  }

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-3">
        <div className="card flex-1 px-6 py-5">
          <p className="label">Estimated monthly cost</p>
          <p className="text-4xl font-semibold tabular-nums tracking-tight text-stone-900 dark:text-stone-50">
            {formatMoney(animated)}
          </p>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
            Simplified static pricing model — see{' '}
            <a href="/docs/cost-prediction" className="font-medium text-amber-700 underline decoration-amber-300 underline-offset-2 dark:text-amber-400">
              cost prediction
            </a>{' '}
            for assumptions.
          </p>
        </div>
        <div className="flex gap-2">
          <a className="btn-secondary" href="/api/v1/cost/export?format=csv" download="nimbus-cost.csv">
            <DownloadIcon className="h-4 w-4" />
            CSV
          </a>
          <a className="btn-secondary" href="/api/v1/cost/export?format=json" download="nimbus-cost.json">
            <DownloadIcon className="h-4 w-4" />
            JSON
          </a>
          <button type="button" className="btn-secondary" onClick={load}>
            <RefreshIcon className="h-4 w-4" />
            Refresh
          </button>
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          {error}
        </div>
      )}

      <div className="grid gap-5 lg:grid-cols-2">
        <div className="card p-6">
          <h3 className="font-semibold text-stone-900 dark:text-stone-100">Per provider</h3>
          <div className="mt-4">
            <Donut segments={perProvider} />
          </div>
          <ul className="mt-4 space-y-1.5 text-sm">
            {perProvider.map((p) => (
              <li key={p.key} className="flex items-center gap-2.5">
                <span className="h-3 w-3 rounded-sm" style={{ backgroundColor: p.color }} />
                <span className="text-stone-600 dark:text-stone-300">{p.label}</span>
                <span className="ml-auto font-medium tabular-nums">{formatMoney(p.value)}</span>
              </li>
            ))}
          </ul>
        </div>

        <div className="card p-6">
          <h3 className="font-semibold text-stone-900 dark:text-stone-100">Per service</h3>
          {perService.length === 0 ? (
            <p className="mt-6 text-sm text-stone-500 dark:text-stone-400">
              No cost data yet — estimates appear once resources exist.
            </p>
          ) : (
            <ul className="mt-4 space-y-3">
              {perService.map((s) => (
                <li key={s.key}>
                  <div className="flex justify-between text-sm">
                    <span className="font-medium text-stone-700 dark:text-stone-300">{s.key}</span>
                    <span className="tabular-nums text-stone-500 dark:text-stone-400">{formatMoney(s.value)}</span>
                  </div>
                  <div className="mt-1 h-2.5 overflow-hidden rounded-full bg-stone-100 dark:bg-stone-800">
                    <div
                      className="h-full rounded-full bg-amber-600/80 dark:bg-amber-500/80"
                      style={{ width: `${Math.max(2, (s.value / maxService) * 100)}%` }}
                    />
                  </div>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>

      <div className="card overflow-x-auto">
        <table className="w-full min-w-[560px]">
          <thead className="border-b border-stone-200 dark:border-stone-800">
            <tr>
              <th className="th">Resource</th>
              <th className="th">Provider</th>
              <th className="th">Service</th>
              <th className="th">Type</th>
              <th className="th text-right">Monthly</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">
            {perResource.map((r) => (
              <tr key={r.id}>
                <td className="td font-medium text-stone-900 dark:text-stone-100">{r.name}</td>
                <td className="td text-stone-600 dark:text-stone-400">{providerLabel(r.provider)}</td>
                <td className="td text-stone-600 dark:text-stone-400">{r.service}</td>
                <td className="td text-stone-600 dark:text-stone-400">{r.type}</td>
                <td className="td text-right font-medium tabular-nums">{formatMoney(r.cost)}</td>
              </tr>
            ))}
            {perResource.length === 0 && (
              <tr>
                <td colSpan={5} className="px-4 py-10 text-center text-sm text-stone-500 dark:text-stone-400">
                  No priced resources yet. Estimates refresh automatically whenever a resource is created or deleted.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      <div className="card p-6">
        <h3 className="font-semibold text-stone-900 dark:text-stone-100">Estimate from Terraform state</h3>
        <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
          Price a Terraform state file you have uploaded to an emulated object store (AWS S3, GCP GCS, or Azure Blob),
          without importing it into Nimbus.
        </p>

        {estError && (
          <div className="mt-3 rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
            {estError}
          </div>
        )}

        <div className="mt-4 grid gap-3 md:grid-cols-[12rem_1fr_1fr_auto_auto]">
          <div>
            <span className="label">Provider</span>
            <Dropdown
              value={estForm.provider}
              options={[
                { value: 'aws', label: 'AWS' },
                { value: 'gcp', label: 'GCP' },
                { value: 'azure', label: 'Azure' },
              ]}
              onChange={(value) => setEstForm((f) => ({ ...f, provider: value }))}
            />
          </div>
          <div>
            <span className="label">Bucket</span>
            <input
              className="input"
              placeholder="tf-state"
              value={estForm.bucket}
              spellCheck={false}
              onChange={(e) => setEstForm({ ...estForm, bucket: e.target.value })}
            />
          </div>
          <div>
            <span className="label">State file</span>
            <input
              className="input font-mono"
              placeholder="env/prod/terraform.tfstate"
              list="est-state-files"
              spellCheck={false}
              value={estForm.key}
              onChange={(e) => setEstForm({ ...estForm, key: e.target.value })}
            />
            <datalist id="est-state-files">
              {estFiles.map((file) => <option key={file.key} value={file.key} />)}
            </datalist>
          </div>
          <div className="flex items-end">
            <button type="button" className="btn-secondary" disabled={estBusy || !estForm.bucket} onClick={listStateFiles}>
              <RefreshIcon className="h-4 w-4" />List files
            </button>
          </div>
          <div className="flex items-end">
            <button type="button" className="btn-secondary" disabled={!estForm.bucket || !estForm.key} onClick={addStateSource}>
              <PlusIcon className="h-4 w-4" />Add
            </button>
          </div>
        </div>
        {estFiles.length > 0 && !estForm.key && (
          <p className="mt-2 text-xs text-stone-500">Loaded {estFiles.length} object(s) — choose one or type a key.</p>
        )}

        {estSources.length > 0 && (
          <>
            <ul className="mt-4 space-y-1.5">
              {estSources.map((source, index) => (
                <li
                  key={`${source.provider}/${source.bucket}/${source.key}`}
                  className="flex items-center gap-2 rounded-md bg-stone-50 px-3 py-1.5 dark:bg-stone-900"
                >
                  <span className="rounded bg-stone-200 px-1.5 py-0.5 font-mono text-[10px] uppercase dark:bg-stone-800">
                    {source.provider}
                  </span>
                  <span className="min-w-0 truncate font-mono text-xs text-stone-600 dark:text-stone-300">
                    {source.bucket}/{source.key}
                  </span>
                  <button
                    type="button"
                    className="ml-auto rounded p-1 text-stone-400 hover:text-red-500 dark:hover:text-red-400"
                    onClick={() => removeStateSource(index)}
                    aria-label={`Remove ${source.key}`}
                  >
                    <TrashIcon className="h-4 w-4" />
                  </button>
                </li>
              ))}
            </ul>
            <button
              type="button"
              className="btn-secondary mt-3"
              disabled={estBusy}
              onClick={runEstimate}
            >
              <RefreshIcon className="h-4 w-4" />
              {estBusy ? 'Estimating…' : 'Estimate monthly cost'}
            </button>
          </>
        )}

        {estimate && (
          <div className="mt-5 border-t border-stone-200 pt-4 dark:border-stone-800">
            <div className="flex flex-wrap items-end gap-x-3 gap-y-1">
              <p className="text-sm text-stone-500 dark:text-stone-400">Estimated monthly cost</p>
              <p className="text-3xl font-semibold tabular-nums tracking-tight text-stone-900 dark:text-stone-50">
                {formatMoney(Number(estimate.breakdown?.total_monthly) || 0)}
              </p>
            </div>
            <ul className="mt-3 space-y-1">
              {(estimate.state_files || []).map((file) => (
                <li key={`${file.provider}/${file.bucket}/${file.key}`} className="text-xs text-stone-500 dark:text-stone-400">
                  <span className="rounded bg-stone-200 px-1.5 py-0.5 font-mono text-[10px] uppercase dark:bg-stone-800">
                    {file.provider}
                  </span>{' '}
                  <span className="font-mono">{file.bucket}/{file.key}</span> · {file.resources ?? 0} resource(s) ·{' '}
                  <span className="font-medium tabular-nums text-stone-700 dark:text-stone-200">
                    {formatMoney(Number(file.monthly) || 0)}
                  </span>
                  /mo
                </li>
              ))}
            </ul>
            {(estimate.state_files || []).some((file) => (file.skipped || []).length > 0) && (
              <ul className="mt-3 space-y-1 text-xs text-amber-700 dark:text-amber-400">
                {(estimate.state_files || []).flatMap((file) =>
                  (file.skipped || []).map((skipped) => (
                    <li key={`${file.provider}/${skipped.address}`}>
                      {file.provider}: {skipped.address} — {skipped.reason}
                    </li>
                  ))
                )}
              </ul>
            )}
            <div className="mt-4 overflow-x-auto">
              <table className="w-full min-w-[520px]">
                <thead className="border-b border-stone-200 dark:border-stone-800">
                  <tr>
                    <th className="th">Resource</th>
                    <th className="th">Provider</th>
                    <th className="th">Service</th>
                    <th className="th">Type</th>
                    <th className="th text-right">Monthly</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">
                  {(estimate.breakdown?.per_resource || []).map((resource) => (
                    <tr key={resource.id}>
                      <td className="td font-medium text-stone-900 dark:text-stone-100">{resource.name}</td>
                      <td className="td text-stone-600 dark:text-stone-400">{providerLabel(resource.provider)}</td>
                      <td className="td text-stone-600 dark:text-stone-400">{resource.service}</td>
                      <td className="td text-stone-600 dark:text-stone-400">{resource.type}</td>
                      <td className="td text-right font-medium tabular-nums">{formatMoney(Number(resource.monthly) || 0)}</td>
                    </tr>
                  ))}
                  {(estimate.breakdown?.per_resource || []).length === 0 && (
                    <tr>
                      <td colSpan={5} className="px-4 py-10 text-center text-sm text-stone-500 dark:text-stone-400">
                        No priced resources in the selected state files.
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </div>
        )}
      </div>
    </div>
  )
}
