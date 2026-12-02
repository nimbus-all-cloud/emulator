export const STORAGE_KEY = 'nimbus.overview.cardOrder'

export const DEFAULT_ORDER = [
  'cost',
  'services',
  'marketplace',
  'workspaces',
  'resources',
  'topology',
  'requests',
  'observability',
  'chaos',
  'governance',
  'fidelity',
  'sessions',
  'terraform',
  'settings',
]

export function sanitizeOrder(saved, validKeys, fallback = DEFAULT_ORDER) {
  const valid = new Set(validKeys)
  const kept = Array.isArray(saved) ? saved.filter((key) => valid.has(key)) : []
  if (kept.length === 0) return [...fallback]
  for (const key of validKeys) {
    if (!kept.includes(key)) kept.push(key)
  }
  return kept
}

export function loadOrder(storage, validKeys) {
  if (!storage) return sanitizeOrder(null, validKeys)
  try {
    return sanitizeOrder(JSON.parse(storage.getItem(STORAGE_KEY)), validKeys)
  } catch {
    return sanitizeOrder(null, validKeys)
  }
}

export function saveOrder(storage, order) {
  if (!storage) return
  try {
    storage.setItem(STORAGE_KEY, JSON.stringify(order))
  } catch {
    // storage unavailable (private mode, quota) — keep in-memory order only
  }
}

export function moveCard(order, fromKey, toKey) {
  if (fromKey === toKey) return order
  const from = order.indexOf(fromKey)
  const to = order.indexOf(toKey)
  if (from === -1 || to === -1) return order
  const next = [...order]
  next.splice(to, 0, next.splice(from, 1)[0])
  return next
}
