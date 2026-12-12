// GitHub Actions only. Run from frontend/ with mode, evidence directory and exact source SHA.
// This synthetic parent mounts the real modal/status, translations and repository CSS.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { readFileSync, writeFileSync, mkdirSync, symlinkSync, realpathSync } from 'node:fs'
import { createRequire } from 'node:module'
import { resolve, join, dirname, sep } from 'node:path'
import { pathToFileURL } from 'node:url'

const [mode, evidence, expectedSHA] = process.argv.slice(2)
const baseline = 'f4ce2546904acecbc0c948738cc3bca070cf17b7'
assert.equal(process.env.GITHUB_ACTIONS, 'true', 'This harness runs only in remote CI')
assert.ok(['before', 'after'].includes(mode) && evidence && /^[a-f0-9]{40}$/.test(expectedSHA))
if (mode === 'before') assert.equal(expectedSHA, baseline)
else assert.equal(expectedSHA, process.env.CANDIDATE_SHA)
const frontend = process.cwd(), out = resolve(evidence)
assert.ok(out.startsWith(resolve(process.env.RUNNER_TEMP) + sep), 'Artifacts must stay outside the checkout')
const git = (...args) => execFileSync('git', args, { cwd: frontend, encoding: 'utf8' }).trim()
assert.equal(git('rev-parse', 'HEAD'), expectedSHA)
assert.equal(git('status', '--porcelain'), '', 'Source checkout must be clean')
mkdirSync(out, { recursive: true })
const fixture = join(out, mode + '-fixture')
mkdirSync(fixture, { recursive: true })
symlinkSync(join(frontend, 'src'), join(fixture, 'src'), 'dir')
symlinkSync(join(frontend, 'node_modules'), join(fixture, 'node_modules'), 'dir')
writeFileSync(join(fixture, 'package.json'), '{"type":"module"}\n', { flag: 'wx' })
const require = createRequire(join(frontend, 'package.json'))
const { createServer } = await import(pathToFileURL(join(dirname(require.resolve('vite/package.json')), 'dist/node/index.js')).href)
const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
const { chromium } = createRequire(resolve(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright')
const tailwind = (await import(pathToFileURL(join(frontend, 'tailwind.config.js')).href)).default
const manifest = {
  sha: expectedSHA, baseline, mode, screenshots: [], diagnostics: [], outcome: 'running',
  boundary: 'Real BulkEditAccountModal, BatchUpstreamWhitelistStatus when present, locales, CSS and Tailwind config. Synthetic parent host, administrator 9, account IDs 41/42/43 and changed selection 82. Axios fixture only; no backend, persistence, full AccountsView navigation or production acceptance.',
}
writeFileSync(join(fixture, 'index.html'), '<!doctype html><html lang="zh"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="data:"></head><body><div id="app"></div><script type="module" src="./entry.js"></script></body></html>', { flag: 'wx' })
writeFileSync(join(fixture, 'entry.js'), `
import {createApp,h,ref} from 'vue'
import {createPinia} from 'pinia'
import Modal from './src/components/account/BulkEditAccountModal.vue'
import {i18n,loadLocaleMessages} from './src/i18n'
import {useAuthStore} from './src/stores/auth'
import {apiClient} from './src/api/client'
import './src/style.css'
await loadLocaleMessages('zh');i18n.global.locale.value='zh'
window.calls=[];window.requests=[];window.bulkWrites=[];window.syncCompleted=0
const releases=new Map(),attempts=new Map()
window.releaseSync=()=>{for(const done of releases.values())done();releases.clear()}
apiClient.defaults.adapter=async config=>{
 const url=config.url;window.requests.push({method:config.method,url})
 let data={}
 const match=/^\\/admin\\/accounts\\/(\\d+)\\/models\\/sync-upstream$/.exec(url||'')
 if(config.method==='post'&&match){
  const id=Number(match[1]);window.calls.push(id)
  const attempt=(attempts.get(id)||0)+1;attempts.set(id,attempt)
  if(attempt===1)await new Promise(done=>releases.set(id,done))
  window.syncCompleted++;data=id===42&&attempt===1?{models:[],skipped:'empty'}:{models:['synthetic-'+id],applied:true,changed:true}
 }else if(config.method==='post'&&url==='/admin/accounts/bulk-update'){
  window.bulkWrites.push(JSON.parse(config.data));data={success:1,failed:0,results:[]}
 }else if(config.method!=='get')throw Error('Unexpected fixture write '+url)
 return {data:{code:0,data},status:200,statusText:'OK',headers:{},config}
}
const pinia=createPinia();useAuthStore(pinia).user={id:9,role:'admin'}
window.fixtureText={clearTitle:i18n.global.t('admin.accounts.batchUpstream.clearTitle',{count:3}),clearConfirm:i18n.global.t('admin.accounts.batchUpstream.clearConfirm'),cancel:i18n.global.t('common.cancel')}
createApp({setup(){
 const show=ref(true),ids=ref([41,42,43]),statusTarget=ref(null)
 return()=>h('main',{class:'mx-auto max-w-5xl p-4'},[
  h('h1',{class:'mb-3 text-xl font-semibold'},'账号管理 · 虚构数据预览'),
  h('p',{'data-testid':'fixture-selection',class:'mb-3 text-sm'},'当前选择：'+ids.value.join(', ')),
  h('div',{ref:statusTarget}),
  h('div',{class:'flex gap-2'},[
   h('button',{class:'btn btn-secondary','data-testid':'fixture-change-selection',onClick:()=>ids.value=[82]},'改选账号 #82'),
   h('button',{class:'btn btn-secondary','data-testid':'fixture-original-selection',onClick:()=>ids.value=[41,42,43]},'选择原批次账号'),
   h('button',{class:'btn btn-secondary','data-testid':'fixture-open',onClick:()=>show.value=true},'打开批量编辑')]),
  h(Modal,{show:show.value,accountIds:ids.value,selectedPlatforms:['anthropic'],selectedTypes:['apikey'],groups:[],proxies:[],${mode === 'after' ? 'batchStatusTarget:statusTarget.value,' : ''}onClose:()=>show.value=false})])
}}).use(pinia).use(i18n).mount('#app')
`, { flag: 'wx' })
let browser, server, context, activePage, activeDevice
const saveManifest = () => writeFileSync(join(out, mode + '-manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
saveManifest()
async function settle(page) {
  await page.evaluate(async () => {
    await document.fonts.ready
    await Promise.all(document.getAnimations().filter(a => a.effect.getTiming().iterations !== Infinity).map(a => a.finished.catch(() => {})))
  })
}
async function capture(page, name, viewport) {
  await settle(page)
  const path = join(out, mode + '-' + name + '.png')
  await page.screenshot({ path })
  manifest.screenshots.push({ name, viewport, sha256: createHash('sha256').update(readFileSync(path)).digest('hex'), requests: await page.evaluate(() => window.requests) })
  saveManifest()
}
try {
  server = await createServer({ root: fixture, publicDir: false, configFile: false, plugins: [vue()], cacheDir: join(out, 'vite-cache-' + mode),
    resolve: { alias: { '@': join(frontend, 'src'), 'vue-i18n': 'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js' }, dedupe: ['vue', 'pinia'] },
    define: { __INTLIFY_JIT_COMPILATION__: true },
    css: { postcss: { plugins: [require('tailwindcss')({ ...tailwind, content: [join(fixture, '*.html'), join(fixture, '*.js'), join(frontend, 'src/**/*.{vue,js,ts,jsx,tsx}')] }), require('autoprefixer')()] } },
    server: { host: '127.0.0.1', port: 0, fs: { allow: [frontend, fixture, realpathSync(join(frontend, 'node_modules'))] } } })
  await server.listen()
  browser = await chromium.launch({ headless: true })
  manifest.browser = browser.version()
  for (const [device, viewport] of [['desktop', { width: 1366, height: 900 }], ['mobile', { width: 390, height: 844 }]]) {
    activeDevice = device
    context = await browser.newContext({ viewport, reducedMotion: 'no-preference', serviceWorkers: 'block' })
    await context.tracing.start({ screenshots: true, snapshots: true, sources: true })
    const page = activePage = await context.newPage()
    page.setDefaultTimeout(15000)
    const errors = []
    const diagnostic = (kind, message) => manifest.diagnostics.push({ device, kind, message })
    page.on('pageerror', e => { errors.push(e.message); diagnostic('pageerror', e.message) })
    page.on('console', message => diagnostic('console-' + message.type(), message.text()))
    page.on('requestfailed', request => diagnostic('requestfailed', request.url() + ' ' + request.failure()?.errorText))
    page.on('response', response => { if (response.status() >= 400) diagnostic('http', response.status() + ' ' + response.url()) })
    await page.route('**/*', route => {
      const request = route.request()
      return new URL(request.url()).hostname === '127.0.0.1' && request.method() === 'GET' ? route.continue() : route.abort()
    })
    await page.goto(server.resolvedUrls.local[0])
    await page.getByTestId('batch-upstream-start').waitFor()
    assert.equal(await page.locator('.modal-overlay').evaluate(el => getComputedStyle(el).position), 'fixed', 'Real modal CSS must be applied')
    await page.getByTestId('batch-upstream-start').click()
    await page.waitForFunction(() => window.calls.length === 2)
    await page.getByRole('button', { name: 'Close modal', exact: true }).click()
    await page.getByTestId('fixture-change-selection').click()
    assert.equal(await page.getByTestId('fixture-selection').innerText(), '当前选择：82')
    const status = page.getByTestId('batch-upstream-status')
    assert.equal(await status.count(), mode === 'after' ? 1 : 0)
    if (mode === 'after') {
      await status.locator('summary').click()
      assert.ok(await status.locator('[data-sync-account="43"]').isVisible())
      assert.equal(await status.locator('[data-sync-account="82"]').count(), 0)
    }
    await capture(page, device + '-closed-running', viewport)
    await page.evaluate(() => window.releaseSync())
    await page.waitForFunction(() => window.calls.length === 3)
    await page.evaluate(() => window.releaseSync())
    if (mode === 'after') await page.getByTestId('batch-upstream-status-retry').waitFor()
    else await page.waitForFunction(() => window.syncCompleted === 3)
    await capture(page, device + '-closed-results', viewport)
    if (mode === 'after') {
      await page.getByTestId('batch-upstream-status-retry').click()
      await page.waitForFunction(() => window.calls.length === 4)
      await page.waitForFunction(() => !document.querySelector('[data-testid="batch-upstream-status-retry"]'))
      assert.deepEqual(await page.evaluate(() => window.calls), [41, 42, 43, 42])
      await capture(page, device + '-closed-retried', viewport)
    } else assert.deepEqual(await page.evaluate(() => window.calls), [41, 42, 43])
    await page.getByTestId('fixture-original-selection').click()
    await page.getByTestId('fixture-open').click()
    await page.locator('#bulk-edit-model-restriction-enabled').check()
    if (mode === 'before') await capture(page, device + '-empty-shared-draft', viewport)
    await page.locator('button[type="submit"][form="bulk-edit-account-form"]').click()
    if (mode === 'after') {
      const text = await page.evaluate(() => window.fixtureText)
      const confirm = page.getByRole('dialog', { name: text.clearTitle, exact: true })
      await confirm.waitFor()
      assert.deepEqual(await page.evaluate(() => window.bulkWrites), [])
      await capture(page, device + '-clear-confirmation', viewport)
      await confirm.getByRole('button', { name: text.cancel, exact: true }).click()
      await confirm.waitFor({ state: 'detached' })
      assert.deepEqual(await page.evaluate(() => window.bulkWrites), [])
      await page.locator('button[type="submit"][form="bulk-edit-account-form"]').click()
      await confirm.waitFor()
      await confirm.getByRole('button', { name: text.clearConfirm, exact: true }).click()
    }
    await page.waitForFunction(() => window.bulkWrites.length === 1)
    const writes = await page.evaluate(() => window.bulkWrites)
    assert.deepEqual(writes[0].credentials.model_mapping, {})
    assert.deepEqual(writes[0].account_ids, [41, 42, 43])
    assert.deepEqual(errors, [])
    await context.tracing.stop({ path: join(out, mode + '-' + device + '-trace.zip') })
    await context.close()
    context = activePage = undefined
  }
  manifest.outcome = 'passed'
} catch (error) {
  manifest.outcome = 'failed'
  manifest.error = error.stack || String(error)
  if (activePage) {
    await activePage.screenshot({ path: join(out, mode + '-' + activeDevice + '-failure.png') }).catch(() => {})
    await activePage.evaluate(() => ({ calls: window.calls, requests: window.requests, bulkWrites: window.bulkWrites }))
      .then(state => { manifest.failureState = state }).catch(() => {})
  }
  throw error
} finally {
  if (context) await context.tracing.stop({ path: join(out, mode + '-' + activeDevice + '-trace.zip') }).catch(() => {})
  saveManifest()
  await browser?.close()
  await server?.close()
}
