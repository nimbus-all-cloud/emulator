import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, asArray } from '../../api.js'
import { useAuth } from '../../auth.jsx'
import Dropdown from '../../components/Dropdown.jsx'
import { PlusIcon, TrashIcon } from '../../icons.jsx'

const PROVIDERS = [
  { value: '*', label: 'Any provider' },
  { value: 'oidc', label: 'OpenID Connect' },
  { value: 'saml', label: 'SAML' },
  { value: 'scim', label: 'SCIM' },
]
const ROLES = ['', 'viewer', 'developer', 'admin']

function Status({ enabled, children }) {
  return (
    <span
      className={`rounded-full px-2 py-0.5 text-xs font-medium ${
        enabled
          ? 'bg-emerald-100 text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300'
          : 'bg-stone-100 text-stone-500 dark:bg-stone-800 dark:text-stone-400'
      }`}
    >
      {children}: {enabled ? 'configured' : 'off'}
    </span>
  )
}

export default function Identity() {
  const { enabled, principal, oidc, saml, scim } = useAuth()
  const [mappings, setMappings] = useState([])
  const [workspaces, setWorkspaces] = useState([])
  const [error, setError] = useState('')
  const [message, setMessage] = useState('')
  const [busy, setBusy] = useState(false)
  const [form, setForm] = useState({
    provider: '*',
    group_value: '',
    role: '',
    workspace: '',
    workspace_role: 'viewer',
  })
  const isAdmin = principal?.role === 'admin'
  const origin = useMemo(() => (typeof window === 'undefined' ? '' : window.location.origin), [])

  const load = useCallback(async () => {
    if (!enabled || !isAdmin) return
    setError('')
    try {
      const [mappingData, workspaceData] = await Promise.all([
        api('/api/v1/identity/group-mappings'),
        api('/api/v1/workspaces'),
      ])
      setMappings(asArray(mappingData, 'mappings'))
      setWorkspaces(asArray(workspaceData, 'workspaces'))
    } catch (e) {
      setError(e.message)
    }
  }, [enabled, isAdmin])

  useEffect(() => {
    load()
  }, [load])

  if (!enabled) return null

  const change = (key, value) => {
    setForm((current) => ({
      ...current,
      [key]: value,
      ...(key === 'workspace' && !value ? { workspace_role: 'viewer' } : {}),
    }))
  }

  const create = async (event) => {
    event.preventDefault()
    setBusy(true)
    setError('')
    setMessage('')
    try {
      await api('/api/v1/identity/group-mappings', {
        method: 'POST',
        body: {
          provider: form.provider,
          group_value: form.group_value.trim(),
          role: form.role,
          workspace: form.workspace,
          workspace_role: form.workspace ? form.workspace_role : '',
        },
      })
      setForm((current) => ({ ...current, group_value: '' }))
      setMessage('Directory group mapping created.')
      await load()
    } catch (e) {
      setError(e.message)
    } finally {
      setBusy(false)
    }
  }

  const remove = async (id) => {
    setError('')
    setMessage('')
    try {
      await api(`/api/v1/identity/group-mappings/${encodeURIComponent(id)}`, { method: 'DELETE' })
      setMessage('Directory group mapping removed. Access changes apply on the next request.')
      await load()
    } catch (e) {
      setError(e.message)
    }
  }

  return (
    <div className="card divide-y divide-stone-100 dark:divide-stone-800">
      <div className="p-5">
        <h3 className="font-medium text-stone-900 dark:text-stone-100">Enterprise identity</h3>
        <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
          Federated login, directory provisioning, and dynamic group-to-role authorization. Password accounts use
          Argon2id and legacy hashes upgrade after a successful sign-in.
        </p>
        <div className="mt-3 flex flex-wrap gap-2">
          <Status enabled={oidc}>OIDC</Status>
          <Status enabled={saml}>SAML</Status>
          <Status enabled={scim}>SCIM</Status>
          <Status enabled>Argon2id passwords</Status>
        </div>
        {(saml || scim) && (
          <dl className="mt-3 space-y-1 text-xs text-stone-500 dark:text-stone-400">
            {saml && (
              <div className="flex flex-wrap gap-1">
                <dt className="font-medium text-stone-600 dark:text-stone-300">SAML SP metadata:</dt>
                <dd className="break-all font-mono">{origin}/api/v1/auth/saml/metadata</dd>
              </div>
            )}
            {scim && (
              <div className="flex flex-wrap gap-1">
                <dt className="font-medium text-stone-600 dark:text-stone-300">SCIM base URL:</dt>
                <dd className="break-all font-mono">{origin}/api/v1/scim/v2</dd>
              </div>
            )}
          </dl>
        )}
      </div>

      {!isAdmin ? (
        <div className="p-5 text-sm text-stone-500 dark:text-stone-400">
          An administrator can manage external-directory group mappings here.
        </div>
      ) : (
        <>
          <div className="p-5">
            <h4 className="text-sm font-medium text-stone-900 dark:text-stone-100">Map a directory group</h4>
            <p className="mt-0.5 text-xs text-stone-500 dark:text-stone-400">
              Exact group values can grant a deployment role, a workspace role, or both. Removing a mapping revokes
              its derived access on the next authenticated request.
            </p>
            {error && (
              <div className="mt-3 rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
                {error}
              </div>
            )}
            {message && (
              <div className="mt-3 rounded-lg border border-emerald-300 bg-emerald-50 px-3 py-2 text-sm text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950/30 dark:text-emerald-300">{message}</div>
            )}
            <form onSubmit={create} className="mt-4 grid gap-3 sm:grid-cols-2">
              <div>
                <label className="label" htmlFor="identity-provider">Provider</label>
                <Dropdown id="identity-provider" value={form.provider} options={PROVIDERS} onChange={(value) => change('provider', value)} />
              </div>
              <div>
                <label className="label" htmlFor="identity-group">External group value</label>
                <input id="identity-group" className="input w-full" placeholder="platform-engineers" value={form.group_value} onChange={(e) => change('group_value', e.target.value)} required />
              </div>
              <div>
                <label className="label" htmlFor="identity-role">Deployment role</label>
                <Dropdown
                  id="identity-role"
                  value={form.role}
                  options={ROLES.map((role) => ({ value: role, label: role || 'No deployment role' }))}
                  onChange={(value) => change('role', value)}
                />
              </div>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <label className="label" htmlFor="identity-workspace">Workspace</label>
                  <Dropdown
                    id="identity-workspace"
                    value={form.workspace}
                    options={[
                      { value: '', label: 'No workspace' },
                      ...workspaces.map((workspace) => ({ value: workspace.name, label: workspace.display_name || workspace.name })),
                    ]}
                    onChange={(value) => change('workspace', value)}
                  />
                </div>
                <div>
                  <label className="label" htmlFor="identity-workspace-role">Workspace role</label>
                  <Dropdown
                    id="identity-workspace-role"
                    value={form.workspace_role}
                    options={ROLES.slice(1).map((role) => ({ value: role, label: role }))}
                    onChange={(value) => change('workspace_role', value)}
                    disabled={!form.workspace}
                  />
                </div>
              </div>
              <div className="sm:col-span-2">
                <button type="submit" className="btn-primary" disabled={busy || !form.group_value.trim() || (!form.role && !form.workspace)}>
                  <PlusIcon className="h-4 w-4" />
                  {busy ? 'Creating…' : 'Create mapping'}
                </button>
              </div>
            </form>
          </div>

          <div className="overflow-x-auto p-5">
            <h4 className="mb-3 text-sm font-medium text-stone-900 dark:text-stone-100">Active mappings</h4>
            {mappings.length === 0 ? (
              <p className="text-sm text-stone-500 dark:text-stone-400">No external group mappings yet.</p>
            ) : (
              <table className="w-full min-w-[620px] text-sm">
                <thead>
                  <tr className="text-left text-xs uppercase tracking-wide text-stone-400 dark:text-stone-500">
                    <th className="pb-2 font-medium">Provider</th>
                    <th className="pb-2 font-medium">Group</th>
                    <th className="pb-2 font-medium">Deployment</th>
                    <th className="pb-2 font-medium">Workspace</th>
                    <th className="pb-2" />
                  </tr>
                </thead>
                <tbody className="divide-y divide-stone-100 dark:divide-stone-800">
                  {mappings.map((mapping) => (
                    <tr key={mapping.id}>
                      <td className="py-2 pr-3">{mapping.provider === '*' ? 'any' : mapping.provider}</td>
                      <td className="py-2 pr-3 font-medium text-stone-800 dark:text-stone-200">{mapping.group_value}</td>
                      <td className="py-2 pr-3">{mapping.role || '—'}</td>
                      <td className="py-2 pr-3">{mapping.workspace ? `${mapping.workspace} (${mapping.workspace_role})` : '—'}</td>
                      <td className="py-2 text-right">
                        <button type="button" className="btn-danger px-2 py-1" onClick={() => remove(mapping.id)} aria-label={`Delete mapping for ${mapping.group_value}`}>
                          <TrashIcon className="h-3.5 w-3.5" />
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
          </div>
        </>
      )}
    </div>
  )
}
