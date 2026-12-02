import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { isEditableShortcutTarget, isSidebarToggleShortcut } from '../src/sidebar.js'

const layoutPath = fileURLToPath(new URL('../src/pages/dashboard/DashboardLayout.jsx', import.meta.url))

test('Ctrl+B and Command+B toggle the sidebar without overriding edited fields', () => {
  assert.equal(isSidebarToggleShortcut({ key: 'b', ctrlKey: true }), true)
  assert.equal(isSidebarToggleShortcut({ key: 'B', metaKey: true }), true)
  assert.equal(isSidebarToggleShortcut({ key: 'b', ctrlKey: true, shiftKey: true }), false)
  assert.equal(isSidebarToggleShortcut({ key: 'b', metaKey: true, altKey: true }), false)
  assert.equal(isSidebarToggleShortcut({ key: 'm', ctrlKey: true }), false)

  assert.equal(isEditableShortcutTarget({ tagName: 'INPUT' }), true)
  assert.equal(isEditableShortcutTarget({ tagName: 'textarea' }), true)
  assert.equal(isEditableShortcutTarget({ isContentEditable: true }), true)
  assert.equal(isEditableShortcutTarget({ tagName: 'BUTTON' }), false)
})

test('dashboard navigation is fixed, independently scrollable, and exposes its shortcut', async () => {
  const source = await readFile(layoutPath, 'utf8')
  assert.match(source, /fixed inset-y-0 left-0/)
  assert.match(source, /overflow-y-auto/)
  assert.match(source, /aria-keyshortcuts="Control\+B Meta\+B"/)
  assert.doesNotMatch(source, /lg:static/)
})
