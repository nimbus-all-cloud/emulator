import { useCallback, useEffect, useMemo, useState } from 'react'
import { CloudIcon } from '../icons.jsx'
import {
  buildTrendPoints,
  CONFORMANCE_CURRENT_PATH,
  CONFORMANCE_HISTORY_PATH,
  fetchPublicJSON,
  formatScoreTimestamp,
  normalizeCurrent,
  normalizeHistory,
} from '../conformance.js'

function PortalHeader() {
  return (
    <header className="border-b border-stone-200 bg-white/80 dark:border-stone-800 dark:bg-[#10131a]/80">
      <div className="mx-auto flex max-w-6xl items-center gap-3 px-5 py-5 sm:px-8">
        <CloudIcon className="h-8 w-8 text-amber-700 dark:text-amber-500" />
        <div>
          <p className="font-semibold tracking-tight text-stone-950 dark:text-stone-50">Nimbus</p>
          <p className="text-xs text-stone-500 dark:text-stone-400">Public conformance</p>
        </div>
      </div>
    </header>
  )
}

function Trend({ items }) {
  const points = useMemo(() => buildTrendPoints(items), [items])
  const polyline = points.map((point) => `${point.x},${point.y}`).join(' ')
  return (
    <section className="card p-5 sm:p-6" aria-labelledby="conformance-trend-title">
      <div className="mb-5">
        <h2 id="conformance-trend-title" className="text-base font-semibold text-stone-900 dark:text-stone-100">Historical trend</h2>
        <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">Each point is one retained conformance report.</p>
      </div>
      <svg className="h-56 w-full" viewBox="0 0 720 220" role="img" aria-labelledby="trend-title trend-description">
        <title id="trend-title">Conformance scores over time</title>
        <desc id="trend-description">Scores range from zero to one hundred percent. Exact values and timestamps are in the table below.</desc>
        {[0, 50, 100].map((score) => {
          const y = 20 + (100 - score) * 1.8
          return (
            <g key={score}>
              <line x1="20" x2="700" y1={y} y2={y} className="stroke-stone-200 dark:stroke-stone-700" strokeDasharray="4 6" />
              <text x="0" y={y + 4} className="fill-stone-500 text-[10px] dark:fill-stone-400">{score}</text>
            </g>
          )
        })}
        {points.length > 1 && <polyline points={polyline} fill="none" className="stroke-cyan-600 dark:stroke-cyan-400" strokeWidth="3" strokeLinecap="round" strokeLinejoin="round" />}
        {points.map((point) => (
          <circle key={point.id} cx={point.x} cy={point.y} r="5" className="fill-white stroke-cyan-600 dark:fill-[#191b23] dark:stroke-cyan-400" strokeWidth="3">
            <title>{`${point.score.toFixed(1)}%`}</title>
          </circle>
        ))}
      </svg>
    </section>
  )
}

function HistoryTable({ items }) {
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[720px] border-collapse">
        <caption className="sr-only">Retained Nimbus conformance scores, newest first</caption>
        <thead className="border-b border-stone-200 dark:border-stone-800">
          <tr>
            <th scope="col" className="th">Generated</th>
            <th scope="col" className="th">Score</th>
            <th scope="col" className="th">Passed</th>
            <th scope="col" className="th">Failed</th>
            <th scope="col" className="th">Skipped</th>
            <th scope="col" className="th">Operations</th>
            <th scope="col" className="th">Services</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-stone-100 dark:divide-stone-800">
          {items.map((item) => (
            <tr key={item.id}>
              <td className="td whitespace-nowrap text-stone-700 dark:text-stone-300">{formatScoreTimestamp(item.generated_at)}</td>
              <td className="td font-semibold text-stone-900 dark:text-stone-100">{item.score.toFixed(1)}%</td>
              <td className="td text-emerald-700 dark:text-emerald-400">{item.passed}</td>
              <td className="td text-red-700 dark:text-red-400">{item.failed}</td>
              <td className="td text-stone-500 dark:text-stone-400">{item.skipped}</td>
              <td className="td">{item.operations}</td>
              <td className="td">{item.services}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export default function Conformance() {
  const [state, setState] = useState('loading')
  const [current, setCurrent] = useState(null)
  const [history, setHistory] = useState({ items: [], nextCursor: null })
  const [message, setMessage] = useState('')
  const [loadingMore, setLoadingMore] = useState(false)
  const [historyError, setHistoryError] = useState('')

  const load = useCallback(async () => {
    setState('loading')
    setMessage('')
    setHistoryError('')
    try {
      const [currentPayload, historyPayload] = await Promise.all([
        fetchPublicJSON(CONFORMANCE_CURRENT_PATH),
        fetchPublicJSON(`${CONFORMANCE_HISTORY_PATH}?limit=25`),
      ])
      const nextCurrent = normalizeCurrent(currentPayload)
      const nextHistory = normalizeHistory(historyPayload)
      if (!nextCurrent || !nextHistory) throw new Error('The public score response has an invalid format.')
      setCurrent(nextCurrent)
      setHistory(nextHistory)
      setState('ready')
    } catch (error) {
      if (error.status === 404) {
        setState('disabled')
        setCurrent(null)
        setHistory({ items: [], nextCursor: null })
      } else {
        setState('error')
        setMessage(error.message || 'The public conformance scores could not be loaded.')
      }
    }
  }, [])

  useEffect(() => { load() }, [load])

  const loadMore = async () => {
    if (!history.nextCursor) return
    setLoadingMore(true)
    setHistoryError('')
    try {
      const payload = await fetchPublicJSON(`${CONFORMANCE_HISTORY_PATH}?limit=25&cursor=${encodeURIComponent(history.nextCursor)}`)
      const next = normalizeHistory(payload)
      if (!next) throw new Error('The history response has an invalid format.')
      setHistory((previous) => ({
        items: [...previous.items, ...next.items.filter((item) => !previous.items.some((existing) => existing.id === item.id))],
        nextCursor: next.nextCursor,
      }))
    } catch (error) {
      setHistoryError(error.message || 'More history could not be loaded.')
    } finally {
      setLoadingMore(false)
    }
  }

  return (
    <div className="min-h-screen bg-stone-50 dark:bg-[#10131a]">
      <PortalHeader />
      <main className="mx-auto max-w-6xl px-5 py-10 sm:px-8 sm:py-14">
        <div className="max-w-3xl">
          <p className="text-xs font-semibold uppercase tracking-[0.2em] text-cyan-700 dark:text-cyan-400">API conformance</p>
          <h1 className="mt-3 text-3xl font-semibold tracking-tight text-stone-950 dark:text-stone-50 sm:text-4xl">A public record of Nimbus API behavior.</h1>
          <p className="mt-4 text-base leading-7 text-stone-600 dark:text-stone-400">Longitudinal aggregates from the nimbus-conformance v1 suite, with timestamps and operation counts.</p>
        </div>

        {state === 'loading' && (
          <div className="card mt-10 p-10 text-center" role="status">
            <p className="text-sm text-stone-500 dark:text-stone-400">Loading public conformance scores…</p>
          </div>
        )}
        {state === 'disabled' && (
          <div className="card mt-10 p-8" role="status">
            <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">Public conformance scores are unavailable</h2>
            <p className="mt-2 text-sm text-stone-500 dark:text-stone-400">This public portal is not enabled on the server.</p>
          </div>
        )}
        {state === 'error' && (
          <div className="card mt-10 border-red-200 p-8 dark:border-red-900" role="alert">
            <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">Scores could not be loaded</h2>
            <p className="mt-2 text-sm text-red-700 dark:text-red-300">{message}</p>
            <button type="button" className="btn-secondary mt-5" onClick={load}>Try again</button>
          </div>
        )}
        {state === 'ready' && current && (
          <>
            <section className="card-glow mt-10" aria-labelledby="latest-score-title">
              <div className="flex flex-col gap-8 sm:flex-row sm:items-end sm:justify-between">
                <div>
                  <h2 id="latest-score-title" className="text-sm font-medium text-stone-500 dark:text-stone-400">Latest score</h2>
                  {current.score ? (
                    <>
                      <p className="mt-2 text-6xl font-semibold tracking-tight text-stone-950 dark:text-stone-50">{current.score.score.toFixed(1)}<span className="text-3xl text-cyan-700 dark:text-cyan-400">%</span></p>
                      <p className="mt-3 text-sm text-stone-500 dark:text-stone-400">Generated {formatScoreTimestamp(current.score.generated_at)}</p>
                    </>
                  ) : (
                    <p className="mt-3 text-xl font-medium text-stone-700 dark:text-stone-300">No conformance reports have been published.</p>
                  )}
                </div>
                {current.score && (
                  <dl className="grid grid-cols-2 gap-5 text-sm sm:grid-cols-4">
                    {[['Passed', current.score.passed], ['Failed', current.score.failed], ['Skipped', current.score.skipped], ['Services', current.score.services]].map(([label, value]) => (
                      <div key={label}><dt className="text-stone-500 dark:text-stone-400">{label}</dt><dd className="mt-1 text-2xl font-semibold text-stone-900 dark:text-stone-100">{value}</dd></div>
                    ))}
                  </dl>
                )}
              </div>
            </section>

            <section className="card mt-6 p-5 sm:p-6" aria-labelledby="methodology-title">
              <h2 id="methodology-title" className="text-base font-semibold text-stone-900 dark:text-stone-100">Methodology</h2>
              <p className="mt-2 text-sm leading-6 text-stone-600 dark:text-stone-400">{current.methodology}</p>
              <p className="mt-2 text-sm leading-6 text-stone-500 dark:text-stone-400">Only aggregate counts and timestamps are published. Workspace details, operation reasons, inputs, logs, plan attributes, and module identities are excluded.</p>
            </section>

            {history.items.length > 0 ? (
              <>
                <div className="mt-6"><Trend items={history.items} /></div>
                <section className="card mt-6 overflow-hidden py-4" aria-labelledby="history-title">
                  <h2 id="history-title" className="px-5 pb-3 text-base font-semibold text-stone-900 dark:text-stone-100">Score history</h2>
                  <HistoryTable items={history.items} />
                  {history.nextCursor && <div className="px-5 pt-4"><button type="button" className="btn-secondary" onClick={loadMore} disabled={loadingMore}>{loadingMore ? 'Loading…' : 'Load more'}</button></div>}
                  {historyError && <p className="px-5 pt-3 text-sm text-red-700 dark:text-red-300" role="alert">{historyError}</p>}
                </section>
              </>
            ) : (
              <section className="card mt-6 p-8 text-center" aria-label="Empty score history">
                <h2 className="text-base font-semibold text-stone-900 dark:text-stone-100">No score history yet</h2>
                <p className="mt-2 text-sm text-stone-500 dark:text-stone-400">Published reports will appear here in reverse chronological order.</p>
              </section>
            )}
          </>
        )}
      </main>
    </div>
  )
}
