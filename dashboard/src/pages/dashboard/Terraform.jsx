import { useRef, useState } from 'react'
import { api, providerLabel } from '../../api.js'
import { DownloadIcon, UploadIcon, XIcon } from '../../icons.jsx'
import { normalizeTerraformImportResult, normalizeTerraformValidation } from '../../terraformImport.js'

const supportStyles = {
  supported: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300',
  unsupported: 'bg-amber-100 text-amber-800 dark:bg-amber-950/50 dark:text-amber-300',
  ignored: 'bg-stone-100 text-stone-600 dark:bg-stone-800 dark:text-stone-300',
}

function SupportBadge({ status }) {
  return (
    <span className={`shrink-0 rounded px-2 py-0.5 text-[11px] font-semibold uppercase ${supportStyles[status] || supportStyles.ignored}`}>
      {status || 'unknown'}
    </span>
  )
}

export default function Terraform() {
  const [dragging, setDragging] = useState(false)
  const [activity, setActivity] = useState('')
  const [error, setError] = useState('')
  const [validation, setValidation] = useState(null)
  const [result, setResult] = useState(null)
  const [fileName, setFileName] = useState('')
  const [pendingState, setPendingState] = useState('')
  const inputRef = useRef(null)

  const inspectState = async (file) => {
    if (!file) return
    setActivity('validating')
    setError('')
    setResult(null)
    setValidation(null)
    setPendingState('')
    setFileName(file.name)
    try {
      const text = await file.text()
      // Catch malformed files immediately; the server remains authoritative
      // for whether each Terraform resource type can be imported.
      const parsed = JSON.parse(text)
      if (!parsed || (!Array.isArray(parsed.resources) && !Array.isArray(parsed.modules))) {
        throw new Error('Not a Terraform state file: expected a top-level "resources" or legacy "modules" array.')
      }
      const data = await api('/api/v1/terraform/validate', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: text,
      })
      setValidation(normalizeTerraformValidation(data))
      setPendingState(text)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setActivity('')
    }
  }

  const importState = async () => {
    if (!pendingState || !validation?.canImport) return
    setActivity('importing')
    setError('')
    try {
      const data = await api('/api/v1/terraform/import', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: pendingState,
      })
      const normalized = normalizeTerraformImportResult(data)
      setResult(normalized)
      if (normalized.validation) setValidation(normalized.validation)
      setPendingState('')
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setActivity('')
    }
  }

  const exportState = async () => {
    setError('')
    try {
      const res = await api('/api/v1/terraform/export', { raw: true })
      const blob = await res.blob()
      const url = URL.createObjectURL(blob)
      const a = document.createElement('a')
      a.href = url
      a.download = 'nimbus-export.tfstate'
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
      URL.revokeObjectURL(url)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    }
  }

  const busy = activity !== ''
  const dropLabel = activity === 'validating'
    ? 'Checking resource support…'
    : activity === 'importing'
      ? 'Importing supported resources…'
      : 'Drop terraform.tfstate here, or click to browse'

  return (
    <div className="space-y-5">
      <div className="grid gap-5 lg:grid-cols-2">
        <div className="card p-6">
          <h3 className="font-semibold text-stone-900 dark:text-stone-100">Import .tfstate</h3>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
            Nimbus checks every resource against its Terraform mappings before changing emulator state. Unsupported
            resources are identified with a reason and are never imported.
          </p>
          <div
            role="button"
            tabIndex={0}
            aria-disabled={busy}
            onClick={() => !busy && inputRef.current?.click()}
            onKeyDown={(e) => !busy && (e.key === 'Enter' || e.key === ' ') && inputRef.current?.click()}
            onDragOver={(e) => {
              e.preventDefault()
              if (!busy) setDragging(true)
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={(e) => {
              e.preventDefault()
              setDragging(false)
              if (!busy) inspectState(e.dataTransfer.files?.[0])
            }}
            className={`mt-4 flex flex-col items-center justify-center rounded-xl border-2 border-dashed px-6 py-12 text-center transition-colors ${
              busy
                ? 'cursor-wait border-stone-200 opacity-70 dark:border-stone-800'
                : dragging
                  ? 'cursor-pointer border-amber-500 bg-amber-50 dark:bg-amber-950/30'
                  : 'cursor-pointer border-stone-300 hover:border-amber-500/60 hover:bg-stone-50 dark:border-stone-700 dark:hover:bg-stone-800/40'
            }`}
          >
            <UploadIcon className="h-8 w-8 text-stone-400" />
            <p className="mt-3 text-sm font-medium text-stone-700 dark:text-stone-200">{dropLabel}</p>
            <p className="mt-1 text-xs text-stone-400">Validation is read-only; you confirm the import after review</p>
            <input
              ref={inputRef}
              type="file"
              accept=".tfstate,.json,application/json"
              className="hidden"
              disabled={busy}
              onChange={(e) => {
                inspectState(e.target.files?.[0])
                e.target.value = ''
              }}
            />
          </div>
        </div>

        <div className="card flex flex-col p-6">
          <h3 className="font-semibold text-stone-900 dark:text-stone-100">Export state</h3>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
            Everything currently registered in the emulator, written back out as tfstate v4 JSON. Types without a
            Terraform mapping are emitted as null_resource placeholders with attributes preserved.
          </p>
          <div className="mt-auto pt-6">
            <button type="button" className="btn-primary" onClick={exportState} disabled={busy}>
              <DownloadIcon className="h-4 w-4" />
              Download nimbus-export.tfstate
            </button>
          </div>
        </div>
      </div>

      {error && (
        <div className="flex items-start justify-between gap-3 rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          <span>{error}</span>
          <button type="button" onClick={() => setError('')} aria-label="Dismiss error">
            <XIcon className="h-4 w-4" />
          </button>
        </div>
      )}

      {validation && (
        <div className="card p-5">
          <div className="flex flex-wrap items-start gap-3">
            <div>
              <h3 className="font-semibold text-stone-900 dark:text-stone-100">
                Support check{fileName ? ` — ${fileName}` : ''}
              </h3>
              <p className="mt-1 text-sm text-stone-600 dark:text-stone-400">
                <span className="font-semibold text-emerald-700 dark:text-emerald-400">{validation.supported}</span> supported
                {' · '}<span className="font-semibold text-amber-700 dark:text-amber-400">{validation.unsupported}</span> unsupported
                {' · '}<span className="font-semibold text-stone-600 dark:text-stone-300">{validation.ignored}</span> ignored
                {' · '}{validation.importableInstances} importable instance{validation.importableInstances === 1 ? '' : 's'}
              </p>
            </div>
            {pendingState && (
              <button type="button" className="btn-primary ml-auto" disabled={!validation.canImport || busy} onClick={importState}>
                <UploadIcon className="h-4 w-4" />
                {activity === 'importing' ? 'Importing…' : `Import ${validation.importableInstances} supported instance${validation.importableInstances === 1 ? '' : 's'}`}
              </button>
            )}
          </div>

          {validation.unsupported > 0 && (
            <p className="mt-4 rounded-lg border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300">
              Unsupported resources will be skipped. Review the list below before importing the supported subset.
            </p>
          )}
          {!validation.canImport && (
            <p className="mt-4 rounded-lg border border-red-300 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
              This state contains no resources Nimbus can import. Emulator state has not been changed.
            </p>
          )}

          {validation.resources.length > 0 && (
            <ul className="mt-4 divide-y divide-stone-100 overflow-hidden rounded-lg border border-stone-200 dark:divide-stone-800 dark:border-stone-800">
              {validation.resources.map((resource, index) => (
                <li key={`${resource.address}-${index}`} className="flex flex-wrap items-start gap-3 px-4 py-3 text-sm">
                  <SupportBadge status={resource.status} />
                  <div className="min-w-0 flex-1">
                    <p className="break-all font-mono text-xs font-medium text-stone-800 dark:text-stone-200">{resource.address}</p>
                    <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">{resource.reason || 'No support details provided.'}</p>
                    {resource.target && (
                      <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">
                        Target: {resource.target.provider}/{resource.target.service} {resource.target.type}
                      </p>
                    )}
                  </div>
                  <div className="text-right text-xs text-stone-500 dark:text-stone-400">
                    <p>{providerLabel(resource.provider) || resource.provider || 'Unknown provider'}</p>
                    <p>{resource.instances} instance{resource.instances === 1 ? '' : 's'}</p>
                  </div>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {result && (
        <div className="card p-5">
          <h3 className="font-semibold text-stone-900 dark:text-stone-100">
            Import result{fileName ? ` — ${fileName}` : ''}
          </h3>
          <p className="mt-1 text-sm text-stone-600 dark:text-stone-400">
            <span className="font-semibold text-emerald-700 dark:text-emerald-400">{result.imported}</span> imported
            {' · '}<span className="font-semibold text-amber-700 dark:text-amber-400">{result.skipped}</span> unsupported skipped
            {' · '}<span className="font-semibold text-stone-600 dark:text-stone-300">{result.ignored}</span> ignored
          </p>

          {result.resources.length > 0 && (
            <ul className="mt-4 divide-y divide-stone-100 rounded-lg border border-stone-200 dark:divide-stone-800 dark:border-stone-800">
              {result.resources.map((resource, index) => (
                <li key={`${resource.provider}-${resource.service}-${resource.type}-${resource.name}-${index}`} className="flex flex-wrap items-center gap-3 px-4 py-2 text-sm">
                  <span className="rounded bg-stone-100 px-1.5 py-0.5 font-mono text-xs text-stone-600 dark:bg-stone-800 dark:text-stone-300">
                    {resource.type || resource.terraform_type || 'resource'}
                  </span>
                  <span className="min-w-0 flex-1 truncate font-medium text-stone-800 dark:text-stone-200">
                    {resource.name || resource.id || 'unnamed'}
                  </span>
                  <span className="shrink-0 text-xs text-stone-500 dark:text-stone-400">{providerLabel(resource.provider) || resource.provider}</span>
                  <span className="shrink-0 text-xs font-medium text-emerald-700 dark:text-emerald-400">imported</span>
                </li>
              ))}
            </ul>
          )}

          {result.skippedResources.length > 0 && (
            <div className="mt-4">
              <h4 className="text-sm font-semibold text-stone-800 dark:text-stone-200">Skipped resources</h4>
              <ul className="mt-2 space-y-2">
                {result.skippedResources.map((resource, index) => (
                  <li key={`${resource.address || resource.type}-${index}`} className="rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-900 dark:bg-amber-950/30 dark:text-amber-300">
                    <span className="font-mono font-semibold">{resource.address || `${resource.type}.${resource.name}`}</span>
                    <span className="ml-2">{resource.reason || 'No Nimbus Terraform mapping is registered.'}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {result.logs.length > 0 && (
            <div className="mt-5">
              <h4 className="text-sm font-semibold text-stone-800 dark:text-stone-200">Import log</h4>
              <ol className="mt-2 max-h-72 space-y-1 overflow-auto rounded-lg bg-stone-950 p-3 font-mono text-xs text-stone-200">
                {result.logs.map((entry, index) => (
                  <li key={`${entry.action}-${entry.address}-${index}`} className="flex items-start gap-2">
                    <span className={entry.level === 'warning' ? 'text-amber-400' : entry.level === 'error' ? 'text-red-400' : 'text-emerald-400'}>
                      [{entry.level}]
                    </span>
                    <span className="break-words">{entry.message}</span>
                  </li>
                ))}
              </ol>
              <p className="mt-2 text-xs text-stone-500 dark:text-stone-400">
                The server also emits structured validation, import, skip, completion, and failure events without state attributes or secrets.
              </p>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
