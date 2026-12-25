// Remote CI only. Actual Vue page/table/dialog/player + project CSS; synthetic
// adapter responses. The before image is the existing sidebar, not a fabricated
// previous task page (none existed). The candidate uses a minimal layout shell.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const output = process.env.SCREENSHOT_DIR
assert.ok(output && process.env.BASELINE_ROOT && process.env.PLAYWRIGHT_ROOT)
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
assert.equal(head, process.env.EXPECTED_HEAD_SHA)
mkdirSync(output, { recursive: true })
const digest = file => createHash('sha256').update(readFileSync(file)).digest('hex')
const manifest = { head, baseline: '50f9fcd884f6b0f899e28fa849ab7c3cf11eb363', screenshots: [], checks: [], errors: [], boundary: 'Before: actual baseline sidebar with source-derived routes. After: actual candidate VideoTasksView, DataTable, Pagination, BaseDialog, VideoTaskOutput and CSS in a minimal layout shell. Synthetic API data and canvas WebM; no production or paid probes. This is component evidence, not live upstream integration.' }
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')).href)
const browser = await chromium.launch({ headless: true })
try {
  for (const before of [true, false]) {
    const root = resolve(before ? process.env.BASELINE_ROOT : 'frontend')
    const require = createRequire(join(root, 'package.json'))
    const { build, preview } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')).href)
    const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
    const tailwind = (await import(pathToFileURL(join(root, 'tailwind.config.js')).href)).default
    const tag = '.ci-video-tasks'
    const html = join(root, `${tag}.html`), entry = join(root, `${tag}.mjs`), shell = join(root, `${tag}-layout.vue`)
    const routes = [...new Set([...readFileSync(join(root, 'src/router/index.ts'), 'utf8').matchAll(/path: '([^']+)'/g)].map(match => match[1]))].filter(path => path.startsWith('/') && !path.includes('(') && !path.includes(':'))
    assert.equal(routes.includes('/video-tasks'), !before)
    writeFileSync(html, `<html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><body><div id="app"></div><script type="module" src="./${tag}.mjs"></script></body></html>`)
    writeFileSync(shell, '<template><main class="min-h-screen bg-gray-50 p-4 text-gray-900 dark:bg-dark-950 dark:text-white md:p-8"><slot /></main></template>')
    let fixture = readFileSync('.github/scripts/video-task-screenshot-fixture.mjs', 'utf8')
      .replace('__COMPONENT__', before ? './src/components/layout/AppSidebar.vue' : './src/views/user/VideoTasksView.vue')
      .replace('__BEFORE__', String(before)).replace('__ROUTES__', JSON.stringify(routes))
    // The baseline has no task API module. Remove the candidate-only block from
    // that build rather than asking Vite to resolve a nonexistent module.
    if (before) fixture = fixture.replace(/if \(!before\) \{[\s\S]*?\n\}\n\nconst app =/, 'const app =')
    writeFileSync(entry, fixture)
    const buildDir = join(output, before ? 'before-build' : 'after-build')
    // This harness builds with configFile:false, so project vite plugins are
    // not loaded. Stub build-time virtual catalogues (e.g. the settings-field
    // index) with an empty module instead of failing resolution; the
    // screenshots exercise components, not the generated catalogue content.
    const stubVirtualCatalogues = {
      name: 'stub-virtual-catalogues',
      resolveId: id => id === 'virtual:settings-fields' ? '\0virtual:settings-fields' : undefined,
      load: id => id === '\0virtual:settings-fields' ? 'export default []' : undefined
    }
    let server
    try {
      await build({ root, configFile: false, plugins: [stubVirtualCatalogues, vue()], cacheDir: join(output, 'vite-cache'),
        resolve: { alias: [{ find: '@/components/layout/AppLayout.vue', replacement: shell }, { find: '@', replacement: join(root, 'src') }, { find: 'vue-i18n', replacement: require.resolve('vue-i18n/dist/vue-i18n.runtime.esm-bundler.js') }] },
        define: { __INTLIFY_JIT_COMPILATION__: true },
        css: { postcss: { plugins: [require('tailwindcss')({ ...tailwind, content: [html, entry, shell, join(root, 'src/**/*.{vue,ts,js}')] }), require('autoprefixer')()] } },
        build: { outDir: buildDir, emptyOutDir: true, target: 'esnext', rollupOptions: { input: html } }
      })
      server = await preview({ root, configFile: false, build: { outDir: buildDir }, preview: { host: '127.0.0.1', port: 4199, strictPort: true } })
      for (const lang of ['zh', 'en']) for (const dark of [false, true]) for (const width of before ? [1440] : [1440, 390]) {
        const page = await browser.newPage({ viewport: { width, height: 1000 }, locale: lang === 'zh' ? 'zh-CN' : 'en-US', timezoneId: 'UTC' })
        page.on('pageerror', error => manifest.errors.push(error.message))
        await page.route('**/*', route => new URL(route.request().url()).origin === 'http://127.0.0.1:4199' ? route.continue() : route.abort())
        try {
          await page.goto(`http://127.0.0.1:4199/${tag}.html?lang=${lang}`)
          await page.waitForFunction(() => window.__videoTaskFixtureReady)
          await page.evaluate(value => document.documentElement.classList.toggle('dark', value), dark)
          const label = `${before ? 'before-navigation' : 'after-list'}-${lang}-${dark ? 'dark' : 'light'}-${width}`
          if (before) {
            assert.equal(await page.locator('a[href="/video-tasks"]').count(), 0)
            await page.locator('aside').screenshot({ path: join(output, `${label}.png`), animations: 'disabled' })
          } else {
            await page.locator('[data-testid="task-detail"]').first().waitFor()
            assert.ok((await page.locator('body').innerText()).includes(lang === 'zh' ? '未知' : 'Unknown'))
            await page.screenshot({ path: join(output, `${label}.png`), fullPage: true, animations: 'disabled' })
            await page.locator('[data-testid="task-detail"]').first().click()
            await page.locator('[data-testid="video-task-detail"]').waitFor()
            await page.waitForFunction(() => [...document.querySelectorAll('video')].some(v => v.videoWidth > 0))
            await page.locator('[data-testid="video-load"]').last().click()
            await page.waitForFunction(() => document.querySelectorAll('video').length === 2 && [...document.querySelectorAll('video')].every(v => v.videoWidth > 0))
            const pairs = await page.locator('[data-output]').evaluateAll(sections => sections.map(section => ({ source: section.querySelector('video').src, download: section.querySelector('a').href, filename: section.querySelector('a').download })))
            assert.equal(pairs.length, 2)
            assert.ok(pairs.every(p => p.source.startsWith('blob:') && p.source === p.download))
            assert.notEqual(pairs[0].source, pairs[1].source)
            assert.notEqual(pairs[0].filename, pairs[1].filename)
            const htmlText = await page.locator('[data-testid="video-task-detail"]').innerHTML()
            assert.ok(!htmlText.includes('signature=') && !htmlText.includes('Bearer ') && !htmlText.includes('synthetic-fixture-session'))
            const detailName = label.replace('after-list', 'after-detail') + '.png'
            await page.locator('[role="dialog"]').screenshot({ path: join(output, detailName), animations: 'disabled' })
            manifest.screenshots.push({ name: detailName, sha256: digest(join(output, detailName)) })
            manifest.checks.push({ lang, dark, width, decodedOutputs: pairs.length, matchingPreviewDownloads: true })
          }
          manifest.screenshots.push({ name: `${label}.png`, sha256: digest(join(output, `${label}.png`)) })
        } finally { await page.close() }
      }
    } finally {
      if (server) await new Promise(resolve => server.httpServer.close(resolve))
      for (const file of [html, entry, shell]) rmSync(file, { force: true })
      rmSync(buildDir, { recursive: true, force: true })
    }
  }
  assert.deepEqual(manifest.errors, [])
} finally {
  await browser.close()
  writeFileSync(join(output, 'manifest.json'), JSON.stringify(manifest, null, 2))
}
