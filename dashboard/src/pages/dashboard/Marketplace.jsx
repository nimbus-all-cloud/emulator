import { useCallback, useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, formatMoney, providerLabel } from '../../api.js'
import Dropdown from '../../components/Dropdown.jsx'
import CopyButton from '../../components/CopyButton.jsx'
import {
  BlocksIcon,
  CheckIcon,
  CloudIcon,
  DownloadIcon,
  ExternalIcon,
  RefreshIcon,
  SearchIcon,
  ShieldIcon,
  XIcon,
} from '../../icons.jsx'
import {
  buildValidationVariables,
  canonicalRegistryModuleURL,
  formatDownloads,
  normalizeCatalog,
  normalizeComparisonReport,
  normalizeEngineCatalog,
  normalizeModuleDetail,
  normalizeValidationHistory,
  statusTone,
} from '../../marketplace.js'
import { useFeature } from '../../features.jsx'
import { useDashboard } from './DashboardLayout.jsx'

const PROVIDER_OPTIONS = [
  { value: 'all', label: 'All providers' },
  { value: 'aws', label: 'AWS' },
  { value: 'azure', label: 'Azure' },
  { value: 'gcp', label: 'Google Cloud' },
]

const providerTone = {
  aws: 'border-aws/40 bg-aws/15 text-stone-900 dark:text-aws',
  azure: 'border-azure/30 bg-azure/10 text-azure',
  gcp: 'border-gcp/30 bg-gcp/10 text-gcp',
}

const resultTone = {
  emerald: 'border-emerald-300 bg-emerald-50 text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-300',
  amber: 'border-amber-300 bg-amber-50 text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300',
  red: 'border-red-300 bg-red-50 text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300',
  stone: 'border-stone-300 bg-stone-50 text-stone-700 dark:border-stone-700 dark:bg-stone-900 dark:text-stone-300',
}

function ProviderPill({ provider }) {
  return (
    <span className={`inline-flex rounded-full border px-2 py-0.5 text-[11px] font-semibold ${providerTone[provider] || providerTone.gcp}`}>
      {providerLabel(provider) || provider}
    </span>
  )
}

function RequiredInput({ input, value, onChange }) {
  const id = `marketplace-input-${input.name}`
  const secret = /(password|secret|token|private.?key|credential)/i.test(input.name)
  if (input.type === 'bool') {
    return (
      <div>
        <label className="label" htmlFor={id}>{input.name} <span className="text-red-500">*</span></label>
        <Dropdown
          id={id}
          value={value ?? ''}
          onChange={onChange}
          placeholder="Select true or false"
          ariaLabel={`${input.name}, required boolean`}
          options={[{ value: 'true', label: 'true' }, { value: 'false', label: 'false' }]}
        />
        {input.description && <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">{input.description}</p>}
      </div>
    )
  }
  const complex = input.type && input.type !== 'string' && input.type !== 'number'
  const shared = {
    id,
    required: true,
    value: value ?? '',
    onChange: (event) => onChange(event.target.value),
    placeholder: complex ? `JSON value for ${input.type}` : input.type === 'number' ? '0' : input.name,
    className: 'input mt-1 font-mono text-sm',
  }
  return (
    <div>
      <label className="label" htmlFor={id}>
        {input.name} <span className="text-red-500">*</span>
        {input.type && <span className="ml-2 normal-case tracking-normal text-stone-400">{input.type}</span>}
      </label>
      {complex ? <textarea {...shared} rows={3} /> : <input {...shared} type={secret ? 'password' : input.type === 'number' ? 'number' : 'text'} />}
      {input.description && <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">{input.description}</p>}
    </div>
  )
}

function CompatibilitySummary({ compatibility, cost }) {
  if (!compatibility) return null
  return (
    <div className="grid gap-3 sm:grid-cols-3">
      <div className="rounded-xl border border-stone-200 p-4 dark:border-stone-800">
        <p className="label">Nimbus compatibility</p>
        <p className="mt-1 text-2xl font-semibold tabular-nums text-stone-900 dark:text-stone-100">{Number(compatibility.percentage || 0).toFixed(1)}%</p>
        <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">{compatibility.supported || 0} supported · {compatibility.unsupported || 0} unsupported</p>
      </div>
      <div className="rounded-xl border border-stone-200 p-4 dark:border-stone-800">
        <p className="label">Predicted monthly cost</p>
        <p className="mt-1 text-2xl font-semibold tabular-nums text-stone-900 dark:text-stone-100">{formatMoney(cost?.total_monthly)}</p>
        <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">USD · {cost?.basis || compatibility.basis}</p>
      </div>
      <div className="rounded-xl border border-stone-200 p-4 dark:border-stone-800">
        <p className="label">Analyzed resources</p>
        <p className="mt-1 text-2xl font-semibold tabular-nums text-stone-900 dark:text-stone-100">{compatibility.total || 0}</p>
        <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">{compatibility.local || 0} local Terraform helper(s)</p>
      </div>
    </div>
  )
}

function ResourceTable({ compatibility }) {
  const resources = compatibility?.resources || []
  if (!resources.length) return <p className="text-sm text-stone-500 dark:text-stone-400">This module version declares no managed resources at this level.</p>
  return (
    <div className="overflow-x-auto rounded-xl border border-stone-200 dark:border-stone-800">
      <table className="w-full min-w-[680px]">
        <thead className="border-b border-stone-200 dark:border-stone-800">
          <tr><th className="th">Resource</th><th className="th">Nimbus support</th><th className="th">Target</th><th className="th text-right">Monthly</th></tr>
        </thead>
        <tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">
          {resources.map((resource, index) => (
            <tr key={`${resource.address}-${index}`}>
              <td className="td"><p className="font-mono text-xs text-stone-800 dark:text-stone-200">{resource.address}</p><p className="mt-1 text-xs text-stone-500">{resource.type}</p></td>
              <td className="td">
                <span className={`rounded px-2 py-0.5 text-[11px] font-semibold uppercase ${resource.status === 'supported' ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300' : resource.status === 'local' ? 'bg-blue-100 text-blue-700 dark:bg-blue-950 dark:text-blue-300' : 'bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300'}`}>{resource.status}</span>
                <p className="mt-1 max-w-md text-xs text-stone-500 dark:text-stone-400">{resource.reason}</p>
              </td>
              <td className="td font-mono text-xs text-stone-500 dark:text-stone-400">{resource.target ? `${resource.target.provider}/${resource.target.service}/${resource.target.type}` : '—'}</td>
              <td className="td text-right text-sm font-medium tabular-nums">{resource.status === 'supported' ? formatMoney(resource.monthly) : '—'}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function ValidationResult({ report }) {
  const [showResources, setShowResources] = useState(true)
  if (!report) return null
  const tone = statusTone(report.status)
  const download = () => {
    const blob = new Blob([JSON.stringify(report, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `nimbus-module-validation-${report.id}.json`
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(url)
  }
  return (
    <section className="card space-y-5 p-6" aria-live="polite">
      <div className="flex flex-wrap items-start gap-3">
        <div>
          <p className="label">Validation report</p>
          <h2 className="text-xl font-semibold text-stone-900 dark:text-stone-100">{report.module?.address} <span className="text-stone-400">v{report.module?.version}</span></h2>
          <p className="mt-1 font-mono text-xs text-stone-500">{report.id} · {(Number(report.duration_ms) / 1000).toFixed(1)}s · {report.execution_engine === 'terraform' ? 'HashiCorp Terraform' : 'OpenTofu'}{report.execution_engine_version ? ` ${report.execution_engine_version}` : ''}</p>
          {report.module_digest && <p className="mt-1 break-all font-mono text-[11px] text-stone-400" title={report.module_digest}>Source {report.module_digest} · {report.digest_algorithm}</p>}
        </div>
        <span className={`rounded-full border px-3 py-1 text-xs font-semibold uppercase ${resultTone[tone]}`}>{report.status}</span>
        <button type="button" className="btn-secondary ml-auto" onClick={download}><DownloadIcon className="h-4 w-4" />Download JSON</button>
      </div>
      <CompatibilitySummary compatibility={report.compatibility} cost={report.cost} />
      <div className="grid gap-3 sm:grid-cols-4">
        {['add', 'change', 'destroy', 'read'].map((action) => (
          <div key={action} className="rounded-lg bg-stone-100 px-4 py-3 dark:bg-stone-800/70"><p className="text-xs capitalize text-stone-500 dark:text-stone-400">{action}</p><p className="text-xl font-semibold tabular-nums">{report.plan?.[action] || 0}</p></div>
        ))}
      </div>
      {(report.warnings || []).map((warning) => <p key={warning} className="rounded-lg border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300">{warning}</p>)}
      <div>
        <h3 className="font-semibold text-stone-900 dark:text-stone-100">Automated stages</h3>
        <ol className="mt-3 grid gap-2 md:grid-cols-2 xl:grid-cols-3">
          {(report.stages || []).map((stage, index) => (
            <li key={`${stage.name}-${index}`} className="rounded-xl border border-stone-200 p-3 dark:border-stone-800">
              <div className="flex items-center gap-2"><span className={`flex h-5 w-5 items-center justify-center rounded-full ${stage.status === 'passed' ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300' : 'bg-red-100 text-red-700 dark:bg-red-950 dark:text-red-300'}`}>{stage.status === 'passed' ? <CheckIcon className="h-3.5 w-3.5" /> : <XIcon className="h-3.5 w-3.5" />}</span><span className="font-medium capitalize">{stage.name}</span><span className="ml-auto text-xs tabular-nums text-stone-400">{stage.duration_ms || 0}ms</span></div>
              {stage.output && <details className="mt-2"><summary className="cursor-pointer text-xs text-stone-500">Safe output</summary><pre className="scroll-slim mt-2 max-h-48 overflow-auto whitespace-pre-wrap rounded-lg bg-stone-950 p-3 text-[11px] text-stone-200">{stage.output}</pre></details>}
            </li>
          ))}
        </ol>
      </div>
      <div>
        <button type="button" className="flex items-center gap-2 font-semibold text-stone-900 dark:text-stone-100" onClick={() => setShowResources((open) => !open)} aria-expanded={showResources}>Resource compatibility <span className="text-xs font-normal text-stone-400">({report.compatibility?.total || 0})</span></button>
        {showResources && <div className="mt-3"><ResourceTable compatibility={report.compatibility} /></div>}
      </div>
      <div>
        <h3 className="font-semibold text-stone-900 dark:text-stone-100">Validation log</h3>
        <ol className="scroll-slim mt-3 max-h-72 space-y-1 overflow-auto rounded-xl bg-stone-950 p-4 font-mono text-xs text-stone-200">
          {(report.logs || []).map((entry, index) => <li key={`${entry.at}-${index}`} className="flex gap-2"><span className={entry.level === 'error' ? 'text-red-400' : entry.level === 'warning' ? 'text-amber-400' : 'text-emerald-400'}>[{entry.level}]</span><span className="text-stone-500">{entry.stage}</span><span className="break-words">{entry.message}</span></li>)}
        </ol>
      </div>
    </section>
  )
}

function ComparisonResult({ report }) {
  if (!report) return null
  const download = () => {
    const blob = new Blob([JSON.stringify(report, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `nimbus-engine-comparison-${report.id}.json`
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(url)
  }
  const engines = [
    ['opentofu', 'OpenTofu'],
    ['terraform', 'HashiCorp Terraform'],
  ]
  return (
    <section className="card space-y-5 p-6" aria-live="polite" aria-label="Engine comparison report">
      <div className="flex flex-wrap items-start gap-3">
        <div className="min-w-0 flex-1">
          <p className="label">Dual-engine comparison</p>
          <h2 className="text-xl font-semibold text-stone-900 dark:text-stone-100">{report.module?.address} <span className="text-stone-400">v{report.module?.version}</span></h2>
          <p className="mt-1 font-mono text-xs text-stone-500">{report.id} · identical locked module and inputs</p>
        </div>
        <span className={`rounded-full border px-3 py-1 text-xs font-semibold uppercase ${resultTone[report.status === 'matched' ? 'emerald' : report.status === 'failed' ? 'red' : 'amber']}`}>{report.status}</span>
        <button type="button" className="btn-secondary" onClick={download}><DownloadIcon className="h-4 w-4" />Download JSON</button>
      </div>
      <div className="grid gap-4 md:grid-cols-2">
        {engines.map(([id, name]) => {
          const result = report.results[id]
          return (
            <article key={id} className={`rounded-xl border p-4 ${result.status === 'failed' ? resultTone.red : 'border-stone-200 dark:border-stone-800'}`}>
              <div className="flex items-center gap-2"><h3 className="font-semibold text-stone-900 dark:text-stone-100">{name}</h3><span className={`ml-auto rounded-full border px-2 py-0.5 text-[11px] font-semibold uppercase ${resultTone[statusTone(result.status)]}`}>{result.status || 'unknown'}</span></div>
              <p className="mt-1 font-mono text-xs text-stone-500">Engine {result.execution_engine_version || 'version unavailable'} · {result.id}</p>
              <p className="mt-3 text-sm text-stone-600 dark:text-stone-300">Compatibility {Number(result.compatibility?.percentage || 0).toFixed(1)}% · {result.compatibility?.supported || 0} supported · {result.compatibility?.unsupported || 0} unsupported</p>
              {(result.stages || []).filter((stage) => stage.status === 'failed').map((stage, index) => <div key={`${stage.name}-${index}`} className="mt-3 rounded-lg bg-red-50 p-3 text-xs text-red-800 dark:bg-red-950/40 dark:text-red-300"><strong>{stage.name} failed.</strong>{stage.output && <pre className="scroll-slim mt-2 max-h-36 overflow-auto whitespace-pre-wrap font-mono">{stage.output}</pre>}</div>)}
            </article>
          )
        })}
      </div>
      <div>
        <div className="flex flex-wrap items-center gap-2"><h3 className="font-semibold text-stone-900 dark:text-stone-100">Normalized plan comparison</h3>{report.differences.plan && <span className="rounded-full bg-amber-100 px-2 py-0.5 text-xs font-semibold text-amber-800 dark:bg-amber-950 dark:text-amber-300">Plan differs</span>}{report.differences.status && <span className="rounded-full bg-amber-100 px-2 py-0.5 text-xs font-semibold text-amber-800 dark:bg-amber-950 dark:text-amber-300">Status differs</span>}{report.differences.compatibility && <span className="rounded-full bg-amber-100 px-2 py-0.5 text-xs font-semibold text-amber-800 dark:bg-amber-950 dark:text-amber-300">Compatibility differs</span>}</div>
        <div className="mt-3 overflow-x-auto rounded-xl border border-stone-200 dark:border-stone-800"><table className="w-full min-w-[520px]"><thead className="border-b border-stone-200 dark:border-stone-800"><tr><th className="th">Change</th><th className="th text-right">OpenTofu</th><th className="th text-right">Terraform</th><th className="th text-right">Delta</th></tr></thead><tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">{['resources', 'add', 'change', 'destroy', 'read', 'no_op'].map((field) => {
          const left = Number(report.results.opentofu.plan?.[field]) || 0
          const right = Number(report.results.terraform.plan?.[field]) || 0
          return <tr key={field}><td className="td capitalize">{field.replace('_', '-')}</td><td className="td text-right tabular-nums">{left}</td><td className="td text-right tabular-nums">{right}</td><td className={`td text-right tabular-nums ${left === right ? 'text-stone-400' : 'font-semibold text-amber-700 dark:text-amber-300'}`}>{right - left > 0 ? '+' : ''}{right - left}</td></tr>
        })}</tbody></table></div>
      </div>
      <p className="text-xs text-stone-500 dark:text-stone-400">Durations, logs, report IDs, and engine-specific analysis labels are excluded from normalized differences. Each engine retains its complete redacted evidence above.</p>
    </section>
  )
}

export default function Marketplace() {
  const { t } = useTranslation()
  const comparisonsEnabled = useFeature('marketplace_engine_comparison_reports')
  const { provider: dashboardProvider } = useDashboard()
  const [provider, setProvider] = useState(dashboardProvider === 'all' ? 'all' : dashboardProvider)
  const [search, setSearch] = useState('')
  const [submittedSearch, setSubmittedSearch] = useState('')
  const [registryLink, setRegistryLink] = useState('')
  const [catalog, setCatalog] = useState(null)
  const [catalogError, setCatalogError] = useState('')
  const [loading, setLoading] = useState(false)
  const [selected, setSelected] = useState(null)
  const [detail, setDetail] = useState(null)
  const [detailError, setDetailError] = useState('')
  const [detailLoading, setDetailLoading] = useState(false)
  const [linkLoading, setLinkLoading] = useState(false)
  const [requiredValues, setRequiredValues] = useState({})
  const [additionalJSON, setAdditionalJSON] = useState('{}')
  const [validating, setValidating] = useState(false)
  const [validationError, setValidationError] = useState('')
  const [report, setReport] = useState(null)
  const [comparison, setComparison] = useState(null)
  const [comparing, setComparing] = useState(false)
  const [comparisonError, setComparisonError] = useState('')
  const [untrustedAccepted, setUntrustedAccepted] = useState(false)
  const [engineCatalog, setEngineCatalog] = useState({ default: 'terraform', engines: [] })
  const [engine, setEngine] = useState('')
  const [engineError, setEngineError] = useState('')
  const [history, setHistory] = useState([])
  const [historyLoading, setHistoryLoading] = useState(false)
  const [historyError, setHistoryError] = useState('')
  const [activeTab, setActiveTab] = useState('validation')

  const loadHistory = useCallback(async () => {
    setHistoryLoading(true)
    setHistoryError('')
    try {
      setHistory(normalizeValidationHistory(await api('/api/v1/marketplace/validations?limit=25')))
    } catch (error) {
      setHistoryError(error instanceof Error ? error.message : String(error))
    } finally {
      setHistoryLoading(false)
    }
  }, [])

  const loadEngines = useCallback(async () => {
    setEngineError('')
    try {
      const normalized = normalizeEngineCatalog(await api('/api/v1/marketplace/engines'))
      setEngineCatalog(normalized)
      const preferred = normalized.engines.find((candidate) => candidate.id === normalized.default && candidate.available)
        || normalized.engines.find((candidate) => candidate.available)
        || normalized.engines.find((candidate) => candidate.id === normalized.default)
      setEngine((current) => normalized.engines.some((candidate) => candidate.id === current && candidate.available) ? current : (preferred?.id || ''))
    } catch (error) {
      setEngineError(error instanceof Error ? error.message : String(error))
      setEngine('')
    }
  }, [])

  const requestCatalog = useCallback(async (offset = 0) => {
    const params = new URLSearchParams({ limit: '100', offset: String(offset) })
    if (provider !== 'all') params.set('provider', provider)
    if (submittedSearch) params.set('q', submittedSearch)
    return normalizeCatalog(await api(`/api/v1/marketplace/modules?${params}`))
  }, [provider, submittedSearch])

  const loadCatalog = useCallback(async () => {
    setLoading(true)
    setCatalogError('')
    try {
      setCatalog(await requestCatalog())
    } catch (error) {
      setCatalogError(error instanceof Error ? error.message : String(error))
    } finally {
      setLoading(false)
    }
  }, [requestCatalog])

  const loadMore = async () => {
    if (!catalog || catalog.nextOffset >= catalog.total) return
    setLoading(true)
    setCatalogError('')
    try {
      const next = await requestCatalog(catalog.nextOffset)
      setCatalog((current) => ({
        ...next,
        offset: 0,
        nextOffset: next.nextOffset,
        modules: [...(current?.modules || []), ...next.modules],
        stale: Boolean(current?.stale || next.stale),
      }))
    } catch (error) {
      setCatalogError(error instanceof Error ? error.message : String(error))
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => { loadCatalog() }, [loadCatalog])
  useEffect(() => { loadEngines() }, [loadEngines])
  useEffect(() => { loadHistory() }, [loadHistory])
  useEffect(() => {
    if (dashboardProvider !== 'all') setProvider(dashboardProvider)
  }, [dashboardProvider])

  const loadDetail = async (module, version = '') => {
    setSelected({ ...module, custom: false })
    setDetail(null)
    setDetailError('')
    setValidationError('')
    setReport(null)
    setComparison(null)
    setComparisonError('')
    setRequiredValues({})
    setAdditionalJSON('{}')
    setUntrustedAccepted(false)
    setActiveTab('validation')
    setDetailLoading(true)
    try {
      const path = [module.namespace, module.name, module.system].map(encodeURIComponent).join('/')
      const suffix = version ? `?version=${encodeURIComponent(version)}` : ''
      setDetail(normalizeModuleDetail(await api(`/api/v1/marketplace/modules/${path}${suffix}`)))
    } catch (error) {
      setDetailError(error instanceof Error ? error.message : String(error))
    } finally {
      setDetailLoading(false)
    }
  }

  const loadRegistryLink = async (url = registryLink) => {
    const candidate = String(url || '').trim()
    if (!candidate) {
      setDetailError('Paste a Terraform Registry module link first.')
      return
    }
    setSelected(null)
    setDetail(null)
    setDetailError('')
    setValidationError('')
    setReport(null)
    setComparison(null)
    setComparisonError('')
    setRequiredValues({})
    setAdditionalJSON('{}')
    setUntrustedAccepted(false)
    setActiveTab('validation')
    setLinkLoading(true)
    try {
      const normalized = normalizeModuleDetail(await api('/api/v1/marketplace/custom-modules/resolve', {
        method: 'POST',
        body: { registry_url: candidate },
      }))
      setDetail(normalized)
      setSelected({ ...normalized.module, custom: true })
      setRegistryLink(normalized.module.registry_url || candidate)
    } catch (error) {
      setDetailError(error instanceof Error ? error.message : String(error))
    } finally {
      setLinkLoading(false)
    }
  }

  const selectVersion = (version) => {
    if (selected?.custom) {
      try {
        loadRegistryLink(canonicalRegistryModuleURL(detail.module, version))
      } catch (error) {
        setDetailError(error instanceof Error ? error.message : String(error))
      }
      return
    }
    loadDetail(selected, version)
  }

  const requiredInputs = useMemo(() => detail?.module?.inputs?.filter((input) => input.required) || [], [detail])
  const optionalInputs = useMemo(() => detail?.module?.inputs?.filter((input) => !input.required) || [], [detail])
  const selectedEngine = useMemo(() => engineCatalog.engines.find((candidate) => candidate.id === engine) || null, [engine, engineCatalog])
  const engineOptions = useMemo(() => engineCatalog.engines.map((candidate) => ({
    value: candidate.id,
    label: candidate.available
      ? `${candidate.name}${candidate.version ? ` ${candidate.version}` : ''}${candidate.default ? ' · default' : ''}`
      : `${candidate.name} · unavailable`,
    disabled: !candidate.available,
  })), [engineCatalog])

  const validate = async () => {
    setValidationError('')
    setComparisonError('')
    setComparison(null)
    setReport(null)
    let variables
    try {
      variables = buildValidationVariables(detail.module.inputs, requiredValues, additionalJSON)
    } catch (error) {
      setValidationError(error.message)
      return
    }
    setValidating(true)
    try {
      const body = {
        namespace: detail.module.namespace,
        name: detail.module.name,
        provider: detail.module.system,
        version: detail.module.version,
        engine,
        variables,
      }
      if (selected?.custom) {
        body.registry_url = detail.module.registry_url
        body.acknowledge_untrusted_code = untrustedAccepted
      }
      const response = await api('/api/v1/marketplace/validations', {
        method: 'POST',
        body,
      })
      setReport(response.validation)
      loadHistory()
    } catch (error) {
      setValidationError(error instanceof Error ? error.message : String(error))
    } finally {
      setValidating(false)
    }
  }

  const compare = async () => {
    setComparisonError('')
    setValidationError('')
    setComparison(null)
    setReport(null)
    let variables
    try {
      variables = buildValidationVariables(detail.module.inputs, requiredValues, additionalJSON)
    } catch (error) {
      setComparisonError(error.message)
      return
    }
    setComparing(true)
    try {
      const body = {
        namespace: detail.module.namespace,
        name: detail.module.name,
        provider: detail.module.system,
        version: detail.module.version,
        variables,
      }
      if (selected?.custom) {
        body.registry_url = detail.module.registry_url
        body.acknowledge_untrusted_code = untrustedAccepted
      }
      const response = normalizeComparisonReport(await api('/api/v1/marketplace/validations/comparisons', { method: 'POST', body }))
      if (!response) throw new Error('Nimbus returned an invalid comparison report.')
      setComparison(response)
    } catch (error) {
      setComparisonError(error instanceof Error ? error.message : String(error))
    } finally {
      setComparing(false)
    }
  }

  return (
    <div className="space-y-5">
      <section className="card overflow-hidden">
        <div className="border-b border-stone-200 bg-gradient-to-r from-amber-50 to-white px-6 py-5 dark:border-stone-800 dark:from-amber-950/30 dark:to-stone-900">
          <div className="flex flex-wrap items-start gap-3">
            <div className="flex h-11 w-11 items-center justify-center rounded-xl bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300"><BlocksIcon className="h-6 w-6" /></div>
            <div className="min-w-0 flex-1">
              <h2 className="text-xl font-semibold text-stone-900 dark:text-stone-100">{t('marketplace.title', 'Terraform Module Marketplace')}</h2>
              <p className="mt-1 max-w-3xl text-sm text-stone-600 dark:text-stone-400">{t('marketplace.subtitle', 'Choose a cloud-vendor module, select OpenTofu or Terraform, provide its required inputs, and let Nimbus run Registry verification, validation, plan, compatibility analysis and cost prediction automatically.')}</p>
            </div>
            <a className="btn-secondary" href="https://registry.terraform.io/browse/modules?provider=aws%2Cazure%2Cgoogle" target="_blank" rel="noreferrer"><ExternalIcon className="h-4 w-4" />Terraform Registry</a>
          </div>
          <div className="mt-4 flex items-start gap-2 rounded-lg border border-emerald-200 bg-emerald-50/80 px-3 py-2 text-xs text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300"><ShieldIcon className="mt-0.5 h-4 w-4 shrink-0" /><span><strong>Trusted catalog entries only.</strong> Live entries require Registry verification plus a cloud-vendor namespace. Operators may also mount a signed private/offline catalog; those modules are identified by their catalog ID and immutable source digest. You can separately paste a public Registry link that you own or trust.</span></div>
          <form className="mt-3 rounded-xl border border-stone-200 bg-white/80 p-3 dark:border-stone-800 dark:bg-stone-900/70" onSubmit={(event) => { event.preventDefault(); loadRegistryLink() }}>
            <label className="label" htmlFor="marketplace-registry-link">Paste a Terraform Registry module link</label>
            <div className="mt-1 flex flex-col gap-2 sm:flex-row">
              <input id="marketplace-registry-link" type="url" className="input min-w-0 flex-1 font-mono text-xs" value={registryLink} onChange={(event) => setRegistryLink(event.target.value)} placeholder="https://registry.terraform.io/modules/namespace/module/aws/latest" required />
              <button type="submit" className="btn-secondary shrink-0" disabled={linkLoading}>{linkLoading ? <RefreshIcon className="h-4 w-4 animate-spin" /> : <ExternalIcon className="h-4 w-4" />}{linkLoading ? 'Resolving link…' : 'Use module link'}</button>
            </div>
            <p className="mt-2 text-xs text-stone-500 dark:text-stone-400">Only public HTTPS module pages on registry.terraform.io are accepted. Unofficial modules require an explicit trust acknowledgement before every validation.</p>
          </form>
        </div>
        <form className="flex flex-col gap-3 p-5 sm:flex-row" onSubmit={(event) => { event.preventDefault(); setSubmittedSearch(search.trim()) }}>
          <Dropdown className="sm:w-48" value={provider} onChange={(value) => setProvider(value)} ariaLabel="Marketplace provider" options={PROVIDER_OPTIONS} />
          <label className="relative min-w-0 flex-1"><span className="sr-only">Search modules</span><SearchIcon className="pointer-events-none absolute left-3 top-2.5 h-4 w-4 text-stone-400" /><input className="input pl-9" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="Search trusted modules by name or description…" /></label>
          <button type="submit" className="btn-primary"><SearchIcon className="h-4 w-4" />Search</button>
          <button type="button" className="btn-secondary" onClick={() => loadCatalog()} disabled={loading}><RefreshIcon className={`h-4 w-4 ${loading ? 'animate-spin' : ''}`} />Refresh</button>
        </form>
      </section>

      {catalogError && <p className="rounded-lg border border-red-300 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{catalogError}</p>}
      {detailError && !selected && <p className="rounded-lg border border-red-300 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{detailError}</p>}
      {catalog?.stale && <p className="rounded-lg border border-amber-300 bg-amber-50 px-4 py-3 text-sm text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300">Terraform Registry is temporarily unavailable. Nimbus is showing its last successful cached catalog.</p>}

      <div className="grid gap-5 xl:grid-cols-[minmax(0,0.9fr)_minmax(420px,1.1fr)]">
        <section className="card min-h-[420px] overflow-hidden">
          <div className="flex items-center justify-between border-b border-stone-200 px-5 py-4 dark:border-stone-800"><h3 className="font-semibold text-stone-900 dark:text-stone-100">Trusted modules</h3><span className="text-xs text-stone-500">{catalog?.total || 0} available</span></div>
          {loading && !catalog ? <p className="px-5 py-12 text-center text-sm text-stone-500">Loading module catalog…</p> : (catalog?.modules || []).length === 0 ? <p className="px-5 py-12 text-center text-sm text-stone-500">No trusted modules match this filter.</p> : (
            <ul className="scroll-slim max-h-[720px] divide-y divide-stone-100 overflow-y-auto dark:divide-stone-800/60">
              {catalog.modules.map((module) => (
                <li key={module.address}>
                  <button type="button" onClick={() => loadDetail(module)} className={`w-full px-5 py-4 text-left transition-colors hover:bg-stone-50 dark:hover:bg-stone-800/50 ${selected?.address === module.address ? 'bg-amber-50 dark:bg-amber-950/25' : ''}`}>
                    <div className="flex items-start gap-3"><span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-stone-200 bg-white dark:border-stone-700 dark:bg-stone-900"><CloudIcon className={`h-5 w-5 ${module.provider === 'aws' ? 'text-aws' : module.provider === 'azure' ? 'text-azure' : 'text-gcp'}`} /></span><span className="min-w-0 flex-1"><span className="flex flex-wrap items-center gap-2"><span className="truncate font-semibold text-stone-900 dark:text-stone-100">{module.namespace} / {module.name}</span><ProviderPill provider={module.provider} /></span><span className="mt-1 line-clamp-2 block text-xs text-stone-500 dark:text-stone-400">{module.description || 'No catalog description.'}</span><span className="mt-2 flex flex-wrap gap-3 text-[11px] text-stone-400"><span>v{module.version}</span>{!module.catalog_trusted && <span>{formatDownloads(module.downloads)} downloads</span>}<span className="text-emerald-600 dark:text-emerald-400">{module.catalog_trusted ? `Signed catalog · ${module.catalog_id}` : 'Verified publisher'}</span></span></span></div>
                  </button>
                </li>
              ))}
            </ul>
          )}
          {catalog && catalog.nextOffset < catalog.total && (
            <div className="border-t border-stone-200 p-4 text-center dark:border-stone-800">
              <button type="button" className="btn-secondary" onClick={loadMore} disabled={loading}>
                {loading ? <RefreshIcon className="h-4 w-4 animate-spin" /> : <DownloadIcon className="h-4 w-4" />}
                Load more ({catalog.total - catalog.nextOffset} remaining)
              </button>
            </div>
          )}
        </section>

        <section className="card min-h-[420px] p-6">
          {!selected ? <div className="flex h-full min-h-[360px] flex-col items-center justify-center text-center"><BlocksIcon className="h-10 w-10 text-stone-300 dark:text-stone-700" /><h3 className="mt-3 font-semibold text-stone-800 dark:text-stone-200">Select a module</h3><p className="mt-1 max-w-sm text-sm text-stone-500">Nimbus will show its exact version, inputs, declared resource compatibility and pre-plan cost forecast.</p></div> : detailLoading ? <p className="py-16 text-center text-sm text-stone-500">Loading module metadata…</p> : detailError ? <p className="rounded-lg border border-red-300 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{detailError}</p> : detail && (
            <div className="space-y-5">
              <div className="flex flex-wrap items-start gap-3"><div className="min-w-0 flex-1"><div className="flex flex-wrap items-center gap-2"><h3 className="text-lg font-semibold text-stone-900 dark:text-stone-100">{detail.module.namespace} / {detail.module.name}</h3><ProviderPill provider={detail.module.provider} />{detail.module.catalog_trusted && <span className="rounded-full border border-emerald-300 bg-emerald-50 px-2 py-0.5 text-[11px] font-semibold text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950 dark:text-emerald-300">Signed catalog · {detail.module.catalog_id}</span>}{selected?.custom && <span className={`rounded-full border px-2 py-0.5 text-[11px] font-semibold ${detail.module.official ? 'border-emerald-300 bg-emerald-50 text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950 dark:text-emerald-300' : 'border-amber-300 bg-amber-50 text-amber-800 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-300'}`}>{detail.module.official ? 'Curated publisher' : detail.module.verified ? 'Registry partner · custom' : 'Unverified publisher · custom'}</span>}</div><p className="mt-2 text-sm text-stone-600 dark:text-stone-400">{detail.module.description}</p><p className="mt-2 font-mono text-xs text-stone-500">{detail.module.address}</p>{selected?.custom && detail.module.registry_url && <a className="mt-2 inline-flex items-center gap-1 text-xs font-medium text-amber-700 hover:underline dark:text-amber-400" href={detail.module.registry_url} target="_blank" rel="noreferrer"><ExternalIcon className="h-3.5 w-3.5" />Open exact version in Registry</a>}</div><Dropdown className="w-36" value={detail.module.version} onChange={selectVersion} ariaLabel="Module version" align="right" options={(detail.module.versions.length ? detail.module.versions : [detail.module.version]).map((version) => ({ value: version, label: `v${version}` }))} /></div>
              {selected?.custom && !detail.module.official && (
                <div className="space-y-3 rounded-xl border border-amber-300 bg-amber-50 p-4 text-sm text-amber-900 dark:border-amber-900 dark:bg-amber-950/35 dark:text-amber-200">
                  <div><strong>Untrusted custom module.</strong>{detail.module.verified ? ' Registry partner verification does not make this a Nimbus-curated cloud-vendor module.' : ' Terraform Registry does not mark this publisher as verified.'}</div>
                  {(detail.warnings || []).map((warning) => <p key={warning} className="text-xs">{warning}</p>)}
                  <label className="flex cursor-pointer items-start gap-3 rounded-lg border border-amber-300 bg-white/70 p-3 dark:border-amber-800 dark:bg-stone-950/40"><input type="checkbox" className="mt-0.5 h-4 w-4 accent-amber-700" checked={untrustedAccepted} onChange={(event) => setUntrustedAccepted(event.target.checked)} /><span><strong>I own or trust this module.</strong> I understand that its configuration and provider graph can access the Nimbus container filesystem and network during initialization or planning.</span></label>
                </div>
              )}
              <CompatibilitySummary compatibility={detail.compatibility} cost={detail.cost} />

              <div className="flex border-b border-stone-200 dark:border-stone-800">
                <button
                  type="button"
                  className={`border-b-2 px-4 py-2 text-sm font-medium transition-colors ${activeTab === 'validation' ? 'border-amber-600 text-amber-600 dark:border-amber-400 dark:text-amber-400' : 'border-transparent text-stone-500 hover:text-stone-700 dark:text-stone-400 dark:hover:text-stone-200'}`}
                  onClick={() => setActiveTab('validation')}
                >
                  Validation & Inputs
                </button>
                <button
                  type="button"
                  className={`flex items-center gap-2 border-b-2 px-4 py-2 text-sm font-medium transition-colors ${activeTab === 'docs' ? 'border-amber-600 text-amber-600 dark:border-amber-400 dark:text-amber-400' : 'border-transparent text-stone-500 hover:text-stone-700 dark:text-stone-400 dark:hover:text-stone-200'}`}
                  onClick={() => setActiveTab('docs')}
                >
                  <span>terraform-docs</span>
                  <span className="rounded bg-stone-100 px-1.5 py-0.5 text-[10px] font-semibold text-stone-600 dark:bg-stone-800 dark:text-stone-300">Docs</span>
                </button>
              </div>

              {activeTab === 'docs' ? (
                <div className="space-y-4">
                  <div className="flex items-center justify-between">
                    <div>
                      <h4 className="font-semibold text-stone-900 dark:text-stone-100">Module Documentation</h4>
                      <p className="mt-0.5 text-xs text-stone-500 dark:text-stone-400">
                        Generated automatically via terraform-docs format ({detail.module.documentation?.source || 'standard'}).
                      </p>
                    </div>
                    {detail.module.documentation?.markdown && (
                      <CopyButton text={detail.module.documentation.markdown} />
                    )}
                  </div>
                  {detail.module.documentation?.markdown ? (
                    <div className="scroll-slim max-h-[500px] overflow-auto rounded-lg border border-stone-200 bg-stone-50 p-4 font-mono text-xs dark:border-stone-800 dark:bg-stone-900">
                      <pre className="whitespace-pre-wrap text-stone-800 dark:text-stone-200">{detail.module.documentation.markdown}</pre>
                    </div>
                  ) : (
                    <p className="rounded-lg bg-stone-100 p-4 text-sm text-stone-600 dark:bg-stone-800 dark:text-stone-300">
                      No documentation generated for this module version.
                    </p>
                  )}
                </div>
              ) : (
                <>
                  <div className="rounded-lg border border-blue-200 bg-blue-50 px-4 py-3 text-sm text-blue-800 dark:border-blue-900 dark:bg-blue-950/30 dark:text-blue-300"><strong>Plan-only safety:</strong> Nimbus never runs <code>apply</code>. The temporary workspace and input file are deleted after the run, and input values are removed from returned logs.</div>
                  <div className="rounded-xl border border-stone-200 p-4 dark:border-stone-800">
                    <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
                      <div className="min-w-0 flex-1">
                        <label className="label" htmlFor="marketplace-execution-engine">Execution engine</label>
                        <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">Both OpenTofu and HashiCorp Terraform 1.16.3 are bundled; Terraform is the default. Operators may override Terraform with their own checksum-verified binary via <code>NIMBUS_HASHICORP_TERRAFORM_BIN</code>.</p>
                      </div>
                      <Dropdown id="marketplace-execution-engine" className="sm:w-72" value={engine} onChange={(value) => { setEngine(value); setReport(null); setValidationError('') }} ariaLabel="Module validation execution engine" placeholder="No engine available" options={engineOptions} />
                    </div>
                    {selectedEngine?.available && <p className="mt-3 text-xs text-emerald-700 dark:text-emerald-400"><strong>{selectedEngine.name} {selectedEngine.version}</strong> is available and will be recorded in the validation report.</p>}
                    {engineCatalog.engines.find((candidate) => candidate.id === 'terraform' && !candidate.available) && <p className="mt-2 text-xs text-amber-700 dark:text-amber-400">HashiCorp Terraform is unavailable. The official image bundles it at <code>/opt/nimbus-tools/terraform</code>; custom builds must supply a CLI that identifies itself as Terraform via <code>NIMBUS_HASHICORP_TERRAFORM_BIN</code>.</p>}
                    {engineError && <p className="mt-2 text-xs text-red-700 dark:text-red-400">Could not inspect validation engines: {engineError} <button type="button" className="font-semibold underline" onClick={loadEngines}>Retry</button></p>}
                  </div>
                  <div>
                    <h4 className="font-semibold text-stone-900 dark:text-stone-100">Module inputs</h4>
                    <p className="mt-1 text-xs text-stone-500 dark:text-stone-400">The module itself supplies omitted defaults. Required values stay only in the disposable validation workspace.</p>
                    {requiredInputs.length === 0 ? <p className="mt-3 rounded-lg bg-stone-100 px-3 py-2 text-sm text-stone-600 dark:bg-stone-800 dark:text-stone-300">No required inputs for this version.</p> : <div className="mt-4 space-y-4">{requiredInputs.map((input) => <RequiredInput key={input.name} input={input} value={requiredValues[input.name]} onChange={(value) => setRequiredValues((current) => ({ ...current, [input.name]: value }))} />)}</div>}
                  </div>
                  <div><label htmlFor="marketplace-optional-inputs" className="label">Additional optional inputs (JSON object)</label><textarea id="marketplace-optional-inputs" className="input mt-1 min-h-28 font-mono text-xs" value={additionalJSON} onChange={(event) => setAdditionalJSON(event.target.value)} spellCheck="false" /><p className="mt-1 text-xs text-stone-500">{optionalInputs.length} optional inputs are accepted. Names and JSON types are checked before execution.</p>{optionalInputs.length > 0 && <details className="mt-2 text-xs"><summary className="cursor-pointer font-medium text-stone-600 dark:text-stone-300">Show optional input names and defaults</summary><ul className="scroll-slim mt-2 max-h-44 space-y-1 overflow-auto rounded-lg bg-stone-100 p-3 font-mono dark:bg-stone-800">{optionalInputs.map((input) => <li key={input.name}><span className="text-stone-800 dark:text-stone-200">{input.name}</span><span className="text-stone-400">: {input.type || 'any'}{input.default ? ` = ${input.default}` : ''}</span></li>)}</ul></details>}</div>
                  {validationError && <p className="rounded-lg border border-red-300 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{validationError}</p>}
                  {comparisonError && <p role="alert" className="rounded-lg border border-red-300 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">Comparison failed: {comparisonError}</p>}
                  <div className={`flex flex-col gap-2 ${comparisonsEnabled ? 'sm:flex-row' : ''}`}>
                    <button type="button" className="btn-primary flex-1 justify-center py-3" onClick={validate} disabled={validating || comparing || !selectedEngine?.available || (selected?.custom && !detail.module.official && !untrustedAccepted)}>{validating ? <><RefreshIcon className="h-4 w-4 animate-spin" />Nimbus is validating with {selectedEngine?.name || 'the selected engine'}…</> : <><CheckIcon className="h-4 w-4" />Validate with {selectedEngine?.name || 'an available engine'}</>}</button>
                    {comparisonsEnabled && <button type="button" className="btn-secondary flex-1 justify-center py-3" onClick={compare} disabled={validating || comparing || (selected?.custom && !detail.module.official && !untrustedAccepted)}>{comparing ? <><RefreshIcon className="h-4 w-4 animate-spin" />Comparing both engines…</> : <><BlocksIcon className="h-4 w-4" />Compare OpenTofu & Terraform</>}</button>}
                  </div>
                </>
              )}
            </div>
          )}
        </section>
      </div>

      {detail && !report && <section className="card space-y-3 p-6"><div className="flex items-center justify-between"><h3 className="font-semibold text-stone-900 dark:text-stone-100">Catalog preflight resources</h3><span className="text-xs text-stone-400">Before input evaluation</span></div><ResourceTable compatibility={detail.compatibility} /></section>}
      <ValidationResult report={report} />
      <ComparisonResult report={comparison} />
      <section className="card overflow-hidden">
        <div className="flex flex-wrap items-center gap-3 border-b border-stone-200 px-5 py-4 dark:border-stone-800">
          <div className="min-w-0 flex-1"><h3 className="font-semibold text-stone-900 dark:text-stone-100">Validation history</h3><p className="mt-1 text-xs text-stone-500 dark:text-stone-400">Workspace-scoped, input-free evidence retained for 90 days by default.</p></div>
          <button type="button" className="btn-secondary" onClick={loadHistory} disabled={historyLoading}><RefreshIcon className={`h-4 w-4 ${historyLoading ? 'animate-spin' : ''}`} />Refresh</button>
        </div>
        {historyError ? <p className="m-5 rounded-lg border border-red-300 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">{historyError}</p> : history.length === 0 ? <p className="px-5 py-10 text-center text-sm text-stone-500">{historyLoading ? 'Loading validation history…' : 'No module validations have been recorded in this workspace.'}</p> : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[820px]">
              <thead className="border-b border-stone-200 dark:border-stone-800"><tr><th className="th">Module</th><th className="th">Result</th><th className="th">Engine</th><th className="th">Source digest</th><th className="th text-right">Cost</th><th className="th">Finished</th></tr></thead>
              <tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">
                {history.map((entry) => <tr key={entry.id} className="cursor-pointer hover:bg-stone-50 dark:hover:bg-stone-800/40" onClick={async () => {
                  setValidationError('')
                  try {
                    const response = await api(`/api/v1/marketplace/validations/${encodeURIComponent(entry.id)}`)
                    setReport(response.validation)
                  } catch (error) {
                    setHistoryError(error instanceof Error ? error.message : String(error))
                  }
                }}>
                  <td className="td"><p className="font-medium text-stone-900 dark:text-stone-100">{entry.module_address}</p><p className="font-mono text-xs text-stone-400">v{entry.module_version} · {entry.planned_resources} resources</p></td>
                  <td className="td"><span className={`rounded-full border px-2 py-0.5 text-[11px] font-semibold uppercase ${resultTone[statusTone(entry.status)]}`}>{entry.status}</span><p className="mt-1 text-xs tabular-nums text-stone-500">{entry.compatibility_percentage.toFixed(1)}%</p></td>
                  <td className="td text-xs">{entry.execution_engine === 'terraform' ? 'Terraform' : 'OpenTofu'} {entry.execution_engine_version}</td>
                  <td className="td"><span className="font-mono text-[11px] text-stone-500" title={entry.module_digest}>{entry.module_digest ? `${entry.module_digest.slice(0, 19)}…` : 'Unavailable'}</span></td>
                  <td className="td text-right text-sm tabular-nums">{formatMoney(entry.monthly_usd)}</td>
                  <td className="td text-xs text-stone-500">{new Date(entry.finished_at).toLocaleString()}</td>
                </tr>)}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  )
}
