export const SIDEBAR_DESKTOP_QUERY = '(min-width: 1024px)'
export const SIDEBAR_SHORTCUT_LABEL = '⌘B / Ctrl+B'

export function isSidebarToggleShortcut(event) {
  if (!event || event.altKey || event.shiftKey) return false
  return Boolean(event.metaKey || event.ctrlKey) && String(event.key || '').toLowerCase() === 'b'
}

export function isEditableShortcutTarget(target) {
  if (!target) return false
  const tagName = String(target.tagName || '').toLowerCase()
  return Boolean(target.isContentEditable) || ['input', 'textarea', 'select'].includes(tagName)
}

export function isDesktopSidebarViewport() {
  return typeof window !== 'undefined' && window.matchMedia?.(SIDEBAR_DESKTOP_QUERY).matches
}
