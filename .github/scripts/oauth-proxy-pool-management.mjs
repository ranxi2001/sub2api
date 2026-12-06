// Real IP management page and fixed v2.27.3 component, synthetic API only.
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { execFileSync } from 'node:child_process'
import path from 'node:path'
import fs from 'node:fs/promises'
const root = process.cwd(), frontend = path.join(root, 'frontend')
const requireFrontend = createRequire(path.join(frontend, 'package.json'))
const { createServer } = requireFrontend('vite')
const vueModule = requireFrontend('@vitejs/plugin-vue'), vue = vueModule.default || vueModule
const { chromium } = createRequire(path.join(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright')
const output = process.env.PROXY_SCREENSHOT_DIR
await fs.mkdir(output, { recursive: true })
execFileSync('git', ['fetch', '--depth=1', 'origin', 'refs/tags/v2.27.3'], { cwd: root, stdio: 'pipe' })
const baselineSHA = execFileSync('git', ['rev-parse', 'FETCH_HEAD^{commit}'], { cwd: root, encoding: 'utf8' }).trim()
assert.equal(baselineSHA, '62178eeb374d8d6c62c48bdbb1987eb11a5c99fe')
const baselinePath = path.join(frontend, '.oauth-pool-baseline.vue')
await fs.writeFile(baselinePath, execFileSync('git', ['show', `${baselineSHA}:frontend/src/components/admin/operations/OAuthInitialProxyPool.vue`], { cwd: root }))
const html = `<!doctype html><meta charset="utf-8"><div id="app"></div><script type="module">
import {createApp,h,ref} from 'vue';import {createPinia} from 'pinia';import {createRouter,createMemoryHistory} from 'vue-router';
import Proxies from '/src/views/admin/ProxiesView.vue';import Pool from '/src/components/admin/operations/OAuthInitialProxyPool.vue';import Before from '/.oauth-pool-baseline.vue';
import {useAuthStore} from '/src/stores/auth.ts';import {i18n,loadLocaleMessages} from '/src/i18n/index.ts';import '/src/style.css';
await loadLocaleMessages('zh');i18n.global.locale.value='zh';
const query=new URLSearchParams(location.search),pinia=createPinia(),router=createRouter({history:createMemoryHistory(),routes:[{path:'/admin/proxies',component:Proxies}]});
await router.push('/admin/proxies');await router.isReady();
const app=createApp({setup(){const ids=ref(Array.from({length:200},(_,i)=>i+1));return()=>query.has('before')?h('main',{class:'mx-auto max-w-3xl p-8'},[h('h1',{class:'mb-5 text-2xl font-semibold'},'OAuth 账户首次配置 · v2.27.3'),h(Before,{enabled:true,modelValue:ids.value,userId:41,'onUpdate:modelValue':v=>ids.value=v})]):query.has('summary')?h('main',{class:'mx-auto max-w-3xl p-8'},[h('h1',{class:'mb-5 text-2xl font-semibold'},'OAuth 账户首次配置'),h(Pool,{enabled:true,modelValue:ids.value,userId:41})]):h(Proxies)}});
app.use(pinia).use(i18n).use(router);useAuthStore().user={id:41,role:'admin',email:'fixture@example.test'};app.mount('#app');</script>`
process.chdir(frontend)
const server = await createServer({ root: frontend, configFile: false, envFile: false,
 define: { __INTLIFY_JIT_COMPILATION__: true, 'import.meta.env.VITE_API_BASE_URL': JSON.stringify('/api/v1') },
 plugins: [vue(), { name: 'oauth-pool-page-fixture',
  resolveId(id) { if (id === 'fixture-layout') return '\0fixture-layout' },
  load(id) { if (id === '\0fixture-layout') return `import {h} from 'vue'; export default {setup(_,ctx){return()=>h('main',{class:'h-screen bg-gray-50 p-6 dark:bg-dark-900'},ctx.slots.default?.())}}` },
  configureServer(vite) { vite.middlewares.use((req, res, next) => { if (req.url?.split('?')[0] !== '/') return next(); res.setHeader('Content-Type', 'text/html'); void vite.transformIndexHtml('/', html).then(value => res.end(value)) }) }
 }],
 resolve: { alias: [{ find: '@/components/layout/AppLayout.vue', replacement: 'fixture-layout' }, { find: '@', replacement: path.join(frontend, 'src') }, { find: 'vue-i18n', replacement: 'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js' }] },
 optimizeDeps: { entries: [], include: ['vue', 'pinia', 'vue-i18n', 'vue-router', 'axios'] },
 server: { host: '127.0.0.1', port: 4188, strictPort: true }
})
await server.listen()
const browser = await chromium.launch({ headless: true })
try {
 const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } })
 const errors = []; page.on('pageerror', e => errors.push(String(e)))
 const proxies = Array.from({ length: 212 }, (_, i) => ({ id: i + 1, name: `CSV-US-${String(i + 1).padStart(3, '0')}`, host: `198.51.100.${i + 1}`, port: 8080, protocol: 'http', status: 'active', initial_static_eligible: true, fallback_mode: 'none', account_count: 0, oauth_usage_today: 0, country: 'US', created_at: '2026-12-06T00:00:00Z' }))
 proxies.push({ ...proxies[0], id: 999, name: 'Existing pool member', host: '203.0.113.9' })
 let config = { static_proxy_ids: [999], revision: 'before', auto_proxy_enabled: true, enabled: true, platform: 'openai', priority: 17 }, saves = 0
 await page.route('**/*', async route => {
  const url = new URL(route.request().url())
  if (url.origin !== 'http://127.0.0.1:4188') return route.abort()
  const send = data => route.fulfill({ json: { code: 0, data } })
  if (url.pathname === '/api/v1/admin/account-ops/auto-config') {
   if (route.request().method() === 'PUT') {
    const body = route.request().postDataJSON(); assert.deepEqual(Object.keys(body).sort(), ['revision', 'static_proxy_ids']); assert.equal(body.revision, config.revision)
    config = { ...config, ...body, revision: `save-${++saves}` }
   }
   return send(config)
  }
  if (url.pathname === '/api/v1/admin/proxies/all') return send(proxies)
  if (url.pathname === '/api/v1/admin/proxies') {
   const rows = proxies.filter(p => p.name.toLowerCase().includes((url.searchParams.get('search') || '').toLowerCase()))
   const current = Number(url.searchParams.get('page') || 1), size = Number(url.searchParams.get('page_size') || 20)
   return send({ items: rows.slice((current - 1) * size, current * size), total: rows.length, pages: Math.ceil(rows.length / size), page: current, page_size: size })
  }
  if (url.pathname.startsWith('/api/v1/')) return send({})
  return route.continue()
 })
 await page.goto('http://127.0.0.1:4188/?before=1'); await page.getByTestId('static-proxy-1').waitFor()
 await page.screenshot({ path: path.join(output, 'before-autoconfig.png') })
 await page.goto('http://127.0.0.1:4188/?summary=1'); await page.getByTestId('manage-oauth-pool').waitFor()
 assert.equal(await page.locator('input[type=checkbox]').count(), 1)
 await page.screenshot({ path: path.join(output, 'after-autoconfig.png') })
 await page.goto('http://127.0.0.1:4188/')
 await page.getByTestId('oauth-pool-add').waitFor()
 await page.locator('input[type=text]').first().fill('CSV-US')
 await page.waitForResponse(r => r.url().includes('/admin/proxies?') && r.url().includes('CSV-US'))
 await page.getByTestId('oauth-pool-add').click()
 await page.waitForFunction(() => document.querySelector('[data-testid=oauth-pool-management] [role=status]')?.textContent?.includes('213'))
 assert.equal(config.static_proxy_ids.length, 213); assert.equal(config.priority, 17); assert.equal(saves, 1)
 await page.getByRole('button', { name: 'OAuth 账号代理池', exact: true }).click()
 await page.getByTestId('oauth-pool-remove').waitFor(); await page.waitForTimeout(400)
 await page.screenshot({ path: path.join(output, 'ip-management-oauth-pool.png') })
 await page.evaluate(() => document.documentElement.classList.add('dark'))
 await page.setViewportSize({ width: 390, height: 844 }); await page.screenshot({ path: path.join(output, 'ip-management-mobile-dark.png') })
 assert.deepEqual(errors, [])
 await fs.writeFile(path.join(output, 'README.txt'), `Actual ProxiesView and OAuthInitialProxyPool; synthetic API, layout shell stubbed. Before component from ${baselineSHA}. No production navigation or upstream inference tested.\nHead ${execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' }).trim()}\n212 filtered proxies added across all pages; existing member and priority retained.\n`)
} finally { await browser.close(); await server.close(); await fs.rm(baselinePath, { force: true }) }
