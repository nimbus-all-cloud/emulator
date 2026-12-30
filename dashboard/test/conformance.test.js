import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  buildTrendPoints,
  fetchPublicJSON,
  normalizeCurrent,
  normalizeHistory,
} from '../src/conformance.js'

const root = fileURLToPath(new URL('..', import.meta.url))
const sample = {
  id: `sha256:${'a'.repeat(64)}`,
  suite: 'nimbus-conformance',
  version: 'v1',
  generated_at: '2026-12-23T12:00:00.000000000Z',
  services: 2,
  operations: 6,
  passed: 4,
  failed: 1,
  skipped: 1,
  score: 80,
}

test('current public score and methodology normalize without private fields', () => {
  const current = normalizeCurrent({ score: { ...sample, workspace: 'secret', reason: 'private' }, methodology: 'passed / scored' })
  assert.equal(current.score.score, 80)
  assert.equal(current.methodology, 'passed / scored')
  assert.deepEqual(Object.keys(current.score).sort(), ['failed', 'generated_at', 'id', 'operations', 'passed', 'score', 'services', 'skipped', 'suite', 'version'])
  assert.equal(normalizeCurrent({ score: { ...sample, score: 101 }, methodology: 'bad' }), null)
})

test('history normalizes cursor pages and rejects malformed items', () => {
  const history = normalizeHistory({ items: [sample], next_cursor: 'opaque-next' })
  assert.equal(history.items[0].id, sample.id)
  assert.equal(history.nextCursor, 'opaque-next')
  assert.deepEqual(normalizeHistory({ items: [], next_cursor: null }), { items: [], nextCursor: null })
  assert.equal(normalizeHistory({ items: [{ ...sample, generated_at: 'invalid' }] }), null)
})

test('trend uses chronological order and bounded SVG coordinates', () => {
  const older = { ...sample, id: `sha256:${'b'.repeat(64)}`, generated_at: '2026-12-22T12:00:00Z', score: 50 }
  const points = buildTrendPoints([sample, older])
  assert.deepEqual(points.map(({ id }) => id), [older.id, sample.id])
  assert.deepEqual(points.map(({ score }) => score), [50, 80])
  assert.ok(points.every(({ x, y }) => x >= 20 && x <= 700 && y >= 20 && y <= 200))
})

test('public fetch propagates disabled and error responses without auth headers', async () => {
  let options
  await assert.rejects(fetchPublicJSON('/api/v1/public/conformance/scores', async (_path, request) => {
    options = request
    return new Response(JSON.stringify({ error: { message: 'Not found.' } }), { status: 404 })
  }), (error) => error.status === 404 && error.message === 'Not found.')
  assert.deepEqual(options.headers, { Accept: 'application/json' })
  assert.equal(options.headers.Authorization, undefined)
})

test('standalone public route covers current, history, empty, loading and error states', async () => {
  const [app, page] = await Promise.all([
    readFile(`${root}/src/App.jsx`, 'utf8'),
    readFile(`${root}/src/pages/Conformance.jsx`, 'utf8'),
  ])
  assert.match(app, /path="\/conformance" element=\{<Conformance \/>\}/)
  assert.match(page, /CONFORMANCE_CURRENT_PATH/)
  assert.match(page, /CONFORMANCE_HISTORY_PATH/)
  assert.match(page, /Latest score/)
  assert.match(page, /Historical trend/)
  assert.match(page, /Score history/)
  assert.match(page, /No conformance reports have been published/)
  assert.match(page, /No score history yet/)
  assert.match(page, /Loading public conformance scores/)
  assert.match(page, /Scores could not be loaded/)
  assert.match(page, /Public conformance scores are unavailable/)
  assert.match(page, /error\.status === 404/)
  assert.match(page, /role="alert"/)
  assert.match(page, /<caption className="sr-only">/)
  assert.match(page, /scope="col"/)
  assert.match(page, /formatScoreTimestamp/)
  assert.doesNotMatch(page, /DashboardLayout|RequireAuth|useAuth|localStorage|Authorization/)
})
