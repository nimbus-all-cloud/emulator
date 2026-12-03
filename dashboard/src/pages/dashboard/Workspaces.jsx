import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, asArray, providerLabel, PROVIDER_DOT, setWorkspace as persistWorkspace } from '../../api.js'
import { useAuth } from '../../auth.jsx'
import Dropdown from '../../components/Dropdown.jsx'
import { PlusIcon, RefreshIcon, TrashIcon } from '../../icons.jsx'
import { useDashboard } from './DashboardLayout.jsx'

const EMPTY_CREATE = { name: '', display_name: '', description: '', owner: '' }
const ROLES = ['admin', 'developer', 'viewer']

function Toggle({ enabled, disabled, onChange, label }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={enabled}
      aria-label={label}
      disabled={disabled}
      onClick={onChange}
      className={`relative h-6 w-11 shrink-0 rounded-full transition-colors disabled:opacity-50 ${
        enabled ? 'bg-emerald-500' : 'bg-stone-300 dark:bg-stone-700'
      }`}
    >
      <span
        className={`absolute left-0 top-0.5 h-5 w-5 rounded-full bg-white shadow transition-transform ${
          enabled ? 'translate-x-[22px]' : 'translate-x-0.5'
        }`}
      />
    </button>
  )
}

function workspaceHeaders(name) {
  return { 'X-Nimbus-Workspace': name }
}

export default function Workspaces() {
  const { enabled, principal } = useAuth()
  const { workspace: activeWorkspace } = useDashboard()
  const [items, setItems] = useState([])
  const [selected, setSelected] = useState(activeWorkspace || 'default')
  const [detail, setDetail] = useState(null)
  const [members, setMembers] = useState([])
  const [services, setServices] = useState([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [createOpen, setCreateOpen] = useState(false)
  const [createForm, setCreateForm] = useState(EMPTY_CREATE)
  const [editForm, setEditForm] = useState({ display_name: '', description: '' })
  const [memberForm, setMemberForm] = useState({ username: '', role: 'developer' })
  const [deleteConfirm, setDeleteConfirm] = useState('')

  const selectedSummary = items.find((item) => item.name === selected)
  const canCreate = principal?.role === 'admin'
  const canManage = principal?.role === 'admin' || selectedSummary?.role === 'admin'

  const flash = (value) => {
    setMessage(value)
    setTimeout(() => setMessage(''), 2500)
  }

  const loadList = useCallback(async () => {
    if (!enabled || !principal) {
      setLoading(false)
      return
    }
    try {
      const data = await api('/api/v1/workspaces')
      const next = asArray(data, 'workspaces')
      setItems(next)
      setSelected((current) => (next.some((item) => item.name === current) ? current : next[0]?.name || 'default'))
      setError('')
    } catch (e) {
      setError(e.message)
    } finally {
      setLoading(false)
    }
  }, [enabled, principal])

  const loadSelected = useCallback(async () => {
    if (!enabled || !principal || !selected) return
    try {
      const headers = workspaceHeaders(selected)
      const [workspaceData, memberData, permissionData, catalogData] = await Promise.all([
        api(`/api/v1/workspaces/${encodeURIComponent(selected)}`, { headers }),
        api(`/api/v1/workspaces/${encodeURIComponent(selected)}/members`, { headers }),
        api(`/api/v1/workspaces/${encodeURIComponent(selected)}/services`, { headers }),
        api('/api/v1/services', { headers }),
      ])
      const workspace = workspaceData?.workspace || null
      const overrides = new Map(
        asArray(permissionData, 'services').map((entry) => [`${entry.provider}/${entry.service}`, entry.enabled !== false]),
      )
      setDetail(workspace)
      setEditForm({
        display_name: workspace?.display_name || workspace?.name || '',
        description: workspace?.description || '',
      })
      setMembers(asArray(memberData, 'members'))
      setServices(
        asArray(catalogData, 'services').map((entry) => ({
          provider: entry.provider,
          service: entry.service || entry.name,
          enabled: overrides.get(`${entry.provider}/${entry.service || entry.name}`) ?? true,
          resource_count: entry.resource_count || 0,
        })),
      )
      setError('')
    } catch (e) {
      setError(e.message)
    }
  }, [enabled, principal, selected])

  useEffect(() => {
    loadList()
  }, [loadList])

  useEffect(() => {
    loadSelected()
  }, [loadSelected])

  const notifyWorkspaceListChanged = () => {
    if (typeof window !== 'undefined') window.dispatchEvent(new Event('nimbus:workspaces-changed'))
  }

  const createWorkspace = async (event) => {
    event.preventDefault()
    setError('')
    try {
      const data = await api('/api/v1/workspaces', { method: 'POST', body: createForm })
      const created = data?.workspace
      setCreateForm(EMPTY_CREATE)
      setCreateOpen(false)
      await loadList()
      if (created?.name) setSelected(created.name)
      notifyWorkspaceListChanged()
      flash(`Workspace ${created?.name || ''} created.`)
    } catch (e) {
      setError(e.message)
    }
  }

  const saveWorkspace = async (event) => {
    event.preventDefault()
    setError('')
    try {
      await api(`/api/v1/workspaces/${encodeURIComponent(selected)}`, {
        method: 'PATCH',
        headers: workspaceHeaders(selected),
        body: editForm,
      })
      await Promise.all([loadList(), loadSelected()])
      notifyWorkspaceListChanged()
      flash('Workspace details saved.')
    } catch (e) {
      setError(e.message)
    }
  }

  const deleteWorkspace = async () => {
    setError('')
    try {
      await api(`/api/v1/workspaces/${encodeURIComponent(selected)}`, {
        method: 'DELETE',
        headers: workspaceHeaders(selected),
      })
      const deleted = selected
      setDeleteConfirm('')
      setSelected('default')
      if (activeWorkspace === deleted) persistWorkspace('default')
      await loadList()
      notifyWorkspaceListChanged()
      flash(`Workspace ${deleted} and all of its state were deleted.`)
      if (activeWorkspace === deleted && typeof window !== 'undefined') window.location.assign('/dashboard/workspaces')
    } catch (e) {
      setError(e.message)
    }
  }

  const saveMember = async (event) => {
    event.preventDefault()
    const username = memberForm.username.trim()
    if (!username) return
    setError('')
    try {
      await api(`/api/v1/workspaces/${encodeURIComponent(selected)}/members/${encodeURIComponent(username)}`, {
        method: 'PUT',
        headers: workspaceHeaders(selected),
        body: { role: memberForm.role },
      })
      setMemberForm({ username: '', role: 'developer' })
      await loadSelected()
      flash(`Member ${username} saved.`)
    } catch (e) {
      setError(e.message)
    }
  }

  const removeMember = async (username) => {
    setError('')
    try {
      await api(`/api/v1/workspaces/${encodeURIComponent(selected)}/members/${encodeURIComponent(username)}`, {
        method: 'DELETE',
        headers: workspaceHeaders(selected),
      })
      await loadSelected()
      flash(`Member ${username} removed.`)
    } catch (e) {
      setError(e.message)
    }
  }

  const toggleService = async (entry) => {
    const next = !entry.enabled
    setServices((current) =>
      current.map((candidate) =>
        candidate.provider === entry.provider && candidate.service === entry.service
          ? { ...candidate, enabled: next }
          : candidate,
      ),
    )
    try {
      await api(
        `/api/v1/workspaces/${encodeURIComponent(selected)}/services/${entry.provider}/${entry.service}`,
        { method: 'PUT', headers: workspaceHeaders(selected), body: { enabled: next } },
      )
    } catch (e) {
      setError(e.message)
      loadSelected()
    }
  }

  const groupedServices = useMemo(
    () =>
      ['aws', 'azure', 'gcp'].map((provider) => ({
        provider,
        items: services.filter((entry) => entry.provider === provider),
      })),
    [services],
  )

  if (!enabled) {
    return (
      <div className="card max-w-2xl p-6">
        <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">Workspaces require authentication</h2>
        <p className="mt-2 text-sm text-stone-600 dark:text-stone-400">
          Set <code className="font-mono">NIMBUS_AUTH=1</code> to enable named workspaces, memberships, scoped tokens,
          and service permissions. With auth off, Nimbus continues in the backward-compatible default workspace.
        </p>
      </div>
    )
  }

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-3">
        <div>
          <h2 className="text-lg font-semibold text-stone-900 dark:text-stone-100">Workspaces</h2>
          <p className="text-sm text-stone-500 dark:text-stone-400">
            Isolated provider state, clocks, audit evidence, pods, and API tokens.
          </p>
        </div>
        <button type="button" className="btn-secondary ml-auto" onClick={() => Promise.all([loadList(), loadSelected()])}>
          <RefreshIcon className="h-4 w-4" />
          Refresh
        </button>
        {canCreate && (
          <button type="button" className="btn-primary" onClick={() => setCreateOpen((open) => !open)}>
            <PlusIcon className="h-4 w-4" />
            New workspace
          </button>
        )}
      </div>

      {message && <div className="rounded-lg border border-emerald-300 bg-emerald-50 px-4 py-2 text-sm text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300">{message}</div>}
      {error && (
        <div className="rounded-lg border border-red-300 bg-red-50 px-4 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
          {error}
        </div>
      )}

      {createOpen && canCreate && (
        <form onSubmit={createWorkspace} className="card p-5">
          <h3 className="font-medium text-stone-900 dark:text-stone-100">Create workspace</h3>
          <div className="mt-4 grid gap-3 md:grid-cols-2">
            <div>
              <label className="label" htmlFor="workspace-name">Name</label>
              <input id="workspace-name" required pattern="[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?" className="input font-mono" placeholder="payments-ci" value={createForm.name} onChange={(e) => setCreateForm({ ...createForm, name: e.target.value.toLowerCase() })} />
            </div>
            <div>
              <label className="label" htmlFor="workspace-display">Display name</label>
              <input id="workspace-display" className="input" placeholder="Payments CI" value={createForm.display_name} onChange={(e) => setCreateForm({ ...createForm, display_name: e.target.value })} />
            </div>
            <div>
              <label className="label" htmlFor="workspace-owner">Owner username</label>
              <input id="workspace-owner" className="input" placeholder={principal?.username || 'admin'} value={createForm.owner} onChange={(e) => setCreateForm({ ...createForm, owner: e.target.value })} />
            </div>
            <div>
              <label className="label" htmlFor="workspace-description">Description</label>
              <input id="workspace-description" className="input" placeholder="Team or pipeline purpose" value={createForm.description} onChange={(e) => setCreateForm({ ...createForm, description: e.target.value })} />
            </div>
          </div>
          <div className="mt-4 flex justify-end gap-2">
            <button type="button" className="btn-secondary" onClick={() => setCreateOpen(false)}>Cancel</button>
            <button type="submit" className="btn-primary">Create</button>
          </div>
        </form>
      )}

      <div className="grid gap-5 lg:grid-cols-[260px_minmax(0,1fr)]">
        <aside className="card h-fit overflow-hidden">
          <div className="border-b border-stone-100 px-4 py-3 text-xs font-semibold uppercase tracking-wide text-stone-500 dark:border-stone-800 dark:text-stone-400">
            Available workspaces
          </div>
          {loading && <p className="px-4 py-5 text-sm text-stone-500">Loading…</p>}
          {!loading && items.length === 0 && <p className="px-4 py-5 text-sm text-stone-500">No workspaces available.</p>}
          <div className="divide-y divide-stone-100 dark:divide-stone-800">
            {items.map((item) => (
              <button key={item.name} type="button" onClick={() => setSelected(item.name)} className={`w-full px-4 py-3 text-left transition-colors ${selected === item.name ? 'bg-amber-50 dark:bg-amber-950/40' : 'hover:bg-stone-50 dark:hover:bg-stone-800/60'}`}>
                <span className="block truncate text-sm font-medium text-stone-900 dark:text-stone-100">{item.display_name || item.name}</span>
                <span className="mt-0.5 flex items-center gap-2 text-xs text-stone-500 dark:text-stone-400">
                  <code>{item.name}</code>
                  {item.name === activeWorkspace && <span className="rounded-full bg-emerald-500/10 px-1.5 py-0.5 text-emerald-600 dark:text-emerald-400">active</span>}
                  {item.role && <span>{item.role}</span>}
                </span>
              </button>
            ))}
          </div>
        </aside>

        {detail && (
          <div className="min-w-0 space-y-5">
            <form onSubmit={saveWorkspace} className="card p-5">
              <div className="flex flex-wrap items-start gap-3">
                <div>
                  <h3 className="font-semibold text-stone-900 dark:text-stone-100">{detail.display_name || detail.name}</h3>
                  <p className="font-mono text-xs text-stone-500">{detail.name}</p>
                </div>
                {selected !== activeWorkspace && (
                  <button type="button" className="btn-secondary ml-auto" onClick={() => {
                    persistWorkspace(selected)
                    window.location.assign('/dashboard/resources')
                  }}>Use workspace</button>
                )}
              </div>
              <div className="mt-4 grid gap-3 md:grid-cols-2">
                <div>
                  <label className="label" htmlFor="workspace-edit-display">Display name</label>
                  <input id="workspace-edit-display" className="input" disabled={!canManage} value={editForm.display_name} onChange={(e) => setEditForm({ ...editForm, display_name: e.target.value })} />
                </div>
                <div>
                  <label className="label" htmlFor="workspace-edit-description">Description</label>
                  <input id="workspace-edit-description" className="input" disabled={!canManage} value={editForm.description} onChange={(e) => setEditForm({ ...editForm, description: e.target.value })} />
                </div>
              </div>
              {canManage && <div className="mt-4 flex justify-end"><button type="submit" className="btn-primary">Save details</button></div>}
            </form>

            <section className="card overflow-hidden">
              <div className="border-b border-stone-100 p-5 dark:border-stone-800">
                <h3 className="font-semibold text-stone-900 dark:text-stone-100">Members</h3>
                <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">Workspace roles can only reduce a user’s global role.</p>
                {canManage && (
                  <form onSubmit={saveMember} className="mt-4 flex flex-col gap-2 sm:flex-row">
                    <input className="input" aria-label="Member username" placeholder="Existing username" value={memberForm.username} onChange={(e) => setMemberForm({ ...memberForm, username: e.target.value })} />
                    <Dropdown className="sm:w-40" ariaLabel="Member role" value={memberForm.role} options={ROLES.map((role) => ({ value: role, label: role }))} onChange={(value) => setMemberForm({ ...memberForm, role: value })} />
                    <button type="submit" className="btn-secondary shrink-0">Add or update</button>
                  </form>
                )}
              </div>
              <div className="overflow-x-auto">
                <table className="w-full min-w-[480px]">
                  <thead><tr><th className="th">Username</th><th className="th">Role</th><th className="th">Updated</th><th className="th"><span className="sr-only">Actions</span></th></tr></thead>
                  <tbody className="divide-y divide-stone-100 dark:divide-stone-800">
                    {members.length === 0 && <tr><td colSpan="4" className="px-4 py-8 text-center text-sm text-stone-500">No explicit members.</td></tr>}
                    {members.map((member) => (
                      <tr key={member.username}>
                        <td className="td font-medium">{member.username}</td>
                        <td className="td"><span className="rounded-full bg-stone-100 px-2 py-1 text-xs dark:bg-stone-800">{member.role}</span></td>
                        <td className="td text-xs text-stone-500">{member.updated_at ? new Date(member.updated_at).toLocaleString() : '—'}</td>
                        <td className="td text-right">{canManage && <button type="button" className="rounded p-1.5 text-stone-400 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/40" onClick={() => removeMember(member.username)} aria-label={`Remove ${member.username}`}><TrashIcon className="h-4 w-4" /></button>}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>

            <section className="card p-5">
              <h3 className="font-semibold text-stone-900 dark:text-stone-100">Service permissions</h3>
              <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">Controls which provider services workspace-bound tokens may call. Emulator availability remains on the Services page.</p>
              <div className="mt-4 space-y-5">
                {groupedServices.map((group) => (
                  <div key={group.provider}>
                    <div className="mb-2 flex items-center gap-2">
                      <span className={`h-2.5 w-2.5 rounded-full ${PROVIDER_DOT[group.provider] || 'bg-stone-400'}`} />
                      <h4 className="text-sm font-semibold text-stone-800 dark:text-stone-200">{providerLabel(group.provider)}</h4>
                    </div>
                    <div className="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
                      {group.items.map((entry) => (
                        <div key={`${entry.provider}/${entry.service}`} className="flex items-center justify-between gap-3 rounded-lg border border-stone-200 px-3 py-2 dark:border-stone-800">
                          <div className="min-w-0"><span className="block truncate text-sm font-medium">{entry.service}</span>{entry.resource_count > 0 && <span className="text-xs text-stone-500">{entry.resource_count} resources</span>}</div>
                          <Toggle enabled={entry.enabled} disabled={!canManage} onChange={() => toggleService(entry)} label={`${entry.provider} ${entry.service} access`} />
                        </div>
                      ))}
                    </div>
                  </div>
                ))}
              </div>
            </section>

            {canManage && detail.name !== 'default' && (
              <section className="card border-red-200 p-5 dark:border-red-950">
                <h3 className="font-semibold text-red-700 dark:text-red-400">Delete workspace</h3>
                <p className="mt-1 text-sm text-stone-600 dark:text-stone-400">Permanently deletes all provider resources, pods, chaos configuration, requests, audit entries, and tokens in this workspace.</p>
                <div className="mt-4 flex flex-col gap-2 sm:flex-row sm:items-end">
                  <div className="flex-1"><label className="label" htmlFor="workspace-delete-confirm">Type {detail.name} to confirm</label><input id="workspace-delete-confirm" className="input font-mono" value={deleteConfirm} onChange={(e) => setDeleteConfirm(e.target.value)} /></div>
                  <button type="button" className="btn-danger shrink-0" disabled={deleteConfirm !== detail.name} onClick={deleteWorkspace}><TrashIcon className="h-4 w-4" />Delete workspace</button>
                </div>
              </section>
            )}
          </div>
        )}
      </div>
    </div>
  )
}
