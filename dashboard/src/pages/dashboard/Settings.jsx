import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api } from '../../api.js'
import Dropdown from '../../components/Dropdown.jsx'
import LanguageSwitcher from '../../components/LanguageSwitcher.jsx'
import { useLocalStorage, useTheme } from '../../hooks.js'
import { DownloadIcon, MoonIcon, SunIcon, TrashIcon } from '../../icons.jsx'
import AccountAndTokens from './Tokens.jsx'
import Identity from './Identity.jsx'
import License from './License.jsx'

const INTERVALS = [
  1000,
  2000,
  5000,
  10000,
]

function ProductTelemetry() {
  const { t } = useTranslation()
  const [status, setStatus] = useState(null)
  const [loadError, setLoadError] = useState('')

  useEffect(() => {
    let active = true
    api('/api/v1/telemetry')
      .then((value) => { if (active) setStatus(value) })
      .catch((error) => { if (active) setLoadError(error.message) })
    return () => { active = false }
  }, [])

  return (
    <div className="card p-5">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h3 className="font-medium text-stone-900 dark:text-stone-100">{t('settings.productTelemetry')}</h3>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">{t('settings.productTelemetryHelp')}</p>
        </div>
        {status && (
          <span className={`rounded-full px-2.5 py-1 text-xs font-medium ${status.enabled ? 'bg-emerald-500/10 text-emerald-600 dark:text-emerald-400' : 'bg-stone-100 text-stone-600 dark:bg-stone-800 dark:text-stone-300'}`}>
            {status.enabled ? t('settings.enabled') : t('settings.disabled')}
          </span>
        )}
      </div>

      {loadError && <p className="mt-4 text-sm text-red-600 dark:text-red-300">{loadError}</p>}
      {!status && !loadError && <p className="mt-4 text-sm text-stone-400">{t('common.loading')}</p>}
      {status && (
        <div className="mt-4 space-y-4 text-sm">
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-stone-600 dark:text-stone-300">
            <dt className="font-medium">{t('settings.destination')}</dt>
            <dd className="break-all font-mono text-xs">{status.destination || t('settings.noDestination')}</dd>
            <dt className="font-medium">{t('settings.interval')}</dt>
            <dd>{status.interval}</dd>
            <dt className="font-medium">{t('settings.lastDelivery')}</dt>
            <dd>{status.last_sent_at || t('settings.never')}</dd>
          </dl>
          <div>
            <p className="font-medium text-stone-700 dark:text-stone-200">{t('settings.dataPolicy')}</p>
            <ul className="mt-1 list-disc space-y-1 pl-5 text-xs text-stone-500 dark:text-stone-400">
              {(status.data_policy || []).map((entry) => <li key={entry}>{entry}</li>)}
            </ul>
          </div>
          <details>
            <summary className="cursor-pointer font-medium text-stone-700 dark:text-stone-200">{t('settings.payloadPreview')}</summary>
            <pre className="mt-2 max-h-72 overflow-auto rounded-lg bg-stone-50 p-3 text-xs text-stone-600 dark:bg-stone-950 dark:text-stone-300">{JSON.stringify(status.current_preview, null, 2)}</pre>
          </details>
          <p className="text-xs text-stone-400">{t('settings.telemetryEnvironmentOnly')}</p>
        </div>
      )}
    </div>
  )
}

export default function Settings() {
  const { t } = useTranslation()
  const { theme, toggle } = useTheme()
  const [refreshMs, setRefreshMs] = useLocalStorage('nimbus-refresh-ms', 2000)
  const [message, setMessage] = useState('')
  const [error, setError] = useState('')
  const [confirmClear, setConfirmClear] = useState(false)

  const flash = (msg) => {
    setMessage(msg)
    setTimeout(() => setMessage(''), 2000)
  }

  const changeInterval = (value) => {
    setRefreshMs(value)
    flash(t('settings.refreshSaved'))
    api('/api/v1/settings', { method: 'PUT', body: { refresh_interval_ms: value } }).catch(() => {})
  }

  const clearRequests = async () => {
    try {
      await api('/api/v1/requests', { method: 'DELETE' })
      setConfirmClear(false)
      flash(t('settings.logCleared'))
    } catch (e) {
      setError(e.message)
    }
  }

  const exportAudit = async () => {
    setError('')
    try {
      const data = await api('/api/v1/audit?limit=1000')
      const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' })
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = `nimbus-audit-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.json`
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
      flash(t('settings.auditExported'))
    } catch (e) {
      setError(e.message)
    }
  }

  return (
    <div className="max-w-2xl space-y-5">
      {message && (
        <div className="rounded-lg border border-emerald-300 bg-emerald-50 px-4 py-2 text-sm text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300">{message}</div>
      )}
      {error && (
        <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          {error}
        </div>
      )}

      <div className="card divide-y divide-stone-100 dark:divide-stone-800">
        <div className="flex items-center justify-between gap-4 p-5">
          <div>
            <h3 className="font-medium text-stone-900 dark:text-stone-100">{t('settings.appearance')}</h3>
            <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
              {t('settings.currentMode', { mode: t(`settings.mode.${theme}`) })}
            </p>
            <p className="mt-0.5 text-xs text-stone-400 dark:text-stone-500">{t('settings.languageHelp')}</p>
          </div>
          <div className="flex shrink-0 items-center gap-2">
            <LanguageSwitcher compact />
            <button type="button" className="btn-secondary shrink-0" onClick={toggle}>
              {theme === 'dark' ? <SunIcon className="h-4 w-4" /> : <MoonIcon className="h-4 w-4" />}
              {theme === 'dark' ? t('settings.lightMode') : t('settings.darkMode')}
            </button>
          </div>
        </div>

        <div className="flex items-center justify-between gap-4 p-5">
          <div>
            <h3 className="font-medium text-stone-900 dark:text-stone-100">{t('settings.refreshInterval')}</h3>
            <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
              {t('settings.refreshHelp')}
            </p>
          </div>
          <Dropdown
            className="w-40 shrink-0"
            value={refreshMs}
            options={INTERVALS.map((interval) => ({ value: interval, label: `${interval / 1000} s` }))}
            onChange={(value) => changeInterval(Number(value))}
          />
        </div>

        <div className="flex items-center justify-between gap-4 p-5">
          <div>
            <h3 className="font-medium text-stone-900 dark:text-stone-100">{t('settings.requestLog')}</h3>
            <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
              {t('settings.requestHelp')}
            </p>
          </div>
          <button type="button" className="btn-danger shrink-0" onClick={() => setConfirmClear(true)}>
            <TrashIcon className="h-4 w-4" />
            {t('settings.clearLog')}
          </button>
        </div>

        <div className="flex items-center justify-between gap-4 p-5">
          <div>
            <h3 className="font-medium text-stone-900 dark:text-stone-100">{t('settings.auditLog')}</h3>
            <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
              {t('settings.auditHelp')}
            </p>
          </div>
          <button type="button" className="btn-secondary shrink-0" onClick={exportAudit}>
            <DownloadIcon className="h-4 w-4" />
            {t('settings.export')}
          </button>
        </div>
      </div>

      <License />

      <ProductTelemetry />

      <Identity />

      {/* Account + API tokens (Phase 2 auth; degrades to a note when off) */}
      <AccountAndTokens />

      {confirmClear && (
        <>
          <div className="fixed inset-0 z-50 bg-stone-950/50" onClick={() => setConfirmClear(false)} aria-hidden="true" />
          <div className="fixed left-1/2 top-1/2 z-50 w-full max-w-md -translate-x-1/2 -translate-y-1/2 rounded-xl border border-stone-200 bg-white p-6 shadow-xl dark:border-stone-700 dark:bg-stone-900">
            <h3 className="text-lg font-semibold text-stone-900 dark:text-stone-100">{t('settings.clearQuestion')}</h3>
            <p className="mt-2 text-sm text-stone-600 dark:text-stone-400">
              {t('settings.clearWarning')}
            </p>
            <div className="mt-5 flex justify-end gap-2">
              <button type="button" className="btn-secondary" onClick={() => setConfirmClear(false)}>
                {t('common.cancel')}
              </button>
              <button type="button" className="btn-danger" onClick={clearRequests}>
                {t('settings.clearLog')}
              </button>
            </div>
          </div>
        </>
      )}
    </div>
  )
}
