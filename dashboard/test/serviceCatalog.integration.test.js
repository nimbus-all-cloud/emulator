import assert from 'node:assert/strict'
import test from 'node:test'

import { buildQuickCreateRequest, QUICK_CREATE_SERVICES } from '../src/serviceCatalog.js'

const endpoint = String(process.env.NIMBUS_TEST_ENDPOINT || '').replace(/\/$/, '')

async function callNimbus(service, name) {
  const request = buildQuickCreateRequest(service.id, name)
  const options = { ...request.options, headers: { ...(request.options.headers || {}) } }
  if (options.body && typeof options.body !== 'string') {
    options.body = JSON.stringify(options.body)
    options.headers['Content-Type'] ||= 'application/json'
  }
  const response = await fetch(endpoint + request.path, options)
  const body = await response.text()
  assert.equal(response.ok, true, `${service.id}: ${response.status} ${body}`)
}

test('all dashboard quick-create actions work against Nimbus', { skip: !endpoint }, async () => {
  for (const service of QUICK_CREATE_SERVICES) {
    const name = `qc-${service.provider}-${service.service}`
    await callNimbus(service, name)
  }

  const response = await fetch(`${endpoint}/api/v1/resources`)
  assert.equal(response.ok, true)
  const { resources } = await response.json()
  const persistent = QUICK_CREATE_SERVICES.filter((service) => service.persistent)
  // Azure ARM resources auto-create their parent resource group, so registry
  // rows can outnumber the 24 stateful quick-create actions.
  assert.ok(resources.length >= persistent.length)

  const actualServices = new Set(resources.map((resource) => `${resource.provider}/${resource.service}`))
  const expectedServices = new Set(
    persistent.map((service) => `${service.provider}/${service.resourceService || service.service}`)
  )
  assert.deepEqual(actualServices, expectedServices)

  for (const service of persistent) {
    assert.ok(
      resources.some(
        (resource) =>
          resource.provider === service.provider &&
          resource.service === (service.resourceService || service.service)
      ),
      `missing resource for ${service.id}`
    )
  }
})
