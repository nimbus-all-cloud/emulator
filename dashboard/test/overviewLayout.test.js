import test from 'node:test'
import assert from 'node:assert/strict'
import {
  DEFAULT_ORDER,
  STORAGE_KEY,
  loadOrder,
  moveCard,
  sanitizeOrder,
  saveOrder,
} from '../src/overviewLayout.js'

const VALID = ['cost', 'services', 'resources']

function memoryStorage(initial = {}) {
  const map = new Map(Object.entries(initial))
  return {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => map.set(k, String(v)),
    removeItem: (k) => map.delete(k),
  }
}

test('default order starts with cost, services, marketplace, workspaces', () => {
  assert.deepEqual(DEFAULT_ORDER.slice(0, 4), ['cost', 'services', 'marketplace', 'workspaces'])
})

test('default order includes all overview cards', () => {
  for (const key of ['resources', 'topology', 'requests', 'observability', 'chaos']) {
    assert.ok(DEFAULT_ORDER.includes(key), `missing ${key}`)
  }
})

test('sanitizeOrder drops unknown keys and appends missing ones', () => {
  assert.deepEqual(sanitizeOrder(['bogus', 'services'], VALID), ['services', 'cost', 'resources'])
})

test('sanitizeOrder falls back to default when nothing valid', () => {
  assert.deepEqual(sanitizeOrder(['bogus'], VALID), DEFAULT_ORDER)
  assert.deepEqual(sanitizeOrder(null, VALID), DEFAULT_ORDER)
})

test('loadOrder reads persisted order from storage', () => {
  const storage = memoryStorage({ [STORAGE_KEY]: JSON.stringify(['resources', 'cost']) })
  assert.deepEqual(loadOrder(storage, VALID), ['resources', 'cost', 'services'])
})

test('loadOrder tolerates corrupt JSON', () => {
  const storage = memoryStorage({ [STORAGE_KEY]: '{nope' })
  assert.deepEqual(loadOrder(storage, VALID), DEFAULT_ORDER)
})

test('saveOrder persists JSON under the storage key', () => {
  const storage = memoryStorage()
  saveOrder(storage, VALID)
  assert.equal(storage.getItem(STORAGE_KEY), JSON.stringify(VALID))
})

test('moveCard repositions a card before the drop target', () => {
  assert.deepEqual(moveCard(VALID, 'resources', 'cost'), ['resources', 'cost', 'services'])
})

test('moveCard is a no-op for same or unknown keys', () => {
  assert.deepEqual(moveCard(VALID, 'cost', 'cost'), VALID)
  assert.deepEqual(moveCard(VALID, 'ghost', 'cost'), VALID)
})
