import { access, readdir, readFile } from 'node:fs/promises'
import path from 'node:path'
import process from 'node:process'
import { fileURLToPath } from 'node:url'

const repoRoot = fileURLToPath(new URL('../..', import.meta.url))
const ignoredDirectories = new Set(['.git', 'node_modules', 'dist'])

async function markdownFiles(directory) {
  const entries = await readdir(directory, { withFileTypes: true })
  const nested = await Promise.all(entries.map(async (entry) => {
    if (entry.isDirectory() && ignoredDirectories.has(entry.name)) return []
    const target = path.join(directory, entry.name)
    if (entry.isDirectory()) return markdownFiles(target)
    return entry.isFile() && entry.name.endsWith('.md') ? [target] : []
  }))
  return nested.flat()
}

const failures = []
const linkPattern = /!?\[[^\]]*\]\(([^)]+)\)/g

for (const file of await markdownFiles(repoRoot)) {
  const markdown = await readFile(file, 'utf8')
  for (const match of markdown.matchAll(linkPattern)) {
    let target = match[1].trim().replace(/^<|>$/g, '')
    if (!target || /^(?:https?:|mailto:|data:|#|\/)/i.test(target)) continue
    target = target.split(/\s+["']/)[0].split('#')[0]
    if (!target) continue
    const resolved = path.resolve(path.dirname(file), decodeURIComponent(target))
    try {
      await access(resolved)
    } catch {
      failures.push(`${path.relative(repoRoot, file)} -> ${target}`)
    }
  }
}

if (failures.length) {
  console.error('broken local Markdown links:')
  for (const failure of failures) console.error(`  ${failure}`)
  process.exit(1)
}

console.log('all local Markdown links resolve')
