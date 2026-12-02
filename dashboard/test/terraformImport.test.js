import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { normalizeTerraformImportResult, normalizeTerraformValidation } from '../src/terraformImport.js'

const dashboardRoot = fileURLToPath(new URL('..', import.meta.url))

test('terraform validation normalizes supported, unsupported, and ignored resources', () => {
  const result = normalizeTerraformValidation({
    valid: true,
    can_import: true,
    total: 3,
    supported: 1,
    unsupported: 1,
    ignored: 1,
    importable_instances: 2,
    resources: [
      { address: 'aws_s3_bucket.assets', status: 'supported', supported: true, instances: 2 },
      { type: 'github_repository', name: 'nimbus', status: 'unsupported', instances: 1 },
      { type: 'aws_caller_identity', name: 'current', status: 'ignored', instances: 1 },
    ],
  })

  assert.equal(result.canImport, true)
  assert.equal(result.importableInstances, 2)
  assert.deepEqual(result.resources.map((resource) => resource.status), ['supported', 'unsupported', 'ignored'])
  assert.equal(result.resources[1].address, 'github_repository.nimbus')
})

test('terraform import result converts the skipped resource array into a safe numeric count', () => {
  const result = normalizeTerraformImportResult({
    imported: 1,
    ignored: 0,
    resources: [{ provider: 'aws', service: 's3', type: 'bucket', name: 'assets' }],
    skipped: [{ type: 'github_repository', name: 'nimbus', reason: 'No mapping.' }],
    logs: [{ level: 'warning', action: 'unsupported', message: 'Skipped github_repository.nimbus.' }],
  })

  assert.equal(result.imported, 1)
  assert.equal(result.skipped, 1)
  assert.equal(result.skippedResources.length, 1)
  assert.equal(result.logs[0].level, 'warning')
  assert.equal(typeof result.skipped, 'number')
})

test('terraform dashboard validates before importing and renders import diagnostics', async () => {
  const page = await readFile(`${dashboardRoot}/src/pages/dashboard/Terraform.jsx`, 'utf8')
  assert.match(page, /\/api\/v1\/terraform\/validate/)
  assert.match(page, /Support check/)
  assert.match(page, /Unsupported resources will be skipped/)
  assert.match(page, /Import log/)
  assert.match(page, /normalizeTerraformImportResult/)
})
