// Auth context (Phase 2). Probes GET /api/v1/auth/config on boot; when the
// server reports auth_enabled the current principal is loaded from
// GET /api/v1/auth/me. When auth is disabled (default) every value is a
// permissive no-op and route guards let everything through.
import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import { api, setAuthToken } from './api.js'

const AuthContext = createContext({
  loading: true,
  enabled: false,
  oidc: false,
  saml: false,
  scim: false,
  user: null,
  principal: null,
  login: async () => {},
  logout: async () => {},
  refresh: async () => {},
})

export function AuthProvider({ children }) {
  const [state, setState] = useState({
    loading: true,
    enabled: false,
    oidc: false,
    saml: false,
    scim: false,
    user: null,
    principal: null,
  })

  const refresh = useCallback(async () => {
    try {
      const cfg = await api('/api/v1/auth/config')
      if (!cfg || !cfg.auth_enabled) {
        setState({ loading: false, enabled: false, oidc: false, saml: false, scim: false, user: null, principal: null })
        return
      }
      let me = null
      try {
        me = await api('/api/v1/auth/me')
      } catch {
        /* not authenticated */
      }
      setState({
        loading: false,
        enabled: true,
        oidc: Boolean(cfg.oidc_configured),
        saml: Boolean(cfg.saml_configured),
        scim: Boolean(cfg.scim_configured),
        user: me?.user || null,
        principal: me?.principal || null,
      })
    } catch {
      // Server without the auth feature (or unreachable): treat as open.
      setState({ loading: false, enabled: false, oidc: false, saml: false, scim: false, user: null, principal: null })
    }
  }, [])

  useEffect(() => {
    refresh()
  }, [refresh])

  const login = useCallback(
    async (username, password) => {
      const res = await api('/api/v1/auth/login', { method: 'POST', body: { username, password } })
      if (res && res.session) setAuthToken(res.session)
      await refresh()
      return res
    },
    [refresh]
  )

  const logout = useCallback(async () => {
    try {
      await api('/api/v1/auth/logout', { method: 'POST' })
    } catch {
      /* already logged out */
    }
    setAuthToken('')
    await refresh()
  }, [refresh])

  const value = useMemo(() => ({ ...state, login, logout, refresh }), [state, login, logout, refresh])
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth() {
  return useContext(AuthContext)
}
