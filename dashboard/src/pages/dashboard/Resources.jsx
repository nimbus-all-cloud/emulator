import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, asArray, prettyJSON, providerLabel, resourceId, PROVIDER_DOT } from '../../api.js'
import { useFeature } from '../../features.jsx'
import { usePolling } from '../../hooks.js'
import Dropdown from '../../components/Dropdown.jsx'
import {
  getSelectedResources,
  reconcileResourceSelection,
  toggleResourceSelection,
  toggleVisibleResourceSelection,
} from '../../resourceSelection.js'
import {
  buildQuickCreateRequest,
  getServiceDefinition,
  QUICK_CREATE_SERVICES,
  SERVICE_GROUPS,
} from '../../serviceCatalog.js'
import { useDashboard } from './DashboardLayout.jsx'
import { PlusIcon, RefreshIcon, SearchIcon, TrashIcon, XIcon } from '../../icons.jsx'

function QuickCreate({ provider, onCreated }) {
  const { t } = useTranslation()
  const groups = useMemo(
    () => (provider === 'all' ? SERVICE_GROUPS : SERVICE_GROUPS.filter((group) => group.provider === provider)),
    [provider]
  )
  const [kind, setKind] = useState('aws/s3')
  const [name, setName] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const selected =
    groups.flatMap((group) => group.services).find((service) => service.id === kind) ||
    groups[0]?.services[0]

  useEffect(() => {
    if (!groups.some((group) => group.services.some((service) => service.id === kind))) {
      setKind(groups[0]?.services[0]?.id || 'aws/s3')
      setName('')
      setError('')
      setNotice('')
    }
  }, [groups, kind])

  const submit = async (e) => {
    e.preventDefault()
    const trimmed = name.trim()
    if (!trimmed) return
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const request = buildQuickCreateRequest(selected.id, trimmed)
      await api(request.path, request.options)
      setName('')
      setNotice(
        selected?.persistent === false
          ? t('resources.requestCompleted', { service: selected.quickLabel })
          : t('resources.created', { service: selected?.quickLabel || t('nav.resources'), name: trimmed })
      )
      onCreated()
    } catch (err) {
      setError(t('resources.creationFailed', { service: selected?.quickLabel || t('nav.resources'), error: err.message }))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="card p-4">
      <form onSubmit={submit} className="flex flex-col gap-3 sm:flex-row sm:items-end">
        <div className="sm:w-72">
          <label className="label" htmlFor="qc-kind">{t('resources.quickCreate')}</label>
          <Dropdown
            id="qc-kind"
            value={kind}
            options={groups.flatMap((group) => group.services.map((service) => ({
              value: service.id,
              label: `${service.quickLabel} (${group.label})`,
              group: `${group.label} · ${t('resources.serviceCount', { count: group.services.length })}`,
            })))}
            onChange={(value) => {
              setKind(value)
              setError('')
              setNotice('')
            }}
          />
        </div>
        <div className="flex-1">
          <label className="label" htmlFor="qc-name">{selected?.fieldLabel || t('common.name')}</label>
          <input
            id="qc-name"
            className="input"
            placeholder={selected?.placeholder || t('resources.resourceName')}
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <button type="submit" className="btn-primary" disabled={busy || !name.trim()}>
          <PlusIcon className="h-4 w-4" />
          {busy ? `${selected?.actionLabel || t('common.create')}…` : selected?.actionLabel || t('common.create')}
        </button>
      </form>
      {error && <p role="alert" className="mt-3 text-sm text-red-600 dark:text-red-400">{error}</p>}
      {notice && <p className="mt-3 text-sm text-emerald-600 dark:text-emerald-400">{notice}</p>}
    </div>
  )
}

export default function Resources() {
  const { t, i18n } = useTranslation()
  const { provider } = useDashboard()
  const quickCreateEnabled = useFeature('dashboard_service_catalog')
  const selectionEnabled = useFeature('dashboard_resource_selection')
  const [resources, setResources] = useState([])
  const [error, setError] = useState('')
  const [service, setService] = useState('')
  const [query, setQuery] = useState('')
  const [detail, setDetail] = useState(null)
  const [detailError, setDetailError] = useState('')
  const [selectedIds, setSelectedIds] = useState(() => new Set())
  const [deleteDialog, setDeleteDialog] = useState(null)
  const [deleting, setDeleting] = useState(false)
  const [notice, setNotice] = useState('')

  useEffect(() => {
    setService('')
    setSelectedIds(new Set())
  }, [provider])

  // Selection is scoped to the current filtered view so changing a filter
  // cannot leave hidden resources queued for a destructive action.
  useEffect(() => setSelectedIds(new Set()), [service, query])

  const load = () => {
    const params = new URLSearchParams()
    if (provider !== 'all') params.set('provider', provider)
    return api(`/api/v1/resources${params.size ? `?${params}` : ''}`)
      .then((data) => {
        const rows = asArray(data)
        setResources(rows)
        setSelectedIds((current) => reconcileResourceSelection(current, rows))
        setError('')
      })
      .catch((e) => setError(e.message))
  }
  usePolling(load, 15000, [provider])

  const serviceGroups = useMemo(
    () => (provider === 'all' ? SERVICE_GROUPS : SERVICE_GROUPS.filter((group) => group.provider === provider)),
    [provider]
  )

  const selectedService = getServiceDefinition(service)

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase()
    return resources
      .filter(
        (r) =>
          !selectedService ||
          (r.provider === selectedService.provider &&
            r.service === (selectedService.resourceService || selectedService.service))
      )
      .filter(
        (r) =>
          !q ||
          [r.name, r.type, r.service, r.region, r.provider]
            .filter(Boolean)
            .some((v) => String(v).toLowerCase().includes(q))
      )
      .sort((a, b) => String(a.provider).localeCompare(String(b.provider)) || String(a.name).localeCompare(String(b.name)))
  }, [resources, selectedService, query])

  const selectedResources = useMemo(
    () => getSelectedResources(resources, selectedIds),
    [resources, selectedIds]
  )
  const selectedVisibleCount = useMemo(
    () => visible.reduce((count, resource) => count + (selectedIds.has(resourceId(resource)) ? 1 : 0), 0),
    [visible, selectedIds]
  )
  const allVisibleSelected = visible.length > 0 && selectedVisibleCount === visible.length
  const selectAllRef = useRef(null)

  useEffect(() => {
    if (selectAllRef.current) {
      selectAllRef.current.indeterminate = selectedVisibleCount > 0 && !allVisibleSelected
    }
  }, [selectedVisibleCount, allVisibleSelected])

  const deleteButtonLabel = (() => {
    if (selectedResources.length === 0) return t('resources.deleteSelected')
    if (!allVisibleSelected) return t('resources.deleteSelectedCount', { count: selectedResources.length })
    if (query.trim() || service) return t('resources.deleteVisible', { count: selectedResources.length })
    if (provider !== 'all') return t('resources.deleteProvider', { provider: providerLabel(provider), count: selectedResources.length })
    return t('resources.deleteAll', { count: selectedResources.length })
  })()

  const openDetail = async (r) => {
    setDetail({ ...r, loading: true })
    setDetailError('')
    try {
      const data = await api(`/api/v1/resources/${encodeURIComponent(resourceId(r))}`)
      setDetail({ ...r, ...data, loading: false })
    } catch {
      // Fall back to the list payload if the detail endpoint is unavailable.
      setDetail({ ...r, loading: false })
      setDetailError(t('resources.detailUnavailable'))
    }
  }

  const doDelete = async () => {
    const targets = deleteDialog?.resources || []
    if (targets.length === 0) return
    const ids = targets.map(resourceId)
    setDeleting(true)
    setError('')
    setNotice('')
    try {
      let deleted = ids
      let failed = []
      if (deleteDialog.mode === 'bulk') {
        const result = await api('/api/v1/resources', { method: 'DELETE', body: { ids } })
        deleted = Array.isArray(result?.deleted) ? result.deleted : []
        failed = Array.isArray(result?.failed) ? result.failed : []
      } else {
        await api(`/api/v1/resources/${encodeURIComponent(ids[0])}`, { method: 'DELETE' })
      }

      setDeleteDialog(null)
      if (detail && deleted.includes(resourceId(detail))) setDetail(null)
      await load()

      if (failed.length > 0) {
        setSelectedIds(new Set(failed.map((item) => item.id).filter(Boolean)))
        const firstFailure = failed[0]
        setError(t('resources.partialDelete', {
          deleted: deleted.length,
          failed: failed.length,
          id: firstFailure.id,
          error: firstFailure.error,
        }))
      } else {
        setSelectedIds(new Set())
        setNotice(t('resources.deleted', { count: deleted.length }))
      }
    } catch (e) {
      setError(e.message)
      setDeleteDialog(null)
    } finally {
      setDeleting(false)
    }
  }

  return (
    <div className="space-y-4">
      {quickCreateEnabled && <QuickCreate provider={provider} onCreated={load} />}

      <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
        <div className="relative flex-1">
          <SearchIcon className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-stone-400" />
          <input
            className="input pl-9"
            placeholder={t('resources.search')}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </div>
        <Dropdown
          className="sm:w-64"
          value={service}
          ariaLabel={t('resources.allServices')}
          options={[
            { value: '', label: t('resources.allServices') },
            ...serviceGroups.flatMap((group) => group.services.map((item) => ({
              value: item.id,
              label: item.quickLabel,
              group: group.label,
            }))),
          ]}
          onChange={setService}
        />
        {selectionEnabled && (
          <button
            type="button"
            className="btn-danger whitespace-nowrap"
            disabled={selectedResources.length === 0}
            onClick={() =>
              setDeleteDialog({ mode: 'bulk', resources: selectedResources, allVisible: allVisibleSelected })
            }
          >
            <TrashIcon className="h-4 w-4" />
            {deleteButtonLabel}
          </button>
        )}
        <button type="button" className="btn-secondary" onClick={load}>
          <RefreshIcon className="h-4 w-4" />
          {t('common.refresh')}
        </button>
      </div>

      {error && (
        <div
          role="alert"
          className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300"
        >
          {error}
        </div>
      )}
      {notice && (
        <div
          role="status"
          className="rounded-lg border border-emerald-300 bg-emerald-50 px-4 py-2 text-sm text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-300"
        >
          {notice}
        </div>
      )}

      <div className="card overflow-x-auto">
        <table className="w-full min-w-[640px]">
          <thead className="border-b border-stone-200 dark:border-stone-800">
            <tr>
              {selectionEnabled && (
                <th className="th w-12">
                  <input
                    ref={selectAllRef}
                    type="checkbox"
                    className="h-4 w-4 cursor-pointer accent-amber-700 disabled:cursor-not-allowed"
                    checked={allVisibleSelected}
                    disabled={visible.length === 0}
                    aria-label={t('resources.selectAll', { count: visible.length })}
                    onChange={(e) => {
                      setSelectedIds((current) =>
                        toggleVisibleResourceSelection(current, visible, e.target.checked)
                      )
                      setNotice('')
                    }}
                  />
                </th>
              )}
              <th className="th">{t('common.name')}</th>
              <th className="th">{t('common.type')}</th>
              <th className="th">{t('common.service')}</th>
              <th className="th">{t('common.region')}</th>
              <th className="th">{t('common.created')}</th>
              <th className="th"><span className="sr-only">{t('common.actions')}</span></th>
            </tr>
          </thead>
          <tbody className="divide-y divide-stone-100 dark:divide-stone-800/60">
            {visible.map((r) => {
              const id = resourceId(r)
              const selected = selectedIds.has(id)
              return (
                <tr
                  key={id}
                  aria-selected={selected}
                  className={`cursor-pointer transition-colors hover:bg-stone-50 dark:hover:bg-stone-800/40 ${
                    selected ? 'bg-amber-50/70 dark:bg-amber-950/20' : ''
                  }`}
                  onClick={() => openDetail(r)}
                >
                  {selectionEnabled && (
                    <td className="td w-12" onClick={(e) => e.stopPropagation()}>
                      <input
                        type="checkbox"
                        className="h-4 w-4 cursor-pointer accent-amber-700"
                        checked={selected}
                        aria-label={t('resources.selectOne', { name: r.name })}
                        onChange={(e) => {
                          setSelectedIds((current) =>
                            toggleResourceSelection(current, id, e.target.checked)
                          )
                          setNotice('')
                        }}
                      />
                    </td>
                  )}
                  <td className="td font-medium text-stone-900 dark:text-stone-100">
                    <span className="mr-2 inline-flex items-center gap-2">
                      <span
                        className={`h-2 w-2 rounded-full ${PROVIDER_DOT[r.provider] || 'bg-stone-400'}`}
                        title={providerLabel(r.provider)}
                      />
                      {r.name}
                    </span>
                  </td>
                  <td className="td text-stone-600 dark:text-stone-400">{r.type}</td>
                  <td className="td text-stone-600 dark:text-stone-400">{r.service}</td>
                  <td className="td text-stone-600 dark:text-stone-400">{r.region || '—'}</td>
                  <td className="td text-stone-500 dark:text-stone-400">
                    {r.created_at ? new Date(r.created_at).toLocaleString(i18n.resolvedLanguage || i18n.language) : '—'}
                  </td>
                  <td className="td text-right">
                    <button
                      type="button"
                      title={t('resources.deleteOne', { name: r.name })}
                      className="rounded-lg p-1.5 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/50 dark:hover:text-red-400"
                      onClick={(e) => {
                        e.stopPropagation()
                        setDeleteDialog({ mode: 'single', resources: [r] })
                      }}
                    >
                      <TrashIcon className="h-4 w-4" />
                    </button>
                  </td>
                </tr>
              )
            })}
            {visible.length === 0 && (
              <tr>
                <td colSpan={7} className="px-4 py-12 text-center text-sm text-stone-500 dark:text-stone-400">
                  {t('resources.empty', { count: QUICK_CREATE_SERVICES.length })}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {/* Detail drawer */}
      {detail && (
        <>
          <div className="fixed inset-0 z-30 bg-stone-950/40" onClick={() => setDetail(null)} aria-hidden="true" />
          <div className="scroll-slim fixed inset-y-0 right-0 z-40 flex w-full max-w-lg flex-col border-l border-stone-200 bg-white shadow-xl dark:border-stone-800 dark:bg-stone-900">
            <div className="flex items-center justify-between border-b border-stone-200 px-5 py-4 dark:border-stone-800">
              <div>
                <p className="text-xs uppercase tracking-wide text-stone-500 dark:text-stone-400">
                  {providerLabel(detail.provider)} / {detail.service} / {detail.type}
                </p>
                <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">{detail.name}</h2>
              </div>
              <button
                type="button"
                className="rounded-lg p-2 text-stone-500 hover:bg-stone-100 dark:hover:bg-stone-800"
                onClick={() => setDetail(null)}
                aria-label={t('resources.closeDetail')}
              >
                <XIcon className="h-5 w-5" />
              </button>
            </div>
            <div className="flex-1 overflow-y-auto p-5">
              {detailError && (
                <p className="mb-3 rounded-lg border border-amber-300 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-300">
                  {detailError}
                </p>
              )}
              <p className="label">{t('resources.attributes')}</p>
              <pre className="scroll-slim overflow-x-auto rounded-lg border border-stone-200 bg-stone-100 p-4 font-mono text-xs leading-5 text-stone-800 dark:border-stone-800 dark:bg-stone-950 dark:text-stone-200">
                {detail.loading ? t('common.loading') : prettyJSON(detail.attributes ?? detail)}
              </pre>
            </div>
            <div className="border-t border-stone-200 p-4 dark:border-stone-800">
              <button
                type="button"
                className="btn-danger w-full justify-center"
                onClick={() => setDeleteDialog({ mode: 'single', resources: [detail] })}
              >
                <TrashIcon className="h-4 w-4" />
                {t('resources.deleteResource')}
              </button>
            </div>
          </div>
        </>
      )}

      {/* Delete confirmation */}
      {deleteDialog && (
        <>
          <div
            className="fixed inset-0 z-50 bg-stone-950/50"
            onClick={() => !deleting && setDeleteDialog(null)}
            aria-hidden="true"
          />
          <div
            role="dialog"
            aria-modal="true"
            aria-labelledby="delete-resources-title"
            className="fixed left-1/2 top-1/2 z-50 w-full max-w-md -translate-x-1/2 -translate-y-1/2 rounded-xl border border-stone-200 bg-white p-6 shadow-xl dark:border-stone-700 dark:bg-stone-900"
          >
            <h3 id="delete-resources-title" className="text-lg font-semibold text-stone-900 dark:text-stone-100">
              {deleteDialog.mode === 'bulk'
                ? deleteDialog.allVisible
                  ? t('resources.deleteAllQuestion', { count: deleteDialog.resources.length })
                  : t('resources.deleteSelectedQuestion', { count: deleteDialog.resources.length })
                : t('resources.deleteQuestion', { name: deleteDialog.resources[0].name })}
            </h3>
            {deleteDialog.mode === 'bulk' ? (
              <p className="mt-2 text-sm text-stone-600 dark:text-stone-400">
                {t('resources.bulkWarning')}
              </p>
            ) : (
              <p className="mt-2 text-sm text-stone-600 dark:text-stone-400">
                {t('resources.singleWarningBefore')} <code className="font-mono text-xs">{resourceId(deleteDialog.resources[0])}</code>{' '}
                {t('resources.singleWarningAfter')}
              </p>
            )}
            <div className="mt-5 flex justify-end gap-2">
              <button type="button" className="btn-secondary" disabled={deleting} onClick={() => setDeleteDialog(null)}>
                {t('common.cancel')}
              </button>
              <button type="button" className="btn-danger" disabled={deleting} onClick={doDelete}>
                {deleting
                  ? t('resources.deleting', { count: deleteDialog.resources.length })
                  : deleteDialog.mode === 'bulk'
                    ? t('resources.deleteCount', { count: deleteDialog.resources.length })
                    : t('common.delete')}
              </button>
            </div>
          </div>
        </>
      )}
    </div>
  )
}
