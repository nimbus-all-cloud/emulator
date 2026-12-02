import assert from 'node:assert/strict'
import { readFile, readdir } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const dashboardRoot = fileURLToPath(new URL('..', import.meta.url))

async function sourceFiles(directory) {
  const entries = await readdir(directory, { withFileTypes: true })
  const nested = await Promise.all(
    entries.map((entry) => {
      const filename = `${directory}/${entry.name}`
      return entry.isDirectory() ? sourceFiles(filename) : [filename]
    })
  )
  return nested.flat().filter((filename) => /\.(js|jsx)$/.test(filename))
}

test('the embedded operational dashboard contains no public landing or docs renderer', async () => {
  const files = await sourceFiles(`${dashboardRoot}/src`)
  const relativeFiles = files.map((filename) => filename.slice(dashboardRoot.length + 1))
  const source = (await Promise.all(files.map((filename) => readFile(filename, 'utf8')))).join('\n')
  const packageJSON = JSON.parse(await readFile(`${dashboardRoot}/package.json`, 'utf8'))

  assert.equal(relativeFiles.some((filename) => /pages\/Landing\.jsx$/.test(filename)), false)
  assert.equal(relativeFiles.some((filename) => /pages\/docs\//.test(filename)), false)
  assert.doesNotMatch(source, /One gateway\./)
  assert.equal(packageJSON.dependencies?.marked, undefined)
})
