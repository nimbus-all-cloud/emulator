import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

import i18n, {
  detectLanguage,
  LANGUAGE_STORAGE_KEY,
  normalizeLanguage,
  SUPPORTED_LANGUAGES,
  translationResources,
} from '../src/i18n.js'

const sourceRoot = fileURLToPath(new URL('../src', import.meta.url))
const expectedCodes = ['en', 'pt-BR', 'de', 'es', 'zh-CN', 'ja', 'fr', 'ko', 'ru']

test('dashboard ships the nine supported locale catalogs', () => {
  assert.deepEqual(SUPPORTED_LANGUAGES.map(({ code }) => code), expectedCodes)
  for (const code of expectedCodes) {
    const catalog = translationResources[code]?.translation
    assert.ok(catalog, `${code} catalog missing`)
    for (const key of ['common.language', 'shell.allProviders', 'login.title', 'resources.quickCreate', 'topology.help', 'nav.marketplace', 'settings.appearance', 'settings.productTelemetry', 'settings.telemetryEnvironmentOnly']) {
      assert.ok(catalog[key], `${code} is missing ${key}`)
    }
    if (code !== 'en') {
      assert.notEqual(catalog['common.language'], translationResources.en.translation['common.language'])
      assert.notEqual(catalog['settings.productTelemetry'], translationResources.en.translation['settings.productTelemetry'])
    }
  }
})

test('dashboard locale detection normalizes variants and prioritizes persisted choice', () => {
  assert.equal(normalizeLanguage('pt-PT'), 'pt-BR')
  assert.equal(normalizeLanguage('zh-TW'), 'zh-CN')
  assert.equal(normalizeLanguage('ja-JP'), 'ja')
  assert.equal(normalizeLanguage('unknown'), null)

  const storage = { getItem: (key) => key === LANGUAGE_STORAGE_KEY ? 'ru' : null }
  assert.equal(detectLanguage(storage, ['fr-FR']), 'ru')
  assert.equal(detectLanguage({ getItem: () => null }, ['es-MX']), 'es')
  assert.equal(detectLanguage({ getItem: () => null }, ['xx-YY']), 'en')
})

test('dashboard translations switch and interpolate without a reload', async () => {
  await i18n.changeLanguage('de')
  assert.equal(i18n.t('shell.allProviders'), 'Alle Anbieter')
  await i18n.changeLanguage('zh-CN')
  assert.equal(i18n.t('resources.deleteAll', { count: 3 }), '删除所有资源（3）')
})

test('dashboard language dropdown uses the shared accessible menu before and after login', async () => {
  const [switcher, dropdown, login, layout, settings] = await Promise.all([
    readFile(`${sourceRoot}/components/LanguageSwitcher.jsx`, 'utf8'),
    readFile(`${sourceRoot}/components/Dropdown.jsx`, 'utf8'),
    readFile(`${sourceRoot}/pages/Login.jsx`, 'utf8'),
    readFile(`${sourceRoot}/pages/dashboard/DashboardLayout.jsx`, 'utf8'),
    readFile(`${sourceRoot}/pages/dashboard/Settings.jsx`, 'utf8'),
  ])
  assert.match(switcher, /<Dropdown/)
  assert.match(dropdown, /aria-haspopup="menu"/)
  assert.match(dropdown, /role="menuitemradio"/)
  assert.match(dropdown, /event\.key === 'Escape'/)
  assert.match(login, /<LanguageSwitcher \/>[\s\S]*?<ThemeToggle \/>/)
  assert.match(layout, /<LanguageSwitcher compact \/>[\s\S]*?<ThemeToggle \/>/)
  assert.match(settings, /<LanguageSwitcher compact \/>[\s\S]*?<button[\s\S]*?onClick=\{toggle\}/)
})

test('settings exposes read-only product telemetry status without an opt-in mutation', async () => {
  const settings = await readFile(`${sourceRoot}/pages/dashboard/Settings.jsx`, 'utf8')
  assert.match(settings, /api\('\/api\/v1\/telemetry'\)/)
  assert.match(settings, /settings\.payloadPreview/)
  assert.match(settings, /settings\.telemetryEnvironmentOnly/)
  assert.doesNotMatch(settings, /api\('\/api\/v1\/telemetry',[\s\S]*method:[\s]*['"](?:POST|PUT|PATCH|DELETE)/)
})
