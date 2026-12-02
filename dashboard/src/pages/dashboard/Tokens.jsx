import { useCallback, useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { api, asArray, getWorkspace } from '../../api.js'
import { useAuth } from '../../auth.jsx'
import CopyButton from '../../components/CopyButton.jsx'
import Dropdown from '../../components/Dropdown.jsx'
import { PlusIcon, TrashIcon } from '../../icons.jsx'

const EXPIRY = [
  { label: 'Never', days: 0 },
  { label: '7 days', days: 7 },
  { label: '30 days', days: 30 },
  { label: '90 days', days: 90 },
]

const ROLES = ['viewer', 'developer', 'admin']

function tokenScopes(value) {
  if (Array.isArray(value)) return value
  if (typeof value !== 'string' || !value) return []
  try {
    const parsed = JSON.parse(value)
    return Array.isArray(parsed) ? parsed : []
  } catch {
    return []
  }
}

// Account + API token management for the Settings page (Phase 2 auth). When
// auth is disabled the section degrades to an informational note.
export default function AccountAndTokens() {
  const { enabled, user, principal, logout } = useAuth()
  const navigate = useNavigate()
  const [tokens, setTokens] = useState([])
  const [error, setError] = useState('')
  const [name, setName] = useState('')
  const [role, setRole] = useState('developer')
  const [workspace, setWorkspace] = useState(getWorkspace)
  const [workspaces, setWorkspaces] = useState([])
  const [serviceScopes, setServiceScopes] = useState('')
  const [days, setDays] = useState(30)
  const [created, setCreated] = useState(null)
  const maxRole = Math.max(0, ROLES.indexOf(principal?.role || 'viewer'))
  const allowedRoles = ROLES.slice(0, maxRole + 1)

  const load = useCallback(async () => {
    try {
      const [tokenData, workspaceData] = await Promise.all([
        api('/api/v1/tokens'),
        api('/api/v1/workspaces'),
      ])
      setTokens(Array.isArray(tokenData?.tokens) ? tokenData.tokens : [])
      const available = asArray(workspaceData, 'workspaces')
      setWorkspaces(available)
      setWorkspace((current) => available.some((item) => item.name === current) ? current : available[0]?.name || 'default')
    } catch (e) {
      setError(e.message)
    }
  }, [])

  useEffect(() => {
    if (enabled && principal) load()
  }, [enabled, principal, load])

  useEffect(() => {
    if (ROLES.indexOf(role) > maxRole) setRole(ROLES[maxRole])
  }, [maxRole, role])

  if (!enabled) {
    return (
      <div className="card p-5">
        <h3 className="font-medium text-stone-900 dark:text-stone-100">API Tokens</h3>
        <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
          Authentication is disabled on this instance, so no tokens are required. Start Nimbus with{' '}
          <code className="rounded bg-stone-100 px-1 dark:bg-stone-800">NIMBUS_AUTH=1</code> (or enable{' '}
          <code className="rounded bg-stone-100 px-1 dark:bg-stone-800">auth_enabled</code> in settings) to manage
          users and API tokens here.
        </p>
      </div>
    )
  }

  const create = async (e) => {
    e.preventDefault()
    setError('')
    setCreated(null)
    try {
      const data = await api('/api/v1/tokens', {
        method: 'POST',
        body: {
          name: name.trim(),
          role,
          workspace,
          service_scopes: serviceScopes.split(',').map((value) => value.trim()).filter(Boolean),
          expires_in_s: days > 0 ? days * 86400 : 0,
        },
      })
      setCreated(data.plaintext)
      setName('')
      setServiceScopes('')
      await load()
    } catch (e2) {
      setError(e2.message)
    }
  }

  const revoke = async (id) => {
    setError('')
    try {
      await api(`/api/v1/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' })
      await load()
    } catch (e) {
      setError(e.message)
    }
  }

  const signOut = async () => {
    await logout()
    navigate('/dashboard', { replace: true }) // guard re-renders Login
  }

  return (
    <div className="card divide-y divide-stone-100 dark:divide-stone-800">
      {/* Account */}
      <div className="flex items-center justify-between gap-4 p-5">
        <div>
          <h3 className="font-medium text-stone-900 dark:text-stone-100">Account</h3>
          <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
            Signed in as{' '}
            <span className="font-medium text-stone-700 dark:text-stone-200">
              {user?.username || principal?.username || 'API token'}
            </span>{' '}
            — role <span className="font-medium text-stone-700 dark:text-stone-200">{principal?.role}</span>
            {principal?.workspace ? `, workspace ${principal.workspace}` : ''}.
          </p>
        </div>
        <button type="button" className="btn-secondary shrink-0" onClick={signOut}>
          Sign out
        </button>
      </div>

      {/* Create token */}
      <div className="p-5">
        <h3 className="font-medium text-stone-900 dark:text-stone-100">API Tokens</h3>
        <p className="mt-0.5 text-sm text-stone-500 dark:text-stone-400">
          Tokens authenticate CLI and CI access (<code className="rounded bg-stone-100 px-1 dark:bg-stone-800">
            Authorization: Bearer nim_…
          </code>
          ). The plaintext is shown exactly once. Every token is bound to one existing workspace and can optionally be
          restricted to provider/service scopes such as <code className="rounded bg-stone-100 px-1 dark:bg-stone-800">aws/s3</code>.
        </p>
        {error && (
          <div className="mt-3 rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
            {error}
          </div>
        )}
        {created && (
          <div className="mt-3 rounded-lg border border-emerald-300 bg-emerald-50 px-3 py-2 dark:border-emerald-900 dark:bg-emerald-950/30">
            <p className="text-sm font-medium text-emerald-700 dark:text-emerald-300">Token created — copy it now, it will not be shown again:</p>
            <div className="mt-2 flex items-center gap-2">
              <code className="min-w-0 flex-1 truncate rounded bg-white px-2 py-1 text-xs dark:bg-stone-900 dark:text-stone-200">
                {created}
              </code>
              <CopyButton text={created} />
            </div>
          </div>
        )}
        <form onSubmit={create} className="mt-4 flex flex-wrap items-end gap-3">
          <div>
            <label className="label" htmlFor="tok-name">
              Name
            </label>
            <input
              id="tok-name"
              className="input w-44"
              placeholder="ci-deploy"
              value={name}
              onChange={(e) => setName(e.target.value)}
              required
            />
          </div>
          <div>
            <label className="label" htmlFor="tok-role">
              Role
            </label>
            <Dropdown
              id="tok-role"
              className="w-32"
              value={role}
              options={allowedRoles.map((item) => ({ value: item, label: item }))}
              onChange={setRole}
            />
          </div>
          <div>
            <label className="label" htmlFor="tok-expiry">
              Expires
            </label>
            <Dropdown
              id="tok-expiry"
              className="w-28"
              value={days}
              options={EXPIRY.map((item) => ({ value: item.days, label: item.label }))}
              onChange={(value) => setDays(Number(value))}
            />
          </div>
          <div>
            <label className="label" htmlFor="tok-ws">
              Workspace
            </label>
            <Dropdown
              id="tok-ws"
              className="w-40"
              value={workspace}
              options={workspaces.map((item) => ({ value: item.name, label: item.display_name || item.name }))}
              onChange={setWorkspace}
            />
          </div>
          <div>
            <label className="label" htmlFor="tok-scopes">
              Service scopes (optional)
            </label>
            <input
              id="tok-scopes"
              className="input w-56 font-mono text-xs"
              placeholder="aws/s3,gcp/pubsub"
              value={serviceScopes}
              onChange={(e) => setServiceScopes(e.target.value)}
            />
          </div>
          <button type="submit" className="btn-primary" disabled={!name.trim() || !workspace}>
            <PlusIcon className="h-4 w-4" />
            Create token
          </button>
        </form>
      </div>

      {/* Token list */}
      <div className="p-5">
        {tokens.length === 0 ? (
          <p className="text-sm text-stone-500 dark:text-stone-400">No tokens yet.</p>
        ) : (
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-xs uppercase tracking-wide text-stone-400 dark:text-stone-500">
                <th className="pb-2 font-medium">Name</th>
                <th className="pb-2 font-medium">Role</th>
                <th className="hidden pb-2 font-medium sm:table-cell">Workspace</th>
                <th className="hidden pb-2 font-medium md:table-cell">Scopes</th>
                <th className="hidden pb-2 font-medium lg:table-cell">Expires</th>
                <th className="hidden pb-2 font-medium lg:table-cell">Last used</th>
                <th className="pb-2" />
              </tr>
            </thead>
            <tbody className="divide-y divide-stone-100 dark:divide-stone-800">
              {tokens.map((t) => (
                <tr key={t.id}>
                  <td className="py-2 pr-3 font-medium text-stone-800 dark:text-stone-200">{t.name}</td>
                  <td className="py-2 pr-3 text-stone-600 dark:text-stone-400">{t.role}</td>
                  <td className="hidden py-2 pr-3 text-stone-600 dark:text-stone-400 sm:table-cell">
                    {t.workspace || '—'}
                  </td>
                  <td className="hidden max-w-48 truncate py-2 pr-3 font-mono text-xs text-stone-600 dark:text-stone-400 md:table-cell">
                    {tokenScopes(t.service_scopes).join(', ') || 'all'}
                  </td>
                  <td className="hidden py-2 pr-3 text-stone-600 dark:text-stone-400 lg:table-cell">
                    {t.expires_at ? new Date(t.expires_at).toLocaleDateString() : 'never'}
                  </td>
                  <td className="hidden py-2 pr-3 text-stone-600 dark:text-stone-400 xl:table-cell">
                    {t.last_used_at ? new Date(t.last_used_at).toLocaleString() : 'never'}
                  </td>
                  <td className="py-2 text-right">
                    <button
                      type="button"
                      className="btn-danger px-2 py-1 text-xs"
                      onClick={() => revoke(t.id)}
                      title="Revoke token"
                    >
                      <TrashIcon className="h-3.5 w-3.5" />
                      Revoke
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  )
}
