import { useEffect, useMemo, useState } from 'react'
import { api } from '../../api.js'
import Dropdown from '../../components/Dropdown.jsx'
import { useDashboard } from './DashboardLayout.jsx'

const WINDOWS = [
  ['1h', 'Last hour'],
  ['24h', 'Last 24 hours'],
  ['168h', 'Last 7 days'],
  ['720h', 'Last 30 days'],
]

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

export default function Observability() {
  const { provider } = useDashboard()
  const [window, setWindow] = useState('24h')
  const [data, setData] = useState(null)
  const [error, setError] = useState('')

  useEffect(() => {
    let stopped = false
    const load = () => {
      const params = new URLSearchParams({ window })
      if (provider !== 'all') params.set('provider', provider)
      api(`/api/v1/analytics/requests?${params}`)
        .then((next) => {
          if (stopped) return
          setData(next)
          setError('')
        })
        .catch((reason) => !stopped && setError(reason.message))
    }
    load()
    const timer = setInterval(load, 5000)
    return () => {
      stopped = true
      clearInterval(timer)
    }
  }, [provider, window])

  const totals = data?.totals || {}
  const series = Array.isArray(data?.series) ? data.series : []
  const services = Array.isArray(data?.services) ? data.services : []
  const maximum = useMemo(() => Math.max(1, ...series.map((point) => Number(point.requests) || 0)), [series])

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-start gap-3">
        <div>
          <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">Request analytics</h2>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
            Workspace-local traffic, error, and latency trends from the durable request inspector.
          </p>
        </div>
        <div className="ml-auto flex items-center gap-2">
          <a className="btn-secondary" href="/metrics" target="_blank" rel="noreferrer">Prometheus metrics</a>
          <Dropdown
            className="w-36"
            value={window}
            options={WINDOWS.map(([value, label]) => ({ value, label }))}
            onChange={setWindow}
            ariaLabel="Analytics time window"
            align="right"
          />
        </div>
      </div>

      {error && (
        <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          {error}
        </div>
      )}

      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <SummaryCard label="Requests" value={number(totals.requests)} detail={`${number(totals.active_services)} active service series`} />
        <SummaryCard label="Errors" value={number(totals.errors)} detail={`${number(Number(totals.error_rate) * 100, 2)}% error rate`} />
        <SummaryCard label="Average latency" value={`${number(totals.average_latency_ms, 2)} ms`} detail={`Maximum ${number(totals.max_latency_ms)} ms`} />
        <SummaryCard label="P95 latency" value={`${number(totals.p95_latency_ms)} ms`} detail={data?.truncated ? 'Source rows capped at 100,000' : 'Complete selected window'} />
      </div>

      <section className="card p-4">
        <div className="mb-4 flex items-center justify-between">
          <h3 className="text-sm font-semibold text-stone-900 dark:text-stone-100">Traffic over time</h3>
          <span className="text-xs text-stone-500 dark:text-stone-400">Errors are shown in red</span>
        </div>
        <div className="flex h-44 items-end gap-px overflow-hidden" aria-label="Request volume chart">
          {series.map((point) => {
            const height = Math.max(point.requests ? 4 : 1, (Number(point.requests) / maximum) * 100)
            const errorHeight = point.requests ? (Number(point.errors) / Number(point.requests)) * 100 : 0
            return (
              <div
                key={point.bucket}
                className="group relative min-w-[3px] flex-1 overflow-hidden rounded-t bg-amber-300/80 dark:bg-amber-700/80"
                style={{ height: `${height}%` }}
                title={`${new Date(point.bucket).toLocaleString()}: ${point.requests} requests, ${point.errors} errors, ${number(point.average_latency_ms, 2)} ms avg`}
              >
                {errorHeight > 0 && <div className="absolute inset-x-0 bottom-0 bg-red-500" style={{ height: `${errorHeight}%` }} />}
              </div>
            )
          })}
          {series.length === 0 && <p className="m-auto text-sm text-stone-500 dark:text-stone-400">No request samples in this window.</p>}
        </div>
      </section>

      <section className="card overflow-hidden">
        <div className="border-b border-stone-200 px-4 py-3 dark:border-stone-800">
          <h3 className="text-sm font-semibold text-stone-900 dark:text-stone-100">Service breakdown</h3>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead className="bg-stone-50 text-xs uppercase tracking-wide text-stone-500 dark:bg-stone-900/60 dark:text-stone-400">
              <tr><th className="px-4 py-2.5">Service</th><th className="px-4 py-2.5">Requests</th><th className="px-4 py-2.5">Errors</th><th className="px-4 py-2.5">Average</th><th className="px-4 py-2.5">P95</th><th className="px-4 py-2.5">Max</th></tr>
            </thead>
            <tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">
              {services.map((service) => (
                <tr key={`${service.provider}/${service.service}`}>
                  <td className="px-4 py-2.5 font-mono text-xs"><span className="uppercase text-stone-500">{service.provider}</span> / {service.service}</td>
                  <td className="px-4 py-2.5">{number(service.requests)}</td>
                  <td className={`px-4 py-2.5 ${service.errors ? 'text-red-600 dark:text-red-400' : ''}`}>{number(service.errors)} ({number(Number(service.error_rate) * 100, 2)}%)</td>
                  <td className="px-4 py-2.5">{number(service.average_latency_ms, 2)} ms</td>
                  <td className="px-4 py-2.5">{number(service.p95_latency_ms)} ms</td>
                  <td className="px-4 py-2.5">{number(service.max_latency_ms)} ms</td>
                </tr>
              ))}
              {services.length === 0 && <tr><td className="px-4 py-10 text-center text-stone-500 dark:text-stone-400" colSpan="6">No provider requests recorded in this window.</td></tr>}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  )
}
