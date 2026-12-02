import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { SERVICE_CATALOG } from '../src/serviceCatalog.js'
import {
  SERVICE_ICON_FILE,
  serviceIconFile,
  serviceIconPath,
} from '../src/serviceIcons.js'

const dashboardRoot = fileURLToPath(new URL('..', import.meta.url))
const sourceRoot = `${dashboardRoot}/src`

test('every registered service has an explicit DataDef icon mapping', () => {
  const serviceIDs = Object.entries(SERVICE_CATALOG)
    .flatMap(([provider, services]) => services.map((service) => `${provider}/${service}`))
    .sort()

  assert.equal(serviceIDs.length, 77)
  assert.deepEqual(Object.keys(SERVICE_ICON_FILE).sort(), serviceIDs)
  for (const serviceID of serviceIDs) {
    assert.match(SERVICE_ICON_FILE[serviceID], /^(aws|azure|gcp)\/[a-z0-9-]+\.svg$/)
  }
  assert.ok(new Set(Object.values(SERVICE_ICON_FILE)).size >= 60)
})

test('all mapped SVG files are bundled locally and contain no active content', async () => {
  const files = [...new Set(Object.values(SERVICE_ICON_FILE))]

  for (const file of files) {
    const svg = await readFile(`${dashboardRoot}/public/service-icons/${file}`, 'utf8')
    assert.match(svg, /<svg\b/i, `${file} is not an SVG`)
    assert.doesNotMatch(svg, /<script\b|javascript:|\son[a-z]+\s*=/i, `${file} contains active content`)
  }
})

test('canonical services and runtime aliases resolve to local official assets', () => {
  assert.equal(serviceIconPath('aws', 's3'), '/service-icons/aws/aws-simple-storage-service.svg')
  assert.equal(serviceIconPath('AWS', ' EKS '), '/service-icons/aws/aws-elastic-kubernetes-service.svg')
  assert.equal(serviceIconPath('azure', 'aks'), '/service-icons/azure/azure-kubernetes-services.svg')
  assert.equal(serviceIconFile('azure', 'network'), SERVICE_ICON_FILE['azure/vnet'])
  assert.equal(serviceIconFile('azure', 'containerregistry'), SERVICE_ICON_FILE['azure/acr'])
  assert.equal(serviceIconPath('gcp', 'gke'), '/service-icons/gcp/gcp-google-kubernetes-engine.svg')
  assert.equal(serviceIconFile('gcp', 'cloudsql'), SERVICE_ICON_FILE['gcp/sql'])
  assert.equal(serviceIconPath('future', 'service'), null)
})

test('Services cards render official images with a safe neutral fallback', async () => {
  const [page, component] = await Promise.all([
    readFile(`${sourceRoot}/pages/dashboard/Services.jsx`, 'utf8'),
    readFile(`${sourceRoot}/components/ServiceIcon.jsx`, 'utf8'),
  ])

  assert.match(page, /<ServiceIcon provider=\{s\.provider\} service=\{s\.service\} \/>/)
  assert.doesNotMatch(page, /PROVIDER_DOT/)
  assert.match(component, /data-service-icon-source=/)
  assert.match(component, /<img/)
  assert.match(component, /object-contain/)
  assert.match(component, /onError=/)
  assert.match(component, /<CloudIcon/)
  assert.match(component, /aria-hidden="true"/)
  assert.doesNotMatch(component, /text-(aws|azure|gcp)/)
})
