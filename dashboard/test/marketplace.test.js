import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import {
  buildValidationVariables,
  canonicalRegistryModuleURL,
  formatDownloads,
  normalizeCatalog,
  normalizeComparisonReport,
  normalizeEngineCatalog,
  normalizeValidationHistory,
  normalizeModuleDetail,
  parseModuleInput,
  statusTone,
} from '../src/marketplace.js'

test('normalizeValidationHistory keeps safe validation entries and numeric summaries', () => {
  const history = normalizeValidationHistory({ validations: [
    { id: 'mkt_one', compatibility_percentage: '87.5', planned_resources: '4', monthly_usd: '12.25' },
    { id: 'invalid', compatibility_percentage: 100 },
  ] })
  assert.equal(history.length, 1)
  assert.equal(history[0].compatibility_percentage, 87.5)
  assert.equal(history[0].planned_resources, 4)
  assert.equal(history[0].monthly_usd, 12.25)
})

test('marketplace catalog fails closed when entries are not official and verified', () => {
  const catalog = normalizeCatalog({
    total: 3,
    modules: [
      { address: 'aws-ia/vpc/aws', official: true, verified: true },
      { address: 'partner/vpc/aws', official: false, verified: true },
      { address: 'unknown/vpc/aws', official: true, verified: false },
    ],
  })
  assert.deepEqual(catalog.modules.map(({ address }) => address), ['aws-ia/vpc/aws'])
  assert.equal(catalog.total, 3)
  assert.equal(catalog.nextOffset, 3)
})

test('module detail normalizes optional Registry arrays', () => {
  const detail = normalizeModuleDetail({ module: { address: 'Azure/aks/azurerm' } })
  assert.deepEqual(detail.module.inputs, [])
  assert.deepEqual(detail.module.outputs, [])
  assert.deepEqual(detail.module.versions, [])
  assert.deepEqual(detail.module.resources, [])
  assert.equal(detail.module.documentation, null)

  const withDocs = normalizeModuleDetail({
    module: {
      address: 'aws-ia/vpc/aws',
      documentation: {
        markdown: '## Requirements',
        format: 'terraform-docs/markdown-table',
        source: 'native-spec',
      },
    },
  })
  assert.equal(withDocs.module.documentation?.format, 'terraform-docs/markdown-table')
})

test('custom module links are rebuilt as canonical exact Registry URLs', () => {
  assert.equal(canonicalRegistryModuleURL({ namespace: 'example', name: 'network', system: 'aws' }, '1.2.3'), 'https://registry.terraform.io/modules/example/network/aws/1.2.3')
  assert.throws(() => canonicalRegistryModuleURL({ namespace: 'example/escape', name: 'network', system: 'aws' }, '1.2.3'), /invalid/)
})

test('execution engine catalog keeps only supported engine identities and availability', () => {
  const catalog = normalizeEngineCatalog({
    default: 'terraform',
    engines: [
      { id: 'opentofu', name: 'OpenTofu', available: true, version: '1.12.6', bundled: true },
      { id: 'terraform', name: 'HashiCorp Terraform', available: false, bring_your_own: true },
      { id: 'shell', name: 'Arbitrary executable', available: true },
    ],
  })
  assert.equal(catalog.default, 'terraform')
  assert.deepEqual(catalog.engines.map(({ id }) => id), ['opentofu', 'terraform'])
  assert.equal(catalog.engines[0].bundled, true)
  assert.equal(catalog.engines[1].available, false)
})

test('comparison responses normalize both engines and deterministic differences', () => {
  const report = normalizeComparisonReport({ comparison: {
    id: 'cmp_one', status: 'different', results: {
      opentofu: { id: 'mkt_tofu', status: 'passed', plan: { add: 1 } },
      terraform: { id: 'mkt_tf', status: 'failed', stages: [{ name: 'plan', status: 'failed', output: 'safe output' }] },
    }, differences: { status: true, plan: true, compatibility: false },
  } })
  assert.equal(report.results.opentofu.execution_engine, 'opentofu')
  assert.deepEqual(report.results.opentofu.stages, [])
  assert.equal(report.results.terraform.stages[0].status, 'failed')
  assert.equal(report.differences.plan, true)
  assert.equal(normalizeComparisonReport({ comparison: { id: 'mkt_wrong', status: 'matched' } }), null)
  assert.equal(normalizeComparisonReport({ comparison: { id: 'cmp_missing', status: 'matched', results: {} } }), null)
})

test('module input conversion preserves Terraform primitive and complex types', () => {
  assert.equal(parseModuleInput({ name: 'name', type: 'string' }, 'demo'), 'demo')
  assert.equal(parseModuleInput({ name: 'count', type: 'number' }, '3'), 3)
  assert.equal(parseModuleInput({ name: 'enabled', type: 'bool' }, 'false'), false)
  assert.deepEqual(parseModuleInput({ name: 'tags', type: 'map(string)' }, '{"env":"test"}'), { env: 'test' })
  assert.throws(() => parseModuleInput({ name: 'tags', type: 'map(string)' }, '{bad'), /valid JSON/)
})

test('validation variables combine required inputs and known optional JSON', () => {
  const inputs = [
    { name: 'name', type: 'string', required: true },
    { name: 'replicas', type: 'number', required: false },
  ]
  assert.deepEqual(buildValidationVariables(inputs, { name: 'demo' }, '{"replicas":2}'), { name: 'demo', replicas: 2 })
  assert.throws(() => buildValidationVariables(inputs, {}, '{}'), /Required module input/)
  assert.throws(() => buildValidationVariables(inputs, { name: 'demo' }, '{"typo":true}'), /Unknown module input/)
  assert.throws(() => buildValidationVariables(inputs, { name: 'demo' }, '[]'), /JSON object/)
})

test('marketplace display helpers are stable', () => {
  assert.equal(formatDownloads(1_250_000), '1.3M')
  assert.equal(formatDownloads(12_500), '12.5K')
  assert.equal(statusTone('incompatible'), 'amber')
})

test('dashboard wires the marketplace route and automatic workflow', async () => {
  const sourceRoot = fileURLToPath(new URL('../src', import.meta.url))
  const [app, layout, page] = await Promise.all([
    readFile(`${sourceRoot}/App.jsx`, 'utf8'),
    readFile(`${sourceRoot}/pages/dashboard/DashboardLayout.jsx`, 'utf8'),
    readFile(`${sourceRoot}/pages/dashboard/Marketplace.jsx`, 'utf8'),
  ])
  assert.match(app, /path="marketplace"/)
  assert.match(layout, /to: 'marketplace'/)
  assert.match(page, /\/api\/v1\/marketplace\/modules/)
  assert.match(page, /\/api\/v1\/marketplace\/validations/)
  assert.match(page, /\/api\/v1\/marketplace\/custom-modules\/resolve/)
  assert.match(page, /\/api\/v1\/marketplace\/engines/)
  assert.match(page, /marketplace-execution-engine/)
  assert.match(page, /NIMBUS_HASHICORP_TERRAFORM_BIN/)
  assert.match(page, /body = \{/)
  assert.match(page, /engine,/)
  assert.match(page, /execution_engine_version/)
  assert.match(page, /Paste a Terraform Registry module link/)
  assert.match(page, /acknowledge_untrusted_code/)
  assert.match(page, /I own or trust this module/)
  assert.match(page, /Trusted catalog entries only/)
  assert.match(page, /Signed catalog/)
  assert.match(page, /Validation history/)
  assert.match(page, /Plan-only safety/)
  assert.match(page, /Load more/)
  assert.match(page, /useFeature\('marketplace_engine_comparison_reports'\)/)
  assert.match(page, /comparisonsEnabled && <button/)
  assert.match(page, /\/api\/v1\/marketplace\/validations\/comparisons/)
  assert.match(page, /Compare OpenTofu & Terraform/)
  assert.match(page, /ComparisonResult report=\{comparison\}/)
  assert.match(page, /Normalized plan comparison/)
  assert.match(page, /Compatibility differs/)
  assert.match(page, /stage\.name\} failed/)
  assert.match(page, /Comparison failed:/)
  assert.match(page, /nimbus-engine-comparison-/)
  assert.doesNotMatch(page, /terraform apply/)
})
