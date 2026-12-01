import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { resolve, join } from 'node:path'
import { pathToFileURL } from 'node:url'

const root = resolve('frontend'), out = join(process.env.EVIDENCE_DIR, 'cn-refresh')
const { createServer } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')))
const { default: vue } = await import(pathToFileURL(join(root, 'node_modules/@vitejs/plugin-vue/dist/index.mjs')))
const { chromium } = await import(pathToFileURL(process.env.SUB2API_PLAYWRIGHT_MODULE))
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
// This fixture asserts the historical bug, so a moving PR base is not a red baseline.
const baseline = process.env.EVIDENCE_CN_REFRESH_BASE_SHA || '7cb006744619acba8f6920ca337e7319008a869a'
const component = join(root, 'src/components/admin/operations/AccountOpsBalanceStatus.vue')
const original = execFileSync('git', ['show', `${baseline}:frontend/src/components/admin/operations/AccountOpsBalanceStatus.vue`], { encoding: 'utf8' })
const origin = 'http://127.0.0.1:4312', entry = join(root, '.cn-refresh-preview.js')
let before = true, server, browser
mkdirSync(out, { recursive: true })
try {
  writeFileSync(entry, `
import {createApp,h,ref} from 'vue';import {createPinia} from 'pinia';
import {i18n,loadLocaleMessages} from '/src/i18n/index.ts';import {apiClient} from '/src/api/client.ts';
import Status from '/src/components/admin/operations/AccountOpsBalanceStatus.vue';import '/src/style.css';
const language=new URLSearchParams(location.search).get('lang')||'zh';await loadLocaleMessages(language);i18n.global.locale.value=language;
const saved={account_id:1,account_name:'CN fixture',platform:'deepseek',type:'apikey',balance:null,unit:'CNY',balance_status:'unknown',probe_enabled:false,received_at:null,usage_windows:[]};
const accounts=ref([{...saved}]);window.calls=[];let attempts=0;
apiClient.defaults.adapter=async c=>{
 window.calls.push({method:c.method,url:c.url});let data;
 if(c.method==='get')data={enabled:true};
 else if(c.method==='put'){saved.probe_enabled=true;data={enabled:true};}
 else if(c.url==='/admin/account-ops/accounts/1/balance/refresh'){
  attempts++;saved.balance_status=attempts===1?'ok':'failed';saved.balance=attempts===1?0:null;
  saved.received_at='2026-12-01T06:00:00Z';data={account_id:1,balance_status:saved.balance_status};
 }else if(c.url==='/admin/accounts/1/upstream-billing-probe'){
  saved.balance_status='unsupported';data={account_id:1,snapshot:{balance:{status:'unsupported'}}};
 }else throw new Error('Unexpected fixture request '+c.url);
 return {config:c,status:200,statusText:'OK',headers:{},data:{code:0,data}};
};
createApp({setup(){return()=>h('main',{class:'p-6 space-y-4'},[
 h('p',{},'CN balance refresh · actual component / synthetic API'),
 h(Status,{accounts:accounts.value,onUpdated:()=>accounts.value=[{...saved}]})
])}}).use(createPinia()).use(i18n).mount('#app');
  `)
  process.chdir(root)
  server = await createServer({ root, configFile: false, server: { host: '127.0.0.1', port: 4312, strictPort: true }, resolve: { alias: { '@': join(root, 'src') } }, plugins: [{ name: 'cn-refresh-baseline', enforce: 'pre', load(id) { if (before && id === component) return original }, configureServer(vite) {
    vite.middlewares.use((req, res, next) => {
      if (req.url?.split('?')[0] !== '/preview') return next()
      res.setHeader('Content-Type', 'text/html'); res.end('<!doctype html><html><meta charset="utf-8"><div id="app"></div><script type="module" src="/.cn-refresh-preview.js"></script></html>')
    })
  } }, vue()] })
  await server.listen(); browser = await chromium.launch({ headless: true })
  const captures = []
  for (const language of ['zh', 'en']) for (const phase of ['before', 'after']) {
    before = phase === 'before'; server.moduleGraph.invalidateAll()
    const context = await browser.newContext({ viewport: { width: 960, height: 600 } })
    await context.route('**/*', route => route.request().url().startsWith(origin) ? route.continue() : route.abort())
    const page = await context.newPage(), errors = []
    page.on('pageerror', error => errors.push(error.message))
    await page.goto(`${origin}/preview?lang=${language}`, { waitUntil: 'networkidle' })
    const button = page.getByTestId('refresh-balance-1')
    await button.waitFor()
    assert.equal(await page.evaluate(() => window.calls.length), 0)
    await page.screenshot({ path: join(out, `${phase}-${language}-initial.png`), fullPage: true })
    await button.click()
    await page.waitForFunction(() => window.calls.length === 3 && !document.querySelector('[data-testid="refresh-balance-1"]').disabled)
    const calls = await page.evaluate(() => window.calls)
    assert.deepEqual(calls.map(call => call.method), ['get', 'put', 'post'])
    assert.equal(calls[2].url, before ? '/admin/accounts/1/upstream-billing-probe' : '/admin/account-ops/accounts/1/balance/refresh')
    assert.equal((await page.getByTestId('balance-status-1').innerText()).includes('0.00 CNY'), !before)
    assert.equal(await page.getByRole('status').count(), before ? 1 : 0)
    await page.screenshot({ path: join(out, `${phase}-${language}-refreshed.png`), fullPage: true })
    if (!before) {
      await button.click()
      await page.getByRole('status').waitFor()
      assert.equal((await page.getByTestId('balance-status-1').innerText()).includes('0.00 CNY'), false)
      assert.equal(await page.evaluate(() => window.calls.filter(call => call.method === 'put').length), 1)
      await page.screenshot({ path: join(out, `${phase}-${language}-failed.png`), fullPage: true })
    }
    assert.deepEqual(errors, [])
    captures.push({ phase, language, source: before ? baseline : head, calls: await page.evaluate(() => window.calls) })
    await context.close()
  }
  writeFileSync(join(out, 'source.json'), JSON.stringify({ head, baseline, captures, scope: 'Actual BalanceStatus component and CSS; synthetic API responses and parent DTO reload. No live supplier, backend, full-page navigation or production validation.' }, null, 2))
} finally { await browser?.close(); await server?.close(); rmSync(entry, { force: true }) }
