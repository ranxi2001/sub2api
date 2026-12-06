// Actual production Vite builds and real SPA routes, with synthetic HTTP responses.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createServer } from 'node:http'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { extname, join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { gzipSync } from 'node:zlib'

const output = resolve(process.env.EVIDENCE_DIR)
mkdirSync(output, { recursive: true })
const baseline = process.env.BASELINE_SHA
const candidate = process.env.CANDIDATE_SHA
assert.match(baseline, /^[a-f0-9]{40}$/)
assert.match(candidate, /^[a-f0-9]{40}$/)
const report = {
  baseline, candidate, node: process.version, samples: [], screenshots: [], passed: false,
  boundary: 'Fixed baseline and candidate, same runner/Node/pnpm/Chromium, production Vite output in Go embed dist. Fresh browser context per sample, no network throttling, synthetic settings and empty catalogue. No production, paid API or authentication submission. Interactive time means email focus/fill/readback ready, not field TTI. Gzip uses level 9 per requested JS/CSS file, not wire transfer encoding. Three cold login samples per locale; request count includes all resource types until settled, with API calls reported separately.'
}
const settings = {
  site_name: 'Loading fixture', site_logo: '/logo.svg', registration_enabled: true,
  subscription_enabled: false, payment_enabled: false, support_ticket_enabled: false,
  model_plaza_enabled: true, email_verify_enabled: false, turnstile_enabled: false,
  backend_mode_enabled: false, custom_menu_items: [],
}
const mime = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png', '.woff2': 'font/woff2' }
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')).href)
const browser = await chromium.launch({ headless: true })
report.browser = browser.version()
let server
try {
  for (const [mode, sha] of [['before', baseline], ['after', candidate]]) {
    const tree = join(output, mode + '-tree')
    mkdirSync(tree)
    // archive uses argv, never interpolate source refs into a shell command.
    const archive = join(output, mode + '.tar')
    execFileSync('git', ['archive', '--format=tar', '-o', archive, sha])
    execFileSync('tar', ['-xf', archive, '-C', tree])
    const frontend = join(tree, 'frontend')
    execFileSync('pnpm', ['install', '--frozen-lockfile'], { cwd: frontend, stdio: 'inherit' })
    execFileSync('pnpm', ['exec', 'vite', 'build', '--manifest'], { cwd: frontend, stdio: 'inherit' })
    const dist = join(tree, 'backend/internal/web/dist')
    const manifest = JSON.parse(readFileSync(join(dist, '.vite/manifest.json'), 'utf8'))
    const entry = Object.keys(manifest).find(key => manifest[key].isEntry)
    const closure = new Set()
    function visit(key) {
      const chunk = manifest[key]
      if (closure.has(chunk.file)) return
      closure.add(chunk.file)
      for (const css of chunk.css || []) closure.add(css)
      for (const imported of chunk.imports || []) visit(imported)
    }
    visit(entry)
    const staticGzip = [...closure].reduce((n, file) => n + gzipSync(readFileSync(join(dist, file)), { level: 9 }).length, 0)
    report[mode] = { entry_static_files: [...closure], entry_static_gzip_bytes: staticGzip }
    server = createServer((req, res) => {
      const path = new URL(req.url, 'http://localhost').pathname
      if (path === '/setup/status' || path.startsWith('/api/')) {
        let data
        if (path === '/setup/status') data = { needs_setup: false }
        else if (path === '/api/v1/settings/public') data = settings
        else if (path === '/api/v1/model-plaza') data = { groups: [], currency_settings: { wallet_currency: 'USD', wallet_unit_value: 1, customer_currency: 'USD', official_currency: 'USD', official_platform_currencies: {}, official_model_currencies: {} } }
        else { res.writeHead(404); res.end(JSON.stringify({ code: 404, message: 'Unmocked endpoint' })); return }
        res.setHeader('Content-Type', 'application/json')
        res.end(JSON.stringify({ code: 0, data }))
        return
      }
      let file = resolve(dist, '.' + path)
      if (!file.startsWith(dist + '/')) file = join(dist, 'index.html')
      if (!existsSync(file) || !extname(file)) file = join(dist, 'index.html')
      res.setHeader('Content-Type', mime[extname(file)] || 'application/octet-stream')
      res.end(readFileSync(file))
    })
    await new Promise(done => server.listen(4199, '127.0.0.1', done))
    const origin = 'http://127.0.0.1:4199'
    for (const locale of ['en', 'zh']) {
      for (let run = 0; run < 3; run++) {
        const context = await browser.newContext({ viewport: { width: 1440, height: 1000 }, locale })
        await context.addInitScript(() => { localStorage.setItem('theme', 'light') })
        const page = await context.newPage()
        const errors = [], requests = [], failures = []
        page.on('pageerror', error => errors.push(error.message))
        page.on('request', request => requests.push(new URL(request.url()).pathname))
        page.on('response', response => { if (response.status() >= 400) failures.push([response.status(), response.url()]) })
        await page.route('**/*', route => route.request().url().startsWith(origin) ? route.continue() : route.abort())
        await page.goto(origin + '/login')
        const email = page.locator('input[type=email]')
        await email.fill('reader@example.invalid')
        assert.equal(await email.inputValue(), 'reader@example.invalid')
        const interactive = await page.evaluate(() => performance.now())
        await page.waitForLoadState('networkidle')
        const files = [...new Set(requests.filter(path => /\.(js|css)$/.test(path)))].sort()
        const gzip = files.reduce((n, file) => n + gzipSync(readFileSync(join(dist, file)), { level: 9 }).length, 0)
        assert.equal(await page.locator('html').getAttribute('lang'), locale)
        assert.deepEqual(errors, [])
        assert.deepEqual(failures, [])
        report.samples.push({ mode, locale, run, interactive_ms: interactive, requests: requests.length,
          api_requests: requests.filter(path => path.startsWith('/api/') || path.startsWith('/setup/')),
          js_css_gzip_bytes: gzip, js_css_requests: files.length, files })
        if (run === 0) {
          const screenshot = `${mode}-login-${locale}.png`
          await page.screenshot({ path: join(output, screenshot), fullPage: true })
          report.screenshots.push(screenshot)
          await page.goto(origin + '/home')
          await page.waitForLoadState('networkidle')
          // Exercise the real switcher; it deliberately reloads backend-localized data.
          await page.getByTitle(locale === 'en' ? 'English' : '中文', { exact: true }).click()
          await Promise.all([
            page.waitForNavigation({ waitUntil: 'networkidle' }),
            page.getByRole('button', { name: locale === 'en' ? '🇨🇳 中文' : '🇺🇸 English' }).click()
          ])
          await page.waitForFunction(expected => document.documentElement.lang === expected, locale === 'en' ? 'zh' : 'en')
          assert.equal(await page.evaluate(() => localStorage.getItem('sub2api_locale')), locale === 'en' ? 'zh' : 'en')
          // A direct public console route must pull its own translation scope.
          await page.goto(origin + '/model-plaza')
          await page.waitForLoadState('networkidle')
          assert.equal(new URL(page.url()).pathname, '/model-plaza')
          const body = await page.locator('body').innerText()
          assert.doesNotMatch(body, /modelPlaza\.[a-zA-Z]/)
          assert.deepEqual(errors, [])
          assert.deepEqual(failures, [])
          const plaza = `${mode}-model-plaza-${locale === 'en' ? 'zh' : 'en'}.png`
          await page.screenshot({ path: join(output, plaza), fullPage: true })
          report.screenshots.push(plaza)
        }
        await context.close()
      }
    }
    await new Promise(done => server.close(done)); server = undefined
  }
  for (const locale of ['en', 'zh']) {
    const first = report.samples.find(sample => sample.mode === 'before' && sample.locale === locale)
    const after = report.samples.find(sample => sample.mode === 'after' && sample.locale === locale)
    assert(after.js_css_gzip_bytes < first.js_css_gzip_bytes, `Cold ${locale} entry should load fewer compressed bytes`)
    assert(!after.files.some(path => /adminLazy|vendor-xlsx|vendor-stripe|vendor-airwallex/.test(path)))
  }
  report.passed = true
} finally {
  writeFileSync(join(output, 'report.json'), JSON.stringify(report, null, 2))
  if (server) await new Promise(done => server.close(done))
  await browser.close()
}
