import { useEffect, useMemo, useRef, useState } from 'react'
import { api, asArray, prettyJSON, PROVIDER_DOT } from '../../api.js'
import { useLocalStorage } from '../../hooks.js'
import { useDashboard } from './DashboardLayout.jsx'
import { ChevronRightIcon, TrashIcon } from '../../icons.jsx'

const METHOD_STYLES = {
  GET: 'bg-blue-100 text-blue-700 dark:bg-blue-900/40 dark:text-blue-300',
  POST: 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400',
  PUT: 'bg-amber-100 text-amber-800 dark:bg-amber-950/40 dark:text-amber-300',
  PATCH: 'bg-amber-100 text-amber-800 dark:bg-amber-950/40 dark:text-amber-300',
  DELETE: 'bg-red-500/15 text-red-600 dark:text-red-400',
}

function statusClass(status) {
  const s = Number(status)
  if (s >= 500) return 'text-red-600 dark:text-red-400'
  if (s >= 400) return 'text-amber-700 dark:text-amber-400'
  if (s >= 200) return 'text-emerald-600 dark:text-emerald-400'
  return 'text-stone-500'
}

function normalize(entry) {
  return {
    id: entry.id ?? `${entry.ts}-${entry.method}-${entry.path}-${Math.random().toString(36).slice(2)}`,
    ts: entry.ts || entry.timestamp || '',
    provider: entry.provider || '',
    service: entry.service || '',
    method: (entry.method || 'GET').toUpperCase(),
    path: entry.path || '',
    status: entry.status ?? 0,
    latency: entry.latency_ms ?? entry.latency ?? 0,
    principal: entry.principal || '',
    requestBody: entry.request_body ?? entry.requestBody ?? '',
    responseBody: entry.response_body ?? entry.responseBody ?? '',
  }
}

export default function Requests() {
  const { provider } = useDashboard()
  const [entries, setEntries] = useState([])
  const [expanded, setExpanded] = useState(null)
  const [error, setError] = useState('')
  const [live, setLive] = useState(false)
  const [confirmClear, setConfirmClear] = useState(false)
  const [refreshMs] = useLocalStorage('nimbus-refresh-ms', 2000)
  const seenRef = useRef(new Set())

  const merge = (incoming) => {
    const items = incoming.map(normalize).filter((e) => !seenRef.current.has(e.id))
    if (items.length === 0) return
    for (const e of items) seenRef.current.add(e.id)
    setEntries((prev) => [...items.reverse(), ...prev].slice(0, 500))
  }

  // SSE live tail with automatic fallback to polling.
  useEffect(() => {
    let es
    let pollId
    let stopped = false

    const startPolling = () => {
      if (stopped || pollId) return
      setLive(false)
      const poll = () => {
        const params = new URLSearchParams({ limit: '100' })
        if (provider !== 'all') params.set('provider', provider)
        api(`/api/v1/requests?${params}`)
          .then((data) => {
            merge(asArray(data))
            setError('')
          })
          .catch((e) => setError(e.message))
      }
      poll()
      pollId = setInterval(poll, Math.max(1000, Number(refreshMs) || 2000))
    }

    try {
      es = new EventSource('/api/v1/requests/stream')
      es.onopen = () => setLive(true)
      es.onmessage = (ev) => {
        try {
          const data = JSON.parse(ev.data)
          merge(Array.isArray(data) ? data : [data])
          setError('')
        } catch {
          /* ignore malformed event */
        }
      }
      es.onerror = () => {
        es.close()
        startPolling()
      }
    } catch {
      startPolling()
    }

    return () => {
      stopped = true
      es?.close()
      clearInterval(pollId)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [provider, refreshMs])

  const visible = useMemo(
    () => (provider === 'all' ? entries : entries.filter((e) => e.provider === provider)),
    [entries, provider]
  )

  const clearLog = async () => {
    try {
      await api('/api/v1/requests', { method: 'DELETE' })
      seenRef.current = new Set()
      setEntries([])
      setConfirmClear(false)
    } catch (e) {
      setError(e.message)
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <span
          className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${
            live
              ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400'
              : 'border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-400'
          }`}
        >
          <span className={`h-1.5 w-1.5 rounded-full ${live ? 'bg-emerald-500' : 'bg-amber-500'}`} />
          {live ? 'Live (SSE)' : `Polling every ${Math.max(1, Number(refreshMs) / 1000)}s`}
        </span>
        <p className="text-sm text-stone-500 dark:text-stone-400">
          {visible.length} request{visible.length === 1 ? '' : 's'}
          {provider !== 'all' ? ` for ${provider.toUpperCase()}` : ''}
        </p>
        <button type="button" className="btn-danger ml-auto" onClick={() => setConfirmClear(true)}>
          <TrashIcon className="h-4 w-4" />
          Clear log
        </button>
      </div>

      {error && (
        <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          {error}
        </div>
      )}

      <div className="card divide-y divide-stone-100 dark:divide-stone-800/60">
        {visible.length === 0 && (
          <p className="px-4 py-12 text-center text-sm text-stone-500 dark:text-stone-400">
            No provider requests recorded yet. Any call to /aws, /azure or /gcp appears here in real time.
          </p>
        )}
        {visible.map((e) => {
          const open = expanded === e.id
          return (
            <div key={e.id}>
              <button
                type="button"
                onClick={() => setExpanded(open ? null : e.id)}
                className="flex w-full items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-stone-50 dark:hover:bg-stone-800/40"
              >
                <ChevronRightIcon className={`h-3.5 w-3.5 shrink-0 text-stone-400 transition-transform ${open ? 'rotate-90' : ''}`} />
                <span
                  className={`w-16 shrink-0 rounded px-1.5 py-0.5 text-center text-xs font-semibold ${
                    METHOD_STYLES[e.method] || 'bg-stone-200 text-stone-600 dark:bg-stone-700 dark:text-stone-300'
                  }`}
                >
                  {e.method}
                </span>
                <span className={`h-2 w-2 shrink-0 rounded-full ${PROVIDER_DOT[e.provider] || 'bg-stone-400'}`} title={e.provider} />
                <span className="min-w-0 flex-1 truncate font-mono text-xs text-stone-700 dark:text-stone-300">{e.path}</span>
                <span className="hidden shrink-0 text-xs text-stone-400 sm:inline">{e.service}</span>
                <span className={`w-12 shrink-0 text-right text-xs font-semibold ${statusClass(e.status)}`}>{e.status}</span>
                <span className="w-16 shrink-0 text-right text-xs text-stone-500 dark:text-stone-400">{e.latency} ms</span>
                <span className="hidden w-20 shrink-0 text-right text-xs text-stone-400 md:inline">
                  {e.ts ? new Date(e.ts).toLocaleTimeString() : ''}
                </span>
              </button>
              {open && (
                <div className="grid gap-3 bg-stone-50 px-6 py-4 dark:bg-stone-900/60 md:grid-cols-2">
                  <div>
                    <p className="label">Request body</p>
                    <pre className="scroll-slim max-h-64 overflow-auto rounded-lg border border-stone-200 bg-white p-3 font-mono text-xs leading-5 dark:border-stone-800 dark:bg-stone-950">
                      {e.requestBody ? prettyJSON(e.requestBody) : '(empty)'}
                    </pre>
                  </div>
                  <div>
                    <p className="label">Response body</p>
                    <pre className="scroll-slim max-h-64 overflow-auto rounded-lg border border-stone-200 bg-white p-3 font-mono text-xs leading-5 dark:border-stone-800 dark:bg-stone-950">
                      {e.responseBody ? prettyJSON(e.responseBody) : '(empty)'}
                    </pre>
                  </div>
                  {e.principal && (
                    <p className="text-xs text-stone-500 dark:text-stone-400 md:col-span-2">
                      Principal: <span className="font-mono">{e.principal}</span>
                    </p>
                  )}
                </div>
              )}
            </div>
          )
        })}
      </div>

      {confirmClear && (
        <>
          <div className="fixed inset-0 z-50 bg-stone-950/50" onClick={() => setConfirmClear(false)} aria-hidden="true" />
          <div className="fixed left-1/2 top-1/2 z-50 w-full max-w-md -translate-x-1/2 -translate-y-1/2 rounded-xl border border-stone-200 bg-white p-6 shadow-xl dark:border-stone-700 dark:bg-stone-900">
            <h3 className="text-lg font-semibold text-stone-900 dark:text-stone-100">Clear request log?</h3>
            <p className="mt-2 text-sm text-stone-600 dark:text-stone-400">
              All recorded request/response pairs in the inspector are deleted. The audit log is not affected.
            </p>
            <div className="mt-5 flex justify-end gap-2">
              <button type="button" className="btn-secondary" onClick={() => setConfirmClear(false)}>
                Cancel
              </button>
              <button type="button" className="btn-danger" onClick={clearLog}>
                Clear log
              </button>
            </div>
          </div>
        </>
      )}
    </div>
  )
}
