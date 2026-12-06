// Actual sidebar/components and repository CSS; synthetic stores and destination routes.
// node tools/observer-navigation/capture.mjs BASE_SHA OUTPUT PLAYWRIGHT_MODULE
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import { mkdtempSync, mkdirSync, readFileSync, writeFileSync, symlinkSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { stores, batchAccess, html, usage } from '../../.github/scripts/customer-navigation-fixture.mjs'
const [base, outputArg, playwrightModule] = process.argv.slice(2)
assert(base && outputArg && playwrightModule, 'BASE_SHA OUTPUT PLAYWRIGHT_MODULE are required')
const repo = process.cwd(), output = resolve(outputArg)
const git = (...args) => execFileSync('git', args, { cwd: repo, encoding: 'utf8' }).trim()
const candidate = git('rev-parse', 'HEAD'), scratch = mkdtempSync(join(tmpdir(), 'observer-navigation-'))
const require = createRequire(join(repo, 'frontend/package.json'))
const { createServer } = require('vite'), vue = require('@vitejs/plugin-vue')
const tailwind = require('tailwindcss'), autoprefixer = require('autoprefixer')
const { chromium } = await import(pathToFileURL(playwrightModule).href)
const manifest = { base, candidate, environment: process.env.CI === 'true' ? 'github-actions' : 'local', screenshots: [], scenarios: [], errors: [], passed: false,
  boundary: 'Original AppSidebar and real visual children with repository CSS/locales; synthetic Pinia/auth/API and empty destination pages. No production or real account access.' }
mkdirSync(output, { recursive: true })
const hash = file => createHash('sha256').update(readFileSync(file)).digest('hex')
const browser = await chromium.launch({ headless: true })
try {
  for (const [mode, revision] of [['before', base], ['after', candidate]]) {
    const tree = join(scratch, mode), front = join(tree, 'frontend')
    mkdirSync(tree)
    execFileSync('tar', ['-x', '-C', tree], { input: execFileSync('git', ['archive', revision, 'frontend'], { cwd: repo, maxBuffer: 96 * 1024 * 1024 }) })
    symlinkSync(join(repo, 'frontend/node_modules'), join(front, 'node_modules'), 'dir')
    const preview = html.replace("await router.push('/dashboard')", "await router.push('/admin/accounts')")
      .replace("window.__nav={", "const params=new URLSearchParams(location.search);useAuthStore(pinia).user.role='observer';useAuthStore(pinia).isSimpleMode=params.get('simple')==='1';useAppStore(pinia).cachedPublicSettings.backend_mode_enabled=params.get('backend')==='1';window.__nav={")
    const virtual = { 'virtual:customer-stores': stores.replaceAll('2.27.1', '2.27.2'), 'virtual:batch-access': batchAccess, 'virtual:customer-usage': usage }
    const tailwindConfig = (await import(pathToFileURL(join(front, 'tailwind.config.js')).href)).default
    const server = await createServer({ root: front, configFile: false, cacheDir: join(tree, 'vite-cache'),
      plugins: [(vue.default || vue)(), { name: 'observer-fixture', resolveId(id) { if (virtual[id]) return '\0' + id }, load(id) { return virtual[id.slice(1)] },
        configureServer(vite) { vite.middlewares.use((req, res, next) => { if (req.url?.split('?')[0] === '/') { res.setHeader('Content-Type', 'text/html'); void vite.transformIndexHtml('/', preview).then(body => res.end(body)) } else next() }) } }],
      resolve: { alias: [{ find: /^@\/stores(?:\/(?:app|auth|announcements|lottery))?$/, replacement: 'virtual:customer-stores' }, { find: '@/api/usage', replacement: 'virtual:customer-usage' }, { find: '@/composables/useBatchImageAccess', replacement: 'virtual:batch-access' }, { find: '@', replacement: join(front, 'src') }] },
      css: { postcss: { plugins: [tailwind({ ...tailwindConfig, content: [join(front, 'src/**/*.{vue,ts,js}')] }), autoprefixer()] } },
      server: { host: '127.0.0.1', port: 0 }, optimizeDeps: { include: ['vue', 'vue-router', 'pinia', 'vue-i18n'] } })
    await server.listen()
    const origin = new URL(server.resolvedUrls.local[0]).origin
    try {
      for (const scenario of [{ name: 'desktop-zh', width: 1280, lang: 'zh', simple: false, backend: false }, { name: 'mobile-dark', width: 390, lang: 'en', simple: true, backend: false }, { name: 'backend', width: 1280, lang: 'zh', simple: true, backend: true }]) {
        const context = await browser.newContext({ viewport: { width: scenario.width, height: 1000 }, reducedMotion: 'reduce' })
        const page = await context.newPage()
        page.on('pageerror', err => manifest.errors.push(err.message))
        await page.route('**/*', route => { const url = new URL(route.request().url()); if (url.origin === origin && !url.pathname.startsWith('/api/')) return route.continue(); manifest.errors.push('Unexpected request: ' + url.origin + url.pathname); return route.abort() })
        await page.goto(`${origin}/?lang=${scenario.lang}&simple=${+scenario.simple}&backend=${+scenario.backend}`, { waitUntil: 'networkidle' })
        await page.locator('nav a[href="/admin/accounts"]').waitFor()
        await page.waitForFunction(() => getComputedStyle(document.querySelector('aside')).position === 'fixed')
        assert.equal(await page.locator('aside').evaluate(el => Math.round(el.getBoundingClientRect().width)), 256, 'Original sidebar CSS must be rendered')
        if (scenario.name === 'mobile-dark') await page.evaluate(() => document.documentElement.classList.add('dark'))
        const nav = () => page.locator('nav a[href^="/"]').evaluateAll(links => links.map(link => link.getAttribute('href')))
        const shot = async suffix => {
          await page.evaluate(() => document.fonts.ready)
          await page.waitForFunction(() => !document.querySelector('.modal-enter-active,.modal-leave-active'))
          const file = `${mode}-${scenario.name}${suffix ? '-' + suffix : ''}.png`
          await page.screenshot({ path: join(output, file), animations: 'disabled', fullPage: true })
          manifest.screenshots.push({ file, revision, sha256: hash(join(output, file)) })
        }
        let links = await nav()
        if (scenario.backend) assert.deepEqual(links, ['/admin/accounts', '/usage'])
        else if (mode === 'before') assert.deepEqual(links, ['/admin/accounts'])
        else {
          for (const path of ['/dashboard', '/keys', '/usage', '/profile']) assert(links.includes(path), path)
          assert.deepEqual(links.filter(path => path.startsWith('/admin/')), ['/admin/accounts'])
          assert.equal(links.filter(path => path === '/usage').length, 1)
        }
        await shot('')
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'No page overflow')
        if (mode === 'after' && !scenario.backend) {
          await page.locator('aside [aria-haspopup="dialog"]').click()
          const input = page.getByRole('combobox'); await input.waitFor(); await input.fill('/keys')
          await page.getByRole('option').filter({ hasText: /API/ }).waitFor()
          await shot('search')
          await input.press('Enter')
          await page.waitForFunction(() => window.__nav.router.currentRoute.value.path === '/keys' && !window.__nav.app.mobileOpen)
          await page.evaluate(() => { window.__nav.app.mobileOpen = true; window.__nav.app.sidebarCollapsed = true })
          await page.locator('nav a[href="/usage"]').waitFor()
          assert.equal(await page.locator('nav a[href="/usage"]').getAttribute('aria-label'), scenario.lang === 'zh' ? '使用记录' : 'Usage')
          await shot('collapsed')
        }
        manifest.scenarios.push({ mode, ...scenario, links })
        await context.close()
      }
    } finally { await server.close() }
  }
  assert.deepEqual(manifest.errors, [])
  manifest.passed = true
} finally {
  writeFileSync(join(output, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
  await browser.close()
  rmSync(scratch, { recursive: true, force: true })
}
