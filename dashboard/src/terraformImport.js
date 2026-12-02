function array(value) {
  return Array.isArray(value) ? value : []
}

function count(value, fallback = 0) {
  const number = Number(value)
  return Number.isFinite(number) && number >= 0 ? number : fallback
}

export function normalizeTerraformValidation(data) {
  const resources = array(data?.resources).map((resource) => ({
    ...resource,
    address: resource?.address || [resource?.type, resource?.name].filter(Boolean).join('.') || 'unknown resource',
    status: ['supported', 'unsupported', 'ignored'].includes(resource?.status)
      ? resource.status
      : resource?.supported
        ? 'supported'
        : 'unsupported',
    instances: count(resource?.instances, 1),
  }))
  const supported = count(data?.supported, resources.filter((resource) => resource.status === 'supported').length)
  const unsupported = count(data?.unsupported, resources.filter((resource) => resource.status === 'unsupported').length)
  const ignored = count(data?.ignored, resources.filter((resource) => resource.status === 'ignored').length)
  const importableInstances = count(
    data?.importable_instances,
    resources
      .filter((resource) => resource.status === 'supported')
      .reduce((total, resource) => total + resource.instances, 0),
  )
  return {
    valid: data?.valid !== false,
    canImport: data?.can_import ?? importableInstances > 0,
    total: count(data?.total, resources.length),
    supported,
    unsupported,
    ignored,
    importableInstances,
    resources,
  }
}

export function normalizeTerraformImportResult(data) {
  const resources = array(data?.resources)
  const skippedResources = array(data?.skipped)
  const logs = array(data?.logs).map((entry) =>
    typeof entry === 'string'
      ? { level: 'info', action: 'log', message: entry }
      : {
          level: entry?.level || 'info',
          action: entry?.action || 'log',
          address: entry?.address || '',
          message: entry?.message || String(entry?.action || 'Import event'),
        },
  )
  return {
    imported: count(data?.imported, resources.length),
    ignored: count(data?.ignored, 0),
    skipped: skippedResources.length || count(data?.skipped, 0),
    skippedResources,
    resources,
    logs,
    validation: data?.validation ? normalizeTerraformValidation(data.validation) : null,
  }
}
