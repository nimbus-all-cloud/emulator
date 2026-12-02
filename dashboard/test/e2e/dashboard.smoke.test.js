// Browser end-to-end smoke: login → quick create → delete against a real
// emulator server. Uses playwright-core with the system Chrome (channel
// 'chrome'), so no browser download is required; CI runners and most dev
// machines already ship Chrome. Set E2E_CHROME to a browser binary path to
// override detection. The test skips cleanly when no Chrome is available.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { createServer } from 'node:net'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import test from 'node:test'

const e2eDir = fileURLToPath(new URL('.', import.meta.url))
const dashboardDir = join(e2eDir, '..', '..')
const emulatorDir = join(dashboardDir, '..')

const ADMIN_PASSWORD = 'e2e-admin-password'

async function freePort() {
  const srv = createServer()
  await new Promise((resolve) => srv.listen(0, '127.0.0.1', resolve))
  const { port } = srv.address()
  await new Promise((resolve) => srv.close(resolve))
  return port
}

async function waitForHealth(base, timeoutMs = 30000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      const res = await fetch(`${base}/api/v1/health`)
      if (res.ok) return
    } catch {
      // server not up yet
    }
    await new Promise((resolve) => setTimeout(resolve, 250))
  }
  throw new Error(`server at ${base} did not become healthy`)
}

test('dashboard smoke: login, quick create, delete', { timeout: 180000 }, async (t) => {
  const { chromium } = await import('playwright-core')
  const launchOptions = { headless: true }
  if (process.env.E2E_CHROME) {
    launchOptions.executablePath = process.env.E2E_CHROME
  } else {
    launchOptions.channel = 'chrome'
  }
  let browser
  try {
    browser = await chromium.launch(launchOptions)
  } catch (err) {
    await browser?.close().catch(() => {})
    t.skip(`Chrome not available for browser e2e: ${err.message.split('\n')[0]}`)
    return
  }

  const workdir = mkdtempSync(join(tmpdir(), 'nimbus-e2e-'))
  const binary = join(workdir, 'nimbus-server')
  let server
  try {
    // Build the real server against the already-built dashboard bundle.
    const build = spawn('go', ['build', '-o', binary, './cmd/server'], { cwd: emulatorDir })
    await new Promise((resolve, reject) => {
      build.on('exit', (code) => (code === 0 ? resolve() : reject(new Error(`go build exited ${code}`))))
    })

    const port = await freePort()
    const base = `http://127.0.0.1:${port}`
    server = spawn(binary, [], {
      cwd: emulatorDir,
      env: {
        ...process.env,
        PORT: String(port),
        NIMBUS_AUTH: '1',
        NIMBUS_ADMIN_PASSWORD: ADMIN_PASSWORD,
        NIMBUS_PROXY_ENABLED: '0',
        NIMBUS_DASHBOARD_ENABLED: '1',
        NIMBUS_LOG_LEVEL: 'ERROR',
        SQLITE_PATH: join(workdir, 'nimbus.db'),
      },
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    let serverLog = ''
    server.stdout.on('data', (d) => (serverLog += d))
    server.stderr.on('data', (d) => (serverLog += d))
    await waitForHealth(base)

    const page = await browser.newPage()
    try {
      // Login through the real form.
      await page.goto(`${base}/dashboard`, { waitUntil: 'domcontentloaded' })
      await page.fill('#login-username', 'admin')
      await page.fill('#login-password', ADMIN_PASSWORD)
      await page.click('button[type=submit]')
      await page.waitForURL('**/dashboard/**', { timeout: 15000 })

      // Quick create an S3 bucket (default quick-create kind is aws/s3).
      const bucket = `e2e-bucket-${Date.now()}`
      await page.goto(`${base}/dashboard/resources`, { waitUntil: 'domcontentloaded' })
      await page.fill('#qc-name', bucket)
      await page.locator('form:has(#qc-name) button[type=submit]').click()
      // Scope to the table cell: the sticky success notice also mentions the name.
      await page.waitForSelector(`td:has-text("${bucket}")`, { timeout: 15000 })

      // Delete it via the row action and the confirmation dialog.
      await page.locator(`button[title="Delete ${bucket}"]`).click()
      await page.locator('div[role="dialog"] button.btn-danger').click()
      await page.waitForSelector(`td:has-text("${bucket}")`, { state: 'detached', timeout: 15000 })
    } catch (err) {
      throw new Error(`browser flow failed: ${err.message}\n--- server log ---\n${serverLog.slice(-2000)}`)
    } finally {
      await page.close().catch(() => {})
    }
  } finally {
    server?.kill()
    await browser?.close().catch(() => {})
    rmSync(workdir, { recursive: true, force: true })
  }
  assert.ok(true)
})
