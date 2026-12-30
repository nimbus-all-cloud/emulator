// Small fetch helpers shared by every page. The admin API is JSON
// throughout (SPEC §8.3); shapes are normalized defensively because the
// backend may evolve (e.g. bare array vs. { resources: [...] }).

export class ApiError extends Error {
  constructor(status, message, requestId = '') {
    super(message)
    this.status = status
    this.requestId = requestId
  }
}

function decodeXMLText(value) {
  return String(value)
    .replaceAll('&lt;', '<')
    .replaceAll('&gt;', '>')
    .replaceAll('&quot;', '"')
    .replaceAll('&apos;', "'")
    .replaceAll('&amp;', '&')
}

async function responseErrorMessage(res) {
  const fallback = `${res.status} ${res.statusText || 'Request failed'}`
  let text
  try {
    text = await res.text()
  } catch {
    return fallback
  }
  if (!text) return fallback

  try {
    const data = JSON.parse(text)
    if (data && typeof data === 'object') {
      const message = typeof data.error === 'string'
        ? data.error
        : typeof data.error?.message === 'string' ? data.error.message : data.message
      if (typeof message === 'string' && message.trim()) {
        const hint = typeof data.hint === 'string' && data.hint.trim() ? ` — ${data.hint.trim()}` : ''
        return message.trim() + hint
      }
    }
  } catch {
    // Provider protocols such as S3 return structured non-JSON errors.
  }

  const xmlMessage = text.match(/<Message>([\s\S]*?)<\/Message>/i)
  if (xmlMessage?.[1]) {
    return decodeXMLText(xmlMessage[1].trim())
  }
  if ((res.headers.get('Content-Type') || '').toLowerCase().includes('text/plain')) {
    return text.trim().slice(0, 500) || fallback
  }
  return fallback
}

// --- auth (Phase 2) -----------------------------------------------------------
// The session token returned by POST /api/v1/auth/login (or a manually saved
// API token) is kept in localStorage and attached as a Bearer credential to
// every API call. The session cookie is also set by the server; the Bearer
// header makes the SPA robust in cookie-restricted contexts.

const AUTH_TOKEN_KEY = 'nimbus-auth-token'
const WORKSPACE_KEY = 'nimbus-workspace'
const SESSION_KEY = 'nimbus-session'

export function getAuthToken() {
  try {
    return localStorage.getItem(AUTH_TOKEN_KEY) || ''
  } catch {
    return ''
  }
}

export function setAuthToken(token) {
  try {
    if (token) localStorage.setItem(AUTH_TOKEN_KEY, token)
    else localStorage.removeItem(AUTH_TOKEN_KEY)
  } catch {
    /* storage unavailable */
  }
}

export function getWorkspace() {
  try {
    return localStorage.getItem(WORKSPACE_KEY) || 'default'
  } catch {
    return 'default'
  }
}

export function setWorkspace(workspace) {
  const next = workspace || 'default'
  try {
    localStorage.setItem(WORKSPACE_KEY, next)
  } catch {
    /* storage unavailable */
  }
  if (typeof window !== 'undefined') window.dispatchEvent(new CustomEvent('nimbus:workspace', { detail: next }))
}

function getSessionID() {
  try {
    let value = sessionStorage.getItem(SESSION_KEY)
    if (!value) {
      value = typeof crypto !== 'undefined' && crypto.randomUUID ? crypto.randomUUID() : `browser-${Date.now()}`
      sessionStorage.setItem(SESSION_KEY, value)
    }
    return value
  } catch {
    return ''
  }
}

export async function api(path, { method = 'GET', body, headers = {}, raw = false } = {}) {
  const opts = { method, headers: { ...headers } }
  const token = getAuthToken()
  if (token) opts.headers['Authorization'] = `Bearer ${token}`
  opts.headers['X-Nimbus-Workspace'] = opts.headers['X-Nimbus-Workspace'] || getWorkspace()
  const sessionID = getSessionID()
  if (sessionID) opts.headers['X-Nimbus-Session'] = opts.headers['X-Nimbus-Session'] || sessionID
  if (body !== undefined) {
    if (typeof body === 'string') {
      opts.body = body
    } else {
      opts.body = JSON.stringify(body)
      opts.headers['Content-Type'] = opts.headers['Content-Type'] || 'application/json'
    }
  }
  const res = await fetch(path, opts)
  if (!res.ok) {
    // Session expired or revoked mid-use: drop the stored token and reload
    // the dashboard — the route guard then renders the login page. (/login
    // itself is client-side only; the dashboard gateway serves its SPA shell.)
    if (res.status === 401 && !path.startsWith('/api/v1/auth/')) {
      setAuthToken('')
      if (typeof window !== 'undefined' && !window.location.pathname.startsWith('/dashboard')) {
        window.location.assign('/dashboard')
      } else if (typeof window !== 'undefined') {
        window.location.reload()
      }
    }
    const requestId = res.headers.get('X-Nimbus-Request-ID') || ''
    let msg = await responseErrorMessage(res)
    if (requestId) msg += ` (request ${requestId})`
    throw new ApiError(res.status, msg, requestId)
  }
  if (raw) return res
  const ct = res.headers.get('Content-Type') || ''
  if (ct.includes('json')) return res.json()
  return res.text()
}

// Extract an array from common envelope shapes.
export function asArray(data, ...keys) {
  if (Array.isArray(data)) return data
  if (data && typeof data === 'object') {
    for (const k of keys) {
      if (Array.isArray(data[k])) return data[k]
    }
    for (const k of ['resources', 'items', 'services', 'requests', 'links', 'entries', 'results']) {
      if (Array.isArray(data[k])) return data[k]
    }
  }
  return []
}

// Extract a { provider: number } map from common shapes.
export function asProviderMap(data, ...keys) {
  if (data && typeof data === 'object' && !Array.isArray(data)) {
    for (const k of keys) {
      if (data[k] && typeof data[k] === 'object' && !Array.isArray(data[k])) return data[k]
    }
    if ('aws' in data || 'azure' in data || 'gcp' in data) return data
  }
  return {}
}

export function prettyJSON(value) {
  try {
    const parsed = typeof value === 'string' ? JSON.parse(value) : value
    return JSON.stringify(parsed, null, 2)
  } catch {
    return String(value ?? '')
  }
}

export function formatMoney(usd) {
  const n = Number(usd) || 0
  return `$${n.toFixed(2)}`
}

export function providerLabel(p) {
  return { aws: 'AWS', azure: 'Azure', gcp: 'GCP' }[p] || p
}

export const PROVIDER_DOT = {
  aws: 'bg-aws',
  azure: 'bg-azure',
  gcp: 'bg-gcp',
}

export function resourceId(r) {
  return r.id || `${r.provider}/${r.service}/${r.type}/${r.name}`
}
