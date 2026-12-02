import assert from 'node:assert/strict'
import test from 'node:test'

import { api, ApiError } from '../src/api.js'

test('provider requests carry the signed dashboard session and workspace', async () => {
  const originalFetch = globalThis.fetch
  const originalLocalStorage = globalThis.localStorage
  const originalSessionStorage = globalThis.sessionStorage
  const sessionValues = new Map()
  let captured
  globalThis.localStorage = {
    getItem(key) {
      return {
        'nimbus-auth-token': 'signed-dashboard-session',
        'nimbus-workspace': 'team-a',
      }[key] || null
    },
  }
  globalThis.sessionStorage = {
    getItem: (key) => sessionValues.get(key) || null,
    setItem: (key, value) => sessionValues.set(key, value),
  }
  globalThis.fetch = async (path, options) => {
    captured = { path, options }
    return new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } })
  }
  try {
    await api('/gcp/storage/v1/b?project=nimbus-project', {
      method: 'POST',
      body: { name: 'dashboard-bucket' },
    })
    assert.equal(captured.path, '/gcp/storage/v1/b?project=nimbus-project')
    assert.equal(captured.options.headers.Authorization, 'Bearer signed-dashboard-session')
    assert.equal(captured.options.headers['X-Nimbus-Workspace'], 'team-a')
    assert.ok(captured.options.headers['X-Nimbus-Session'])
  } finally {
    globalThis.fetch = originalFetch
    if (originalLocalStorage === undefined) delete globalThis.localStorage
    else globalThis.localStorage = originalLocalStorage
    if (originalSessionStorage === undefined) delete globalThis.sessionStorage
    else globalThis.sessionStorage = originalSessionStorage
  }
})

test('API errors expose JSON guidance and a correlation request ID', async () => {
  const originalFetch = globalThis.fetch
  globalThis.fetch = async () =>
    new Response(
      JSON.stringify({
        error: 'service disabled for workspace',
        hint: 'enable aws/s3 in workspace settings',
      }),
      {
        status: 403,
        headers: {
          'Content-Type': 'application/json',
          'X-Nimbus-Request-ID': 'req_json_failure',
        },
      }
    )
  try {
    await assert.rejects(
      api('/aws/demo', { method: 'PUT' }),
      (error) => {
        assert.ok(error instanceof ApiError)
        assert.equal(error.status, 403)
        assert.equal(error.requestId, 'req_json_failure')
        assert.equal(
          error.message,
          'service disabled for workspace — enable aws/s3 in workspace settings (request req_json_failure)'
        )
        return true
      }
    )
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('API errors extract provider XML messages instead of showing only 401', async () => {
  const originalFetch = globalThis.fetch
  globalThis.fetch = async () =>
    new Response(
      '<Error><Code>Unauthorized</Code><Message>authentication required; sign in again &amp; retry</Message></Error>',
      {
        status: 401,
        headers: {
          'Content-Type': 'application/xml',
          'X-Nimbus-Request-ID': 'req_xml_failure',
        },
      }
    )
  try {
    await assert.rejects(
      api('/aws/demo', { method: 'PUT' }),
      (error) => {
        assert.ok(error instanceof ApiError)
        assert.equal(error.status, 401)
        assert.equal(error.requestId, 'req_xml_failure')
        assert.equal(
          error.message,
          'authentication required; sign in again & retry (request req_xml_failure)'
        )
        return true
      }
    )
  } finally {
    globalThis.fetch = originalFetch
  }
})
