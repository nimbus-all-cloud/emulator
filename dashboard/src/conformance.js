export const CONFORMANCE_CURRENT_PATH = '/api/v1/public/conformance/scores'
export const CONFORMANCE_HISTORY_PATH = '/api/v1/public/conformance/scores/history'

export class PublicConformanceError extends Error {
  constructor(status, message) {
    super(message)
    this.status = status
  }
}

export async function fetchPublicJSON(path, fetchImpl = globalThis.fetch) {
  const response = await fetchImpl(path, { headers: { Accept: 'application/json' } })
  let payload = null
  try {
    payload = await response.json()
  } catch {
    payload = null
  }
  if (!response.ok) {
    const message = payload?.error?.message || `Conformance request failed (${response.status})`
    throw new PublicConformanceError(response.status, message)
  }
  return payload
}

export function normalizeScore(value) {
  if (!value || typeof value !== 'object') return null
  const numeric = ['services', 'operations', 'passed', 'failed', 'skipped', 'score']
  if (typeof value.id !== 'string' || typeof value.generated_at !== 'string' || Number.isNaN(Date.parse(value.generated_at))) return null
  if (numeric.some((key) => typeof value[key] !== 'number' || !Number.isFinite(value[key]))) return null
  if (numeric.slice(0, -1).some((key) => value[key] < 0 || !Number.isInteger(value[key]))) return null
  if (value.score < 0 || value.score > 100) return null
  return {
    id: value.id,
    suite: value.suite,
    version: value.version,
    generated_at: value.generated_at,
    services: value.services,
    operations: value.operations,
    passed: value.passed,
    failed: value.failed,
    skipped: value.skipped,
    score: value.score,
  }
}

export function normalizeCurrent(payload) {
  if (!payload || typeof payload !== 'object' || typeof payload.methodology !== 'string') return null
  const score = payload.score === null ? null : normalizeScore(payload.score)
  if (payload.score !== null && !score) return null
  return { score, methodology: payload.methodology }
}

export function normalizeHistory(payload) {
  if (!payload || !Array.isArray(payload.items)) return null
  const items = payload.items.map(normalizeScore)
  if (items.some((item) => !item)) return null
  return {
    items,
    nextCursor: typeof payload.next_cursor === 'string' && payload.next_cursor ? payload.next_cursor : null,
  }
}

export function buildTrendPoints(items, width = 720, height = 220) {
  const ordered = [...items].sort((a, b) => a.generated_at.localeCompare(b.generated_at) || a.id.localeCompare(b.id))
  const padding = 20
  return ordered.map((item, index) => ({
    id: item.id,
    score: item.score,
    x: ordered.length === 1 ? width / 2 : padding + index * ((width - padding * 2) / (ordered.length - 1)),
    y: padding + (100 - item.score) * ((height - padding * 2) / 100),
  }))
}

export function formatScoreTimestamp(value) {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'short' }).format(date)
}
