import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const dashboardRoot = fileURLToPath(new URL('..', import.meta.url))

test('dashboard exposes configured OIDC and SAML login methods', async () => {
  const [auth, login] = await Promise.all([
    readFile(`${dashboardRoot}/src/auth.jsx`, 'utf8'),
    readFile(`${dashboardRoot}/src/pages/Login.jsx`, 'utf8'),
  ])
  assert.match(auth, /saml_configured/)
  assert.match(auth, /scim_configured/)
  assert.match(login, /\/api\/v1\/auth\/oidc\/login/)
  assert.match(login, /\/api\/v1\/auth\/saml\/login/)
})

test('settings owns the enterprise group-mapping surface', async () => {
  const [settings, identity] = await Promise.all([
    readFile(`${dashboardRoot}/src/pages/dashboard/Settings.jsx`, 'utf8'),
    readFile(`${dashboardRoot}/src/pages/dashboard/Identity.jsx`, 'utf8'),
  ])
  assert.match(settings, /<Identity \/>/)
  assert.match(identity, /\/api\/v1\/identity\/group-mappings/)
  assert.match(identity, /\/api\/v1\/auth\/saml\/metadata/)
  assert.match(identity, /\/api\/v1\/scim\/v2/)
  assert.match(identity, /principal\?\.role === 'admin'/)
})
