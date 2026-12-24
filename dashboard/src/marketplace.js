export function normalizeCatalog(data) {
  const modules = Array.isArray(data?.modules) ? data.modules : []
  const offset = Number(data?.offset) || 0
  return {
    modules: modules.filter((module) => (module?.official === true && module?.verified === true) || module?.catalog_trusted === true),
    total: Number(data?.total) || 0,
    limit: Number(data?.limit) || 24,
    offset,
    nextOffset: offset + modules.length,
    stale: Boolean(data?.stale),
    source: data?.source || 'https://registry.terraform.io/v1/modules',
  }
}

export function normalizeModuleDetail(data) {
  const module = data?.module || {}
  return {
    module: {
      ...module,
      versions: Array.isArray(module.versions) ? module.versions : [],
      inputs: Array.isArray(module.inputs) ? module.inputs : [],
      outputs: Array.isArray(module.outputs) ? module.outputs : [],
      resources: Array.isArray(module.resources) ? module.resources : [],
      provider_dependencies: Array.isArray(module.provider_dependencies) ? module.provider_dependencies : [],
      documentation: module.documentation && typeof module.documentation.markdown === 'string'
        ? module.documentation
        : null,
    },
    compatibility: data?.compatibility || null,
    cost: data?.cost || null,
    source: data?.source || 'curated_catalog',
    warnings: Array.isArray(data?.warnings) ? data.warnings : [],
  }
}

export function normalizeEngineCatalog(data) {
  const allowed = new Set(['opentofu', 'terraform'])
  const engines = (Array.isArray(data?.engines) ? data.engines : [])
    .filter((engine) => allowed.has(engine?.id))
    .map((engine) => ({
      ...engine,
      available: engine.available === true,
      default: engine.default === true,
      bundled: engine.bundled === true,
      bring_your_own: engine.bring_your_own === true,
    }))
  const requestedDefault = allowed.has(data?.default) ? data.default : 'terraform'
  return { default: requestedDefault, engines }
}

export function normalizeValidationHistory(data) {
  return (Array.isArray(data?.validations) ? data.validations : [])
    .filter((entry) => typeof entry?.id === 'string' && entry.id.startsWith('mkt_'))
    .map((entry) => ({
      ...entry,
      compatibility_percentage: Number(entry.compatibility_percentage) || 0,
      planned_resources: Number(entry.planned_resources) || 0,
      monthly_usd: Number(entry.monthly_usd) || 0,
    }))
}

export function normalizeComparisonReport(data) {
  const report = data?.comparison
  if (!report || typeof report.id !== 'string' || !report.id.startsWith('cmp_')) return null
  if (!['matched', 'different', 'failed'].includes(report.status)) return null
  const result = (engine) => {
    const value = report.results?.[engine]
    if (!value || typeof value !== 'object') return null
    return {
      ...value,
      execution_engine: engine,
      stages: Array.isArray(value.stages) ? value.stages : [],
      logs: Array.isArray(value.logs) ? value.logs : [],
      warnings: Array.isArray(value.warnings) ? value.warnings : [],
      plan: value.plan && typeof value.plan === 'object' ? value.plan : {},
      compatibility: value.compatibility && typeof value.compatibility === 'object' ? value.compatibility : {},
    }
  }
  const opentofu = result('opentofu')
  const terraform = result('terraform')
  if (!opentofu || !terraform) return null
  return {
    ...report,
    results: { opentofu, terraform },
    differences: {
      status: report.differences?.status === true,
      plan: report.differences?.plan === true,
      compatibility: report.differences?.compatibility === true,
    },
  }
}

export function canonicalRegistryModuleURL(module, version = module?.version) {
  const namespace = String(module?.namespace || '')
  const name = String(module?.name || '')
  const system = String(module?.system || '')
  const selectedVersion = String(version || '')
  if (![namespace, name, system, selectedVersion].every((segment) => /^[A-Za-z0-9_-]+(?:[.+-][A-Za-z0-9_-]+)*$/.test(segment))) {
    throw new Error('The Registry module identity or version is invalid.')
  }
  return `https://registry.terraform.io/modules/${namespace}/${name}/${system}/${selectedVersion}`
}

export function parseModuleInput(input, raw) {
  const type = String(input?.type || '').trim()
  if (type === 'string' || type === '') return String(raw)
  if (type === 'number') {
    const value = Number(raw)
    if (!Number.isFinite(value)) throw new Error(`${input.name} must be a number`)
    return value
  }
  if (type === 'bool') {
    if (raw === true || raw === 'true') return true
    if (raw === false || raw === 'false') return false
    throw new Error(`${input.name} must be true or false`)
  }
  try {
    return JSON.parse(raw)
  } catch {
    throw new Error(`${input.name} must be valid JSON for Terraform type ${type}`)
  }
}

export function buildValidationVariables(inputs, requiredValues, additionalJSON) {
  let additional = {}
  const text = String(additionalJSON || '').trim()
  if (text) {
    try {
      additional = JSON.parse(text)
    } catch {
      throw new Error('Additional variables must be a valid JSON object.')
    }
    if (!additional || Array.isArray(additional) || typeof additional !== 'object') {
      throw new Error('Additional variables must be a JSON object.')
    }
  }
  const definitions = new Map((inputs || []).map((input) => [input.name, input]))
  const unknown = Object.keys(additional).find((name) => !definitions.has(name))
  if (unknown) throw new Error(`Unknown module input: ${unknown}`)

  const variables = { ...additional }
  for (const input of inputs || []) {
    if (!input.required) continue
    const raw = requiredValues?.[input.name]
    if (raw === undefined || raw === '') throw new Error(`Required module input is missing: ${input.name}`)
    variables[input.name] = parseModuleInput(input, raw)
  }
  return variables
}

export function formatDownloads(value) {
  const number = Number(value) || 0
  if (number >= 1_000_000) return `${(number / 1_000_000).toFixed(number >= 10_000_000 ? 0 : 1)}M`
  if (number >= 1_000) return `${(number / 1_000).toFixed(number >= 100_000 ? 0 : 1)}K`
  return String(number)
}

export function statusTone(status) {
  switch (status) {
    case 'passed': return 'emerald'
    case 'incompatible': return 'amber'
    case 'failed': return 'red'
    default: return 'stone'
  }
}
