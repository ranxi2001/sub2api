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
const output = process.env.OPS_REPORT_EVIDENCE_DIR
assert.ok(output, 'OPS_REPORT_EVIDENCE_DIR is required')
assert.ok(process.env.SUB2API_PLAYWRIGHT_MODULE, 'Use the existing isolated Playwright installation')
const requireFrontend = createRequire(path.join(root, 'package.json'))
const { createServer } = requireFrontend('vite'), vue = requireFrontend('@vitejs/plugin-vue')
const { chromium } = await import(pathToFileURL(process.env.SUB2API_PLAYWRIGHT_MODULE).href)
const baseline = '239c40186d43cd78f35a33345327a9f71bc345ad'
const candidate = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
const entryName = `.issue1166-preview-${process.pid}.js`, entry = path.join(root, entryName)
const cacheDir = await mkdtemp(path.join(tmpdir(), 'issue1166-ui-'))
const origin = 'http://127.0.0.1:4316', errors = [], captures = []
const sources = ['frontend/src/components/admin/usage/ErrorRequestInsights.vue', 'frontend/src/i18n/locales/en/errorInsights.ts', 'frontend/src/i18n/locales/zh/errorInsights.ts']
let before = true, browser, server
await mkdir(output, { recursive: true })
try {
  const fixtures = Object.fromEntries(await Promise.all(['en', 'zh'].map(async locale => [locale, JSON.parse(await readFile(path.join(output, `issue1166-${locale}.json`), 'utf8'))])))
  await writeFile(entry, `
import {createApp,h} from 'vue';import {createPinia} from 'pinia';
import {i18n,loadLocaleMessages} from '/src/i18n/index.ts';
import {useAuthStore} from '/src/stores/auth.ts';
import Report from '/src/components/admin/usage/ErrorRequestInsights.vue';import '/src/style.css';
const locale=new URL(location.href).searchParams.get('lang')||'en';await loadLocaleMessages(locale);i18n.global.locale.value=locale;
const pinia=createPinia();const auth=useAuthStore(pinia);auth.user={id:41,role:'admin',email:'admin@example.invalid'};
const data=${JSON.stringify(fixtures)}[locale];
createApp({render:()=>h('main',{class:'p-6'},[h('p','Synthetic isolated fixture'),h(Report,{data,loading:false,failed:false})])}).use(pinia).use(i18n).mount('#app');
`)
  server = await createServer({ root, configFile: false, cacheDir,
    resolve: { alias: { '@': path.join(root, 'src') } },
    plugins: [{ name: 'issue1166-isolated-before-after', enforce: 'pre', load(id) {
      const source = sources.find(file => id === path.join(repo, file))
      if (before && source) return execFileSync('git', ['show', `${baseline}:${source}`], { encoding: 'utf8' })
    }, configureServer(vite) { vite.middlewares.use((req, res, next) => {
      if (req.url === '/' || req.url?.startsWith('/?')) {
        res.setHeader('Content-Type', 'text/html')
        res.end('<!doctype html><html><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="app"></div><script type="module" src="/' + entryName + '"></script></body></html>')
      } else if (req.url === '/favicon.ico') { res.statusCode = 204; res.end() } else next()
    }) } }, vue()],
    server: { host: '127.0.0.1', port: 4316, strictPort: true }, optimizeDeps: { entries: [], include: ['vue', 'pinia', 'vue-i18n', 'axios'] },
  })
  await server.listen()
  browser = await chromium.launch({ headless: true })
  const page = await browser.newPage({ viewport: { width: 1600, height: 1100 }, timezoneId: 'UTC' })
  page.on('pageerror', error => errors.push(error.message))
  await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  for (const phase of ['before', 'after']) {
    before = phase === 'before'
    server.moduleGraph.invalidateAll()
    for (const locale of ['en', 'zh']) {
      await page.goto(`${origin}/?lang=${locale}`, { waitUntil: 'networkidle' })
      await page.getByTestId('error-request-insights').waitFor()
      assert.equal(await page.getByTestId('error-report-details').count(), before ? 0 : 1)
      if (!before) {
        assert.match(await page.getByTestId('error-report-details').innerText(), /Concurrency limit of 20/)
        const links = await page.getByTestId('error-report-details').locator('a').evaluateAll(nodes => nodes.map(node => node.href))
        assert.ok(links.includes(fixtures[locale].details[0].url), 'rendered href must equal the mail snapshot')
      }
      const filename = `${phase}-${locale}.png`
      await page.screenshot({ path: path.join(output, filename), fullPage: true })
      captures.push(filename)
    }
  }
  assert.deepEqual(errors, [])
  await writeFile(path.join(output, 'ui-evidence.json'), JSON.stringify({ baseline, candidate, captures, errors, synthetic: true, externalNetwork: false }, null, 2))
} finally {
  await browser?.close()
  await server?.close()
  await unlink(entry).catch(() => {})
  await rm(cacheDir, { recursive: true, force: true }) // only this script's own temporary directory
}
