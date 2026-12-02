import assert from 'node:assert/strict'
import { readdir, readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import { nextDropdownIndex } from '../src/dropdown.js'

const sourceRoot = fileURLToPath(new URL('../src', import.meta.url))

async function jsxFiles(directory) {
  const entries = await readdir(directory, { withFileTypes: true })
  const nested = await Promise.all(entries.map(async (entry) => {
    const path = `${directory}/${entry.name}`
    if (entry.isDirectory()) return jsxFiles(path)
    return entry.name.endsWith('.jsx') ? [path] : []
  }))
  return nested.flat()
}

test('dropdown keyboard navigation wraps and supports boundary keys', () => {
  assert.equal(nextDropdownIndex(4, 0, 'ArrowDown'), 1)
  assert.equal(nextDropdownIndex(4, 3, 'ArrowDown'), 0)
  assert.equal(nextDropdownIndex(4, 0, 'ArrowUp'), 3)
  assert.equal(nextDropdownIndex(4, 2, 'Home'), 0)
  assert.equal(nextDropdownIndex(4, 1, 'End'), 3)
  assert.equal(nextDropdownIndex(0, 0, 'ArrowDown'), -1)
})

test('every dashboard selection menu uses the shared Dropdown component', async () => {
  const files = await jsxFiles(sourceRoot)
  const sources = await Promise.all(files.map(async (file) => ({ file, source: await readFile(file, 'utf8') })))
  const nativeSelects = sources.filter(({ source }) => /<select\b/.test(source))
  assert.deepEqual(nativeSelects.map(({ file }) => file), [])

  const consumers = sources.filter(({ source }) => /<Dropdown\b/.test(source))
  const usageCount = consumers.reduce(
    (count, { source }) => count + [...source.matchAll(/<Dropdown\b/g)].length,
    0
  )
  assert.equal(usageCount, 30)
  assert.equal(consumers.length, 15)
  for (const { file, source } of consumers) {
    assert.match(source, /import Dropdown from /, `${file} does not import the shared Dropdown`)
  }
})

test('shared dropdown owns consistent popup, focus, and selection behavior', async () => {
  const source = await readFile(`${sourceRoot}/components/Dropdown.jsx`, 'utf8')

  assert.match(source, /createPortal/)
  assert.match(source, /aria-haspopup="menu"/)
  assert.match(source, /aria-expanded=\{open\}/)
  assert.match(source, /role="menuitemradio"/)
  assert.match(source, /aria-checked=\{checked\}/)
  assert.match(source, /role=\{group\.label \? 'group' : 'presentation'\}/)
  assert.match(source, /document\.addEventListener\('pointerdown'/)
  assert.match(source, /event\.key === 'Escape'/)
  for (const key of ['ArrowDown', 'ArrowUp', 'Home', 'End', 'Tab']) {
    assert.match(source, new RegExp(`['"]${key}['"]`))
  }
  assert.match(source, /disabled=\{disabled \|\| options\.length === 0\}/)
  assert.match(source, /dark:bg-stone-900/)
})
