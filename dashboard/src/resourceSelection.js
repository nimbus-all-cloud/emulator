import { resourceId } from './api.js'

// Selection helpers stay immutable so React can reliably detect checkbox and
// select-all state changes. They are kept outside the JSX component to make
// the bulk-selection behavior independently testable.
export function toggleResourceSelection(selection, id, checked) {
  const next = new Set(selection)
  if (checked) next.add(id)
  else next.delete(id)
  return next
}

export function toggleVisibleResourceSelection(selection, resources, checked) {
  const next = new Set(selection)
  for (const resource of resources) {
    const id = resourceId(resource)
    if (checked) next.add(id)
    else next.delete(id)
  }
  return next
}

export function reconcileResourceSelection(selection, resources) {
  const available = new Set(resources.map(resourceId))
  return new Set([...selection].filter((id) => available.has(id)))
}

export function getSelectedResources(resources, selection) {
  return resources.filter((resource) => selection.has(resourceId(resource)))
}
