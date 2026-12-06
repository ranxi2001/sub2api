// Offline evidence: immutable before/after Dashboard + all four real dashboard children and CSS.
// The outer AppLayout is a preview shell; auth and API boundaries use synthetic fixtures.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { mkdirSync, readFileSync, writeFileSync, symlinkSync, realpathSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const local = process.env.LOCAL_EVIDENCE === '1'
assert(local || process.env.CI === 'true', 'Use CI or explicit LOCAL_EVIDENCE=1')
const git = (...args) => execFileSync('git', args, { encoding: 'utf8' }).trim()
const head = process.env.CANDIDATE_SHA, base = 'acc68be3e3aa885a09dcf200836ed88f04bf9c01'
assert.equal(git('rev-parse', 'HEAD'), head)
const output = process.env.EVIDENCE_DIR
mkdirSync(output, { recursive: true })
const manifest = { head, base, environment: local ? 'local-authorized' : 'github-actions', synthetic: true, boundary: 'Actual Dashboard and all dashboard children/CSS; preview layout shell, mocked auth/API; no backend, login, payment or production verification', scenarios: [], errors: [], passed: false }
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')).href)
const mock = `
import {defineStore} from 'pinia'; import {computed,ref} from 'vue';
// Each scenario has a fresh browser context. Persist only the fixture gate so a
// Vite dependency reload cannot strand requests after the loading screenshot.
const gateKey='customer-summary-initial-released';
let release;const initial=new Promise(r=>{release=r});
if(sessionStorage.getItem(gateKey)==='1')release();
const state=window.__fixture={delay:30,fail:{},calls:[],revision:1,releaseInitial:()=>{sessionStorage.setItem(gateKey,'1');release()}};
const stats=()=>({total_api_keys:2,active_api_keys:2,total_requests:42,total_input_tokens:12000,total_output_tokens:4000,total_cache_creation_tokens:1000,total_cache_read_tokens:6000,total_tokens:23000,total_cost:2,total_actual_cost:1,today_requests:8,today_input_tokens:2000,today_output_tokens:1000,today_cache_creation_tokens:200,today_cache_read_tokens:500,today_tokens:3700,today_cost:0.8,today_actual_cost:0.4,average_duration_ms:450,rpm:2,tpm:100,by_platform:[{platform:'openai',total_requests:42,total_tokens:23000,total_actual_cost:1,today_requests:8,today_tokens:3700,today_actual_cost:0.4}]});
async function call(kind,params={},config={}){const revision=state.revision,delay=state.delay,fail=state.fail[kind];const item={kind,params,revision,aborted:false};state.calls.push(item);config.signal?.addEventListener('abort',()=>{item.aborted=true});await initial;await new Promise(r=>setTimeout(r,delay));if(fail)throw Error('Synthetic failure');if(kind==='stats')return stats();if(kind==='trend')return {trend:[{date:params.end_date,input_tokens:2000,output_tokens:1000,cache_creation_tokens:200,cache_read_tokens:500,total_tokens:3700,requests:8,cost:0.8,actual_cost:0.4}]};if(kind==='models')return {models:[{model:'fixture-model-'+revision,requests:8,total_tokens:3700,cost:0.8,actual_cost:0.4}]};return {items:[{id:revision,model:'fixture-model-'+revision,created_at:(params.end_date||'2026-12-06')+'T10:00:00Z',actual_cost:0.4,total_cost:0.8,input_tokens:2000,output_tokens:1000}],pages:1};}
export const usageAPI={getDashboardStats:(config)=>call('stats',{},config),getDashboardTrend:(p,c)=>call('trend',p,c),getDashboardModels:(p,c)=>call('models',p,c),query:(p,c)=>call('recent',p,c),getByDateRange:(start_date,end_date)=>call('recent',{start_date,end_date})};
export const getMyPlatformQuotas=async()=>({platform_quotas:[]});
export const keysAPI={list:async()=>({items:[],pages:1})};
export const useAuthStore=defineStore('auth',()=>{const user=ref({id:101,balance:50,role:'user'});const isAuthenticated=computed(()=>!!user.value);const isSimpleMode=ref(false);return {user,isAuthenticated,isSimpleMode,refreshUser:async()=>user.value,logout:async()=>{user.value=null}}});
export const useAppStore=defineStore('app',()=>({cachedPublicSettings:{server_timezone:'Asia/Shanghai',server_utc_offset:'+08:00'}}));
`
const shell = `import {h} from 'vue'; export default {setup(_,{slots}){return()=>h('main',{class:'mx-auto max-w-7xl p-4 text-gray-900 dark:text-gray-100'},[h('p',{class:'mb-4 text-sm'},'Offline dashboard preview · synthetic data'),slots.default?.()])}}`
const browser = await chromium.launch({ headless: true })
let activePage
try {
  for (const mode of ['before', 'after']) {
    const revision = mode === 'before' ? base : head
    const tree = join(process.env.RUNNER_TEMP, 'customer-summary-' + mode + '-' + Date.now())
    mkdirSync(tree, { recursive: true })
    execFileSync('git', ['archive', '--format=tar', '--output=' + join(tree, 'source.tar'), revision])
    execFileSync('tar', ['-xf', join(tree, 'source.tar'), '-C', tree])
    const root = realpathSync(join(tree, 'frontend'))
    for (const file of ['package.json', 'pnpm-lock.yaml']) assert(readFileSync(join(root, file)).equals(readFileSync(join('frontend', file))))
    symlinkSync(resolve(process.env.CUSTOMER_UI_NODE_MODULES || 'frontend/node_modules'), join(root, 'node_modules'), 'dir')
    writeFileSync(join(root, '.ci-customer.mjs'), readFileSync('.github/scripts/customer-summary-fixture.mjs'))
    const require = createRequire(join(root, 'package.json'))
    const { createServer } = require('vite'), vue = require('@vitejs/plugin-vue').default
    const theme = (await import(pathToFileURL(join(root, 'tailwind.config.js')).href)).default
    const html = '<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="data:,"></head><body><div id="app"></div><script type="module" src="/.ci-customer.mjs"></script></body></html>'
    const server = await createServer({ root, configFile: false, cacheDir: join(process.env.CUSTOMER_UI_CACHE || join(tree, 'vite-cache'), mode), plugins: [vue(), {
      name: 'customer-fixture',
      resolveId(id) { if (id.startsWith('virtual:customer-')) return '\0' + id },
      load(id) { if (id === '\0virtual:customer-api') return mock; if (id === '\0virtual:customer-layout') return shell },
      configureServer(vite) { vite.middlewares.use((req, res, next) => { if (req.url?.split('?')[0] !== '/') return next(); res.setHeader('Content-Type', 'text/html'); void vite.transformIndexHtml('/', html).then(text => res.end(text)) }) }
    }], resolve: { alias: [
      ...['api/usage', 'api/user', 'api/keys', 'stores/auth', 'stores/app'].map(id => ({ find: '@/'+id, replacement: 'virtual:customer-api' })),
      { find: '@/components/layout/AppLayout.vue', replacement: 'virtual:customer-layout' },
      { find: '@', replacement: join(root, 'src') }
    ] }, css: { postcss: { plugins: [require('tailwindcss')({ ...theme, content: [join(root, 'src/**/*.{vue,ts,js}'), join(root, '.ci-customer.mjs')] }), require('autoprefixer')()] } },
    optimizeDeps: { noDiscovery: true, include: ['vue', 'pinia', 'vue-router', 'vue-i18n', 'chart.js', 'vue-chartjs'] },
    server: { host: '127.0.0.1', port: 4183, strictPort: true } })
    await server.listen()
    try {
      for (const [locale, dark, width] of [['zh', false, 1280], ['zh', true, 390], ['en', false, 1280]]) {
        const context = await browser.newContext({ viewport: { width, height: 1000 }, timezoneId: 'UTC', reducedMotion: 'reduce' })
        await context.route('**/*', route => new URL(route.request().url()).hostname === '127.0.0.1' ? route.continue() : route.abort())
        const page = activePage = await context.newPage()
        page.setDefaultTimeout(20000)
        page.on('pageerror', e => manifest.errors.push(e.message))
        const prefix = mode + '-' + locale + '-' + (dark ? 'dark-mobile' : 'light-desktop')
        const snapshot = async state => {
          await page.evaluate(async () => { await document.fonts.ready; await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))) })
          await page.screenshot({ path: join(output, prefix + '-' + state + '.png'), fullPage: true, animations: 'disabled' })
          manifest.scenarios.push({ revision, prefix, state, calls: await page.evaluate(() => window.__fixture.calls) })
        }
        await page.goto('http://127.0.0.1:4183/?locale=' + locale + '&dark=' + Number(dark), { waitUntil: 'networkidle' })
        await page.waitForFunction(() => window.__fixture?.calls.length > 0)
        if (mode === 'after') {
          await page.getByTestId('summary-skeleton').waitFor()
          await page.getByText(/Asia\/Shanghai · UTC\+08:00/).waitFor()
          await snapshot('loading')
        }
        await page.evaluate(() => window.__fixture.releaseInitial())
        // Reproduce the optimizer reload deterministically after releasing the gate.
        // The skeleton assertion above still runs in every fresh after-context.
        await page.reload({ waitUntil: 'networkidle' })
        await page.getByText('fixture-model-1', { exact: true }).first().waitFor()
        assert.equal(await page.locator('main').evaluate(el => getComputedStyle(el).paddingTop), '16px', 'Real Tailwind CSS must apply')
        await snapshot('loaded-after-reload')
        if (mode === 'after') {
          await page.evaluate(() => { window.__fixture.delay = 30; window.__fixture.fail = { stats: true, trend: true, recent: true } })
          await page.getByRole('button', { name: locale === 'zh' ? '刷新' : 'Refresh', exact: true }).first().click()
          for (const id of ['summary-error', 'charts-error', 'recent-error']) await page.getByTestId(id).waitFor()
          await snapshot('partial-failure-retained')
          await page.evaluate(() => { window.__fixture.fail = {} })
          for (const id of ['summary-error', 'charts-error', 'recent-error']) {
            await page.getByTestId(id).getByRole('button').click()
            await page.getByTestId(id).waitFor({ state: 'detached' })
          }
          await page.waitForTimeout(100)
          await snapshot('retry-recovered')
          // Real calendar interaction creates overlapping requests. The fixture ignores abort.
          await page.evaluate(() => { window.__fixture.delay = 500; window.__fixture.revision = 2 })
          await page.locator('.date-picker-trigger').click()
          await page.locator('.date-picker-preset').filter({ hasText: locale === 'zh' ? /^今天$/ : /^Today$/ }).click()
          await page.locator('.date-picker-apply').click()
          await page.evaluate(() => { window.__fixture.delay = 20; window.__fixture.revision = 3 })
          await page.locator('.date-picker-trigger').click()
          await page.locator('.date-picker-preset').filter({ hasText: locale === 'zh' ? /^昨天$/ : /^Yesterday$/ }).click()
          await page.locator('.date-picker-apply').click()
          await page.getByText('fixture-model-3', { exact: true }).first().waitFor()
          await page.waitForTimeout(600)
          assert.equal(await page.getByText('fixture-model-2', { exact: true }).count(), 0)
          assert((await page.evaluate(() => window.__fixture.calls)).some(c => c.revision === 2 && c.aborted))
          await snapshot('latest-date-wins')
          await page.evaluate(() => { window.__fixture.delay = 500 })
          await page.getByRole('button', { name: locale === 'zh' ? '刷新' : 'Refresh', exact: true }).first().click()
          await page.evaluate(() => window.__unmount())
          assert((await page.evaluate(() => window.__fixture.calls)).some(c => c.aborted))
        }
        await context.close(); activePage = null
      }
    } finally { await server.close() }
  }
  assert.deepEqual(manifest.errors, [])
  manifest.passed = true
} catch (e) {
  manifest.errors.push(String(e.stack || e))
  if (activePage) await activePage.screenshot({ path: join(output, 'failure.png'), fullPage: true }).catch(() => {})
  throw e
} finally {
  writeFileSync(join(output, 'verification.json'), JSON.stringify(manifest, null, 2))
  await browser.close()
}
