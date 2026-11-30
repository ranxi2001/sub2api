// Actual customer component/CSS, synthetic API data, no production access.
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
const [repoArg, outputArg] = process.argv.slice(2)
const repo = resolve(repoArg), root = join(repo, 'frontend'), output = resolve(outputArg)
const req = createRequire(join(root, 'package.json'))
const { createServer } = await import(pathToFileURL(join(dirname(req.resolve('vite/package.json')), 'dist/node/index.js')).href)
const vue = (await import(pathToFileURL(req.resolve('@vitejs/plugin-vue')).href)).default
const { chromium } = await import(pathToFileURL(process.env.SUB2API_PLAYWRIGHT_MODULE).href)
const head = execFileSync('git', ['rev-parse', 'HEAD'], { cwd: repo, encoding: 'utf8' }).trim()
const cacheDir = mkdtempSync(join(tmpdir(), 'vip-user-'))
const entryName = `.vip-user-${process.pid}.js`, entry = join(root, entryName)
const origin = 'http://127.0.0.1:4301', errors = [], captures = []
let server, browser
mkdirSync(output, { recursive: true })
try {
  writeFileSync(entry, `
import { createApp, h } from 'vue';
import { createI18n } from 'vue-i18n';
import { apiClient } from '/src/api/client.ts';
import Credit from '/src/components/user/UserAutoCredit.vue';
import zh from '/src/i18n/locales/zh/index.ts';
import en from '/src/i18n/locales/en/index.ts';
import '/src/style.css';
const params = new URLSearchParams(location.search);
const scenario = params.get('scenario');
const ordinary = scenario === 'ordinary';
const state = {enabled:!ordinary,outstanding:scenario==='paid'||ordinary?'0.00000000':'200.00000001',entries:ordinary?[]:[{id:2,amount:'200.00000001',status:scenario==='paid'?'settled':'pending',created_at:'2026-12-01T00:00:00Z',settled_at:null},{id:1,amount:'100.00000000',status:'settled',created_at:'2026-11-30T00:00:00Z',settled_at:'2026-11-30T01:00:00Z'}],has_more:false,next_before_id:0};
apiClient.defaults.adapter=async config=>{
if(config.method!=='get'||config.url!=='/user/auto-credit')throw Error('Unexpected API '+config.url);
window.creditLoaded=true;
return {config,status:200,statusText:'OK',headers:{},data:{code:0,data:state}};
};
createApp({render:()=>h('main',{class:'mx-auto max-w-2xl p-6'},[h(Credit,{showHistory:scenario!=='profile'})])}).use(createI18n({legacy:false,locale:params.get('lang')||'zh',messages:{zh,en}})).mount('#app');
`, { flag: 'wx' })
  process.chdir(root)
  server = await createServer({ root, configFile: false, cacheDir,
    resolve: { alias: { '@': join(root, 'src') } },
    plugins: [vue(), { name: 'vip-user-preview', configureServer(vite) {
      vite.middlewares.use((request, response, next) => {
        if (request.url === '/' || request.url?.startsWith('/?')) {
          response.setHeader('Content-Type', 'text/html')
          response.end('<!doctype html><html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="app"></div><script type="module" src="/' + entryName + '"></script></html>')
        } else if (request.url === '/favicon.ico') { response.statusCode = 204; response.end() } else next()
      })
    } }],
    server: { host: '127.0.0.1', port: 4301, strictPort: true },
    optimizeDeps: { entries: [], include: ['vue', 'pinia', 'vue-i18n', 'vue-router', 'axios'] }
  })
  await server.listen()
  browser = await chromium.launch({ headless: true })
  for (const lang of ['zh', 'en']) {
    for (const scenario of ['profile', 'pending', 'paid', 'ordinary', 'mobile']) {
      const page = await browser.newPage({ viewport: { width: scenario === 'mobile' ? 390 : 1000, height: 700 }, timezoneId: 'UTC' })
      page.on('pageerror', e => errors.push(e.message))
      await page.route('**/*', route => {
        if (new URL(route.request().url()).origin === origin) return route.continue()
        errors.push('Blocked external request'); return route.abort()
      })
      await page.goto(origin + '/?lang=' + lang + '&scenario=' + scenario, { waitUntil: 'networkidle' })
      await page.waitForFunction(() => window.creditLoaded)
      if (scenario === 'ordinary') {
        if (await page.locator('[data-testid="user-auto-credit"]').count()) throw Error('Ordinary user sees credit panel')
      } else {
        await page.locator('[data-testid="auto-credit-outstanding"]').waitFor()
        if (scenario !== 'profile') {
          const title = scenario === 'paid'
            ? (lang === 'zh' ? '垫付充值（已付）' : 'Advance top-up (paid)')
            : (lang === 'zh' ? '垫付充值（待付）' : 'Advance top-up (unpaid)')
          await page.getByText(title, { exact: true }).first().waitFor()
        }
        if (await page.evaluate(() => document.documentElement.scrollWidth > innerWidth)) throw Error('Horizontal overflow')
      }
      const file = lang + '-' + scenario + '.png'
      await page.screenshot({ path: join(output, file), fullPage: true })
      captures.push({ file, source: head, lang, scenario })
      await page.close()
    }
  }
  if (errors.length) throw Error(errors.join('\n'))
  writeFileSync(join(output, 'evidence.json'), JSON.stringify({ head, captures, scope: 'Actual customer credit component; synthetic API; full-page navigation and production not tested' }, null, 2))
} finally {
  await browser?.close(); await server?.close()
  rmSync(entry, { force: true }); rmSync(cacheDir, { recursive: true, force: true })
}
