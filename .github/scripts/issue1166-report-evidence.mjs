// Remote/isolated runner only. Requires existing installed frontend dependencies
// and synthetic JSON exported by TestOpsErrorReportHTMLPlainSMTPAndResendShareSnapshot.
// No installation, external network, mail or application backend is used here.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { mkdir, readFile, writeFile, unlink, mkdtemp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

const repo = process.cwd(), root = path.join(repo, 'frontend')
assert.ok(process.env.OPS_REPORT_EVIDENCE_DIR, 'OPS_REPORT_EVIDENCE_DIR is required')
const output = path.resolve(process.env.OPS_REPORT_EVIDENCE_DIR)
assert.ok(process.env.SUB2API_PLAYWRIGHT_MODULE, 'Use the existing isolated Playwright installation')
const requireFrontend = createRequire(path.join(root, 'package.json'))
const { createServer } = requireFrontend('vite')
const { chromium } = await import(pathToFileURL(process.env.SUB2API_PLAYWRIGHT_MODULE).href)
const baseline = '239c40186d43cd78f35a33345327a9f71bc345ad'
const candidate = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
assert.equal(candidate, process.env.EXPECTED_HEAD_SHA, 'capture the exact PR head')
assert.equal((await readFile(path.join(output, 'head.txt'), 'utf8')).trim(), candidate, 'mail artifacts must belong to this head')
const entryName = `.issue1166-preview-${process.pid}.js`, entry = path.join(root, entryName)
const cacheDir = await mkdtemp(path.join(tmpdir(), 'issue1166-ui-'))
const origin = 'http://127.0.0.1:4316', errors = [], captures = [], styleChecks = []
const sources = ['frontend/src/components/admin/usage/ErrorRequestInsights.vue', 'frontend/src/i18n/locales/en/errorInsights.ts', 'frontend/src/i18n/locales/zh/errorInsights.ts']
let before = true, browser, server
await mkdir(output, { recursive: true })
try {
  // The baseline/candidate share these unchanged production build/style files.
  // Refuse a misleading comparison if future changes require two full builds.
  for (const file of ['vite.config.ts', 'postcss.config.js', 'tailwind.config.js', 'src/style.css']) {
    assert.equal(await readFile(path.join(root, file), 'utf8'), execFileSync('git', ['show', `${baseline}:frontend/${file}`], { encoding: 'utf8' }), `baseline styling changed: ${file}`)
  }
  // Tailwind content globs and Vite loadEnv resolve from cwd, not Vite's root.
  // Load the real app config: Vue plugin, i18n runtime alias/JIT and PostCSS.
  process.chdir(root)
  const fixtures = Object.fromEntries(await Promise.all(['en', 'zh'].map(async locale => [locale, JSON.parse(await readFile(path.join(output, `issue1166-${locale}.json`), 'utf8'))])))
  await writeFile(entry, `
import {createApp,h} from 'vue';import {createPinia} from 'pinia';
import {i18n,loadLocaleMessages} from '/src/i18n/index.ts';
import {useAuthStore} from '/src/stores/auth.ts';
import Report from '/src/components/admin/usage/ErrorRequestInsights.vue';import '/src/style.css';
const locale=new URL(location.href).searchParams.get('lang')||'en';await loadLocaleMessages(locale);i18n.global.locale.value=locale;
document.documentElement.lang=locale;
const pinia=createPinia();const auth=useAuthStore(pinia);auth.user={id:41,role:'admin',email:'admin@example.invalid'};
const data=${JSON.stringify(fixtures)}[locale];
createApp({render:()=>h('main',{class:'p-6'},[h('p','Synthetic isolated fixture'),h(Report,{data,loading:false,failed:false})])}).use(pinia).use(i18n).mount('#app');
`)
  server = await createServer({ root, configFile: path.join(root, 'vite.config.ts'), cacheDir,
    plugins: [{ name: 'issue1166-isolated-before-after', enforce: 'pre', configResolved(config) {
      assert.equal(config.define.__INTLIFY_JIT_COMPILATION__, true)
      assert.ok(config.resolve.alias.some(alias => alias.find === 'vue-i18n' && alias.replacement.includes('runtime.esm-bundler')))
      assert.ok(config.plugins.some(plugin => plugin.name === 'vite:vue'))
      // No backend is part of this component capture. Keep production style/
      // i18n plugins, but make proxying impossible, including server-side fetches
      // from the public-settings transform (the fixture HTML bypasses it).
      config.server.proxy = {}
    }, load(id) {
      const source = sources.find(file => id === path.join(repo, file))
      if (before && source) return execFileSync('git', ['show', `${baseline}:${source}`], { encoding: 'utf8' })
    }, configureServer(vite) { vite.middlewares.use((req, res, next) => {
      if (/^\/(api|v1|setup)(\/|\?|$)/.test(req.url || '')) {
        errors.push('Unexpected backend request during isolated capture')
        res.statusCode = 503; res.end('No backend in component fixture'); return
      }
      if (req.url === '/' || req.url?.startsWith('/?')) {
        res.setHeader('Content-Type', 'text/html')
        res.end('<!doctype html><html><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="app"></div><script type="module" src="/' + entryName + '"></script></body></html>')
      } else if (req.url === '/favicon.ico') { res.statusCode = 204; res.end() } else next()
    }) } }],
    server: { host: '127.0.0.1', port: 4316, strictPort: true }, optimizeDeps: { entries: [], include: ['vue', 'pinia', 'vue-i18n', 'axios'] },
  })
  await server.listen()
  browser = await chromium.launch({ headless: true })
  const page = await browser.newPage({ viewport: { width: 1600, height: 1100 }, timezoneId: 'UTC' })
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
  await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  for (const phase of ['before', 'after']) {
    before = phase === 'before'
    server.moduleGraph.invalidateAll()
    for (const locale of ['en', 'zh']) {
      await page.goto(`${origin}/?lang=${locale}`, { waitUntil: 'networkidle' })
      await page.getByTestId('error-request-insights').waitFor()
      await page.evaluate(() => document.fonts.ready)
      // Chart.js animates its canvas for one second after mounting; waiting
      // here avoids recording a partly drawn chart as visual evidence.
      await page.waitForTimeout(1200)
      const style = await page.evaluate(() => {
        const card = getComputedStyle(document.querySelector('article.card'))
        const heading = getComputedStyle(document.querySelector('[data-testid="error-request-insights"] h2'))
        return { cardRadius: card.borderRadius, cardBorder: card.borderTopWidth, cardPadding: card.paddingTop, headingWeight: heading.fontWeight, lang: document.documentElement.lang }
      })
      assert.deepEqual(style, { cardRadius: '16px', cardBorder: '1px', cardPadding: '20px', headingWeight: '600', lang: locale }, 'actual repository Tailwind/component styles must be applied')
      assert.match(await page.getByTestId('error-request-insights').locator('h2').innerText(), locale === 'zh' ? /错误.*分布/ : /Error (request|record) distributions/, 'actual locale messages must resolve')
      styleChecks.push({ phase, locale, ...style })
      assert.equal(await page.getByTestId('error-report-details').count(), before ? 0 : 1)
      if (!before) {
        assert.match(await page.getByTestId('error-report-details').innerText(), /Concurrency limit of 20/)
        const links = await page.getByTestId('error-report-details').locator('a').evaluateAll(nodes => nodes.map(node => node.href))
        assert.ok(links.includes(fixtures[locale].details[0].url), 'rendered href must equal the mail snapshot')
      }
      const filename = `${phase}-${locale}.png`
      await page.screenshot({ path: path.join(output, filename), fullPage: true, animations: 'disabled' })
      captures.push(filename)
    }
  }
  // Show the actual exported delivery HTML, never a re-created approximation.
  for (const locale of ['en', 'zh']) {
    await page.setContent(await readFile(path.join(output, `issue1166-${locale}.html`), 'utf8'), { waitUntil: 'networkidle' })
    assert.match(await page.locator('body').innerText(), /Concurrency limit of 20/)
    const filename = `mail-${locale}.png`
    await page.screenshot({ path: path.join(output, filename), fullPage: true })
    captures.push(filename)
  }
  assert.deepEqual(errors, [])
  await writeFile(path.join(output, 'ui-evidence.json'), JSON.stringify({ baseline, candidate, captures, styleChecks, errors, synthetic: true, externalNetwork: false,
    scope: 'Actual isolated report components and exported mail. Login/router/page/SQL tests execute separately; no browser-to-real-HTTP/DB chain is claimed.' }, null, 2))
} finally {
  await writeFile(path.join(output, 'ui-capture-status.json'), JSON.stringify({ baseline, candidate, captures, styleChecks, errors }, null, 2))
  await browser?.close()
  await server?.close()
  process.chdir(repo)
  await unlink(entry).catch(() => {})
  await rm(cacheDir, { recursive: true, force: true }) // only this script's own temporary directory
}
