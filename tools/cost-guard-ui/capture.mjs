// Real component mock evidence; adapted from tools/issue854-ui/capture.mjs.
// node tools/cost-guard-ui/capture.mjs OUTPUT PLAYWRIGHT_MODULE
import fs from 'node:fs'
import path from 'node:path'
import { createRequire } from 'node:module'
import { execFileSync } from 'node:child_process'
import assert from 'node:assert/strict'
import os from 'node:os'
import { createHash } from 'node:crypto'
const repo = process.cwd()
const [outputArg, playwrightPath] = process.argv.slice(2)
assert(outputArg && playwrightPath)
const output = path.resolve(outputArg)
const dependencies = fs.realpathSync(path.join(repo, 'frontend/node_modules'))
const sha256 = file => createHash('sha256').update(fs.readFileSync(file)).digest('hex')
const head = execFileSync('git', ['rev-parse', 'HEAD']).toString().trim()
if (process.env.CANDIDATE) assert.equal(head, process.env.CANDIDATE)
fs.mkdirSync(output, { recursive: true })
fs.mkdirSync(path.join(output, 'frontend'), { recursive: true })
const front = fs.realpathSync(path.join(output, 'frontend'))
execFileSync('tar', ['-x', '-C', output], { input: execFileSync('git', ['archive', 'HEAD', 'frontend'], { maxBuffer: 128 * 1024 * 1024 }) })
fs.symlinkSync(path.join(repo, 'frontend/node_modules'), path.join(front, 'node_modules'))
const require = createRequire(path.join(repo, 'frontend/package.json'))
const { createServer } = await import(path.join(path.dirname(require.resolve('vite/package.json')), 'dist/node/index.js'))
const { default: vue } = await import(require.resolve('@vitejs/plugin-vue'))
const { chromium } = await import(playwrightPath)
const main = `import {createApp} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';import zh from './src/i18n/locales/zh/admin/accounts';import en from './src/i18n/locales/en/admin/accounts';import zhCommon from './src/i18n/locales/zh/common';import enCommon from './src/i18n/locales/en/common';import './src/style.css';import App from './Evidence.vue';const locale=new URLSearchParams(location.search).get('locale')||'zh';createApp(App).use(createPinia()).use(createI18n({legacy:false,locale,messages:{zh:{...zhCommon,admin:zh},en:{...enCommon,admin:en}}})).mount('#app');`
fs.writeFileSync(path.join(front, 'evidence.ts'), main)
fs.writeFileSync(path.join(front, 'Evidence.vue'), `<script setup lang="ts">import Card from './src/components/account/UpstreamCostGuardCard.vue';import Status from './src/components/account/UpstreamCostGuardStatus.vue';const enabled=new URLSearchParams(location.search).get('state')!=='disabled';const extra={upstream_cost_guard:{enabled},upstream_cost_guard_state:{held:enabled}};</script><template><main class="mx-auto max-w-3xl space-y-6 p-5 text-gray-800 dark:text-gray-100"><p class="text-xs">MOCK · Example account · #15</p><Status :extra="extra" :user-id="41"/><form id="outer-account-edit"><Card :account-id="7" :user-id="41"/></form></main></template>`)
fs.writeFileSync(path.join(front, 'index.html'), '<!doctype html><html><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="app"></div><script type="module" src="/evidence.ts"></script></body></html>')
const tailwind = (await import(path.join(front, 'tailwind.config.js'))).default
const server = await createServer({ configFile: false, root: front, cacheDir: path.join(output, 'vite-cache'), plugins: [vue()], resolve: { alias: { '@': path.join(front, 'src'), 'vue-i18n': require.resolve('vue-i18n/dist/vue-i18n.runtime.esm-bundler.js') } }, define: { __INTLIFY_JIT_COMPILATION__: true }, css: { postcss: { plugins: [require('tailwindcss')({ ...tailwind, content: [path.join(front, 'src/**/*.{vue,ts}'), path.join(front, 'Evidence.vue')] }), require('autoprefixer')()] } }, server: { host: '127.0.0.1', port: 0, fs: { allow: [front, path.join(repo, 'frontend'), dependencies] } } })
await server.listen()
const browser = await chromium.launch({ headless: true })
const sourceFiles = ['src/components/account/UpstreamCostGuardCard.vue', 'src/components/account/UpstreamCostGuardStatus.vue', 'src/api/admin/costGuard.ts', 'src/i18n/locales/zh/admin/accounts.ts', 'src/i18n/locales/en/admin/accounts.ts', 'src/style.css', 'pnpm-lock.yaml']
const manifest = {
  head, tree: execFileSync('git', ['rev-parse', 'HEAD^{tree}']).toString().trim(),
  mock: true, scope: 'Actual Vue card and list status with original CSS and synthetic local API; no production, upstream or full application navigation.',
  environment: { platform: process.platform, arch: process.arch, osRelease: os.release(), node: process.version, browser: browser.version(), ci: Boolean(process.env.CI), runnerOS: process.env.RUNNER_OS || null },
  source_sha256: Object.fromEntries(sourceFiles.map(file => ['frontend/' + file, sha256(path.join(front, file))])),
  harness_sha256: sha256(new URL(import.meta.url)),
  files: [], file_sha256: {}, errors: [], assertions: []
}
try {
  for (const [name, locale, width, dark, state] of [['zh-desktop-blocked','zh',1080,false,'blocked'], ['en-mobile-unknown','en',390,false,'inconclusive'], ['zh-dark-disabled','zh',1080,true,'disabled']]) {
    const context = await browser.newContext({ viewport: { width, height: 1050 } })
    const page = await context.newPage()
    page.on('pageerror', e => manifest.errors.push(e.message))
    await page.route('**/*', async route => {
      const url = new URL(route.request().url())
      if (url.hostname !== '127.0.0.1') return route.abort()
      if (url.pathname.startsWith('/api/')) {
        assert(url.pathname.endsWith('/accounts/7/cost-guard'))
        const config = route.request().method() === 'PUT' ? route.request().postDataJSON().config : { enabled: state !== 'disabled', auto_resume: true, max_rate_multiplier: 2, max_age_seconds: 900, hysteresis_percent: 5 }
        return route.fulfill({ json: { code: 0, message: 'ok', data: { config, revision: '2026-12-06T12:00:00Z', evaluation: { status: state, reason: state === 'blocked' ? 'exceeded_threshold' : state === 'disabled' ? 'disabled' : 'stale_quote', source: 'sub2api.effective_rate_multiplier', rate: state === 'blocked' ? 2.4 : undefined, observed_at: '2026-12-06T11:59:00Z', checked_at: '2026-12-06T12:00:00Z', held: state !== 'disabled' }, state: { held: state !== 'disabled' } } } })
      }
      return route.continue()
    })
    await page.goto(server.resolvedUrls.local[0] + '?locale=' + locale + '&state=' + state, { waitUntil: 'networkidle' })
    if (dark) await page.evaluate(() => { document.documentElement.classList.add('dark'); document.body.style.backgroundColor = '#111827' })
    await page.getByTestId('cost-guard-save').waitFor()
    assert.equal(await page.locator('[data-testid="new-feature-badge"]').count(), state === 'disabled' ? 1 : 2)
    assert(await page.locator('body').evaluate(el => el.scrollWidth <= window.innerWidth))
    await page.screenshot({ path: path.join(output, name + '.png'), fullPage: true })
    if (state !== 'disabled') {
      await page.getByTestId('cost-guard-threshold').fill('0')
      assert(await page.locator('#outer-account-edit').evaluate(el => el.checkValidity()))
      assert(await page.getByTestId('cost-guard-save').isDisabled())
      manifest.assertions.push(name + ': invalid guard draft keeps outer account form valid and guard save disabled')
      await page.getByTestId('cost-guard-threshold').fill('2')
    }
    manifest.files.push(name + '.png')
    manifest.file_sha256[name + '.png'] = sha256(path.join(output, name + '.png'))
    await page.locator('[data-testid="new-feature-badge"]').first().click()
    assert.equal(await page.locator('[data-testid="new-feature-badge"]').count(), 0)
    await page.reload({ waitUntil: 'networkidle' })
    assert.equal(await page.locator('[data-testid="new-feature-badge"]').count(), 0)
    manifest.assertions.push(name + ': real card + list status, no horizontal overflow, shared notice dismissal persisted after reload')
    await context.close()
  }
  assert.deepEqual(manifest.errors, [])
} finally {
  fs.writeFileSync(path.join(output, 'manifest.json'), JSON.stringify(manifest, null, 2))
  await browser.close()
  await server.close()
}
