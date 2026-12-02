import { useState } from 'react'
import { Navigate, useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useAuth } from '../auth.jsx'
import LanguageSwitcher from '../components/LanguageSwitcher.jsx'
import ThemeToggle from '../components/ThemeToggle.jsx'
import { CloudIcon, ShieldIcon } from '../icons.jsx'

// Login gate (Phase 2 auth). Rendered only when the server has auth enabled;
// when auth is disabled this page redirects straight to the dashboard.
export default function Login() {
  const { t } = useTranslation()
  const { loading, enabled, oidc, saml, principal, login } = useAuth()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const navigate = useNavigate()
  const location = useLocation()
  const from = location.state?.from?.pathname || '/dashboard'

  if (!loading && (!enabled || principal)) {
    return <Navigate to={from} replace />
  }

  const submit = async (e) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await login(username.trim(), password)
      navigate(from, { replace: true })
    } catch (err) {
      setError(err.message || t('login.failed'))
      setBusy(false)
    }
  }

  return (
    <div className="relative flex min-h-screen items-center justify-center bg-stone-50 px-6 dark:bg-stone-950">
      <div className="absolute right-4 top-4 flex items-center gap-2 sm:right-6 sm:top-6">
        <LanguageSwitcher />
        <ThemeToggle />
      </div>
      <div className="w-full max-w-sm">
        <div className="flex flex-col items-center text-center">
          <CloudIcon className="h-10 w-10 text-amber-700 dark:text-amber-500" />
          <h1 className="mt-3 text-xl font-semibold text-stone-900 dark:text-stone-50">{t('login.title')}</h1>
          <p className="mt-1 text-sm text-stone-500 dark:text-stone-400">
            {t('login.subtitle')}
          </p>
        </div>

        <form onSubmit={submit} className="card mt-6 space-y-4 p-6">
          {error && (
            <div className="rounded-lg border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-700 dark:border-red-900 dark:bg-red-950/40 dark:text-red-300">
              {error}
            </div>
          )}
          <div>
            <label htmlFor="login-username" className="label">
              {t('login.username')}
            </label>
            <input
              id="login-username"
              className="input w-full"
              autoComplete="username"
              autoFocus
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
          </div>
          <div>
            <label htmlFor="login-password" className="label">
              {t('login.password')}
            </label>
            <input
              id="login-password"
              type="password"
              className="input w-full"
              autoComplete="current-password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>
          <button type="submit" className="btn-primary w-full justify-center" disabled={busy || !username || !password}>
            {busy ? t('login.signingIn') : t('login.signIn')}
          </button>
          {(oidc || saml) && (
            <>
              <div className="flex items-center gap-3 text-xs text-stone-400 dark:text-stone-500">
                <span className="h-px flex-1 bg-stone-200 dark:bg-stone-800" />
                {t('login.or')}
                <span className="h-px flex-1 bg-stone-200 dark:bg-stone-800" />
              </div>
              {oidc && (
                <a href="/api/v1/auth/oidc/login" className="btn-secondary w-full justify-center">
                  <ShieldIcon className="h-4 w-4" />
                  {t('login.oidc')}
                </a>
              )}
              {saml && (
                <a href="/api/v1/auth/saml/login" className="btn-secondary w-full justify-center">
                  <ShieldIcon className="h-4 w-4" />
                  {t('login.saml')}
                </a>
              )}
            </>
          )}
        </form>
      </div>
    </div>
  )
}
