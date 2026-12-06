// Real Vue component with synthetic proxy API; never contact a live backend.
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
const html = `<!doctype html><meta charset="utf-8"><div id="app"></div><script type="module">
import {createApp,ref,h} from 'vue';import {createPinia} from 'pinia';
import Pool from '/src/components/admin/operations/OAuthInitialProxyPool.vue';
import TwoFA from '/src/components/account/OpenAITwoFAImport.vue';
import Toast from '/src/components/common/Toast.vue';import apiClient from '/src/api/client.ts';
import {i18n,loadLocaleMessages} from '/src/i18n/index.ts';import '/src/style.css';
await loadLocaleMessages('zh');i18n.global.locale.value='zh';
createApp({setup(){const enabled=ref(false),ids=ref([]);return ()=>new URLSearchParams(location.search).has('twofa')?h('main',{class:'mx-auto max-w-3xl p-8'},[h('h1',{class:'mb-6 text-2xl font-semibold'},'2FA 登录导入'),h(TwoFA,{importCredential:async()=> 'created'})]):h('main',{class:'mx-auto max-w-3xl p-8'},[h('h1',{class:'mb-6 text-2xl font-semibold'},'OAuth 账户首次配置'),h(Pool,{enabled:enabled.value,modelValue:ids.value,userId:41,'onUpdate:enabled':v=>enabled.value=v,'onUpdate:modelValue':v=>ids.value=v}),h('button',{'data-testid':'exhaust-pool',class:'btn btn-secondary mt-4',onClick:()=>apiClient.post('/admin/openai/refresh-token',{}).catch(()=>{})},'模拟 IP 池耗尽'),h(Toast)])}}).use(i18n).use(createPinia()).mount('#app');</script>`
process.chdir(frontend)
const server = await createServer({ root: frontend, configFile: false, envFile: false,
 define: { __INTLIFY_JIT_COMPILATION__: true, 'import.meta.env.VITE_API_BASE_URL': JSON.stringify('/api/v1') },
 plugins: [vue(), { name: 'static-proxy-fixture', configureServer(vite) { vite.middlewares.use((req, res, next) => {
 if (req.url?.split('?')[0] !== '/') return next(); res.setHeader('Content-Type', 'text/html'); void vite.transformIndexHtml('/', html).then(value => res.end(value))
 }) } }],
 resolve: { alias: [{ find: '@', replacement: path.join(frontend, 'src') }, { find: 'vue-i18n', replacement: 'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js' }] },
 optimizeDeps: { entries: [], include: ['vue', 'pinia', 'vue-i18n', 'axios'] },
 server: { host: '127.0.0.1', port: 4186, strictPort: true }
})
await server.listen()
const browser = await chromium.launch({ headless: true })
try {
 const page = await browser.newPage({ viewport: { width: 1080, height: 650 } })
 const errors = []; page.on('pageerror', error => { errors.push(String(error)); console.error(error) })
 await page.route('**/*', async route => {
  const url = new URL(route.request().url())
  if (url.origin !== 'http://127.0.0.1:4186') return route.abort()
  if (url.pathname === '/api/v1/admin/account-ops/token-guard-v2/encryption') return route.fulfill({ json: { code: 0, data: { configured: true, source: 'server_config' } } })
  if (url.pathname === '/api/v1/admin/proxies/all') return route.fulfill({ json: { code: 0, data: [
   { id: 11, name: '静态代理 A', initial_static_eligible: true, protocol: 'http', status: 'active', account_count: 2, oauth_usage_today: 0, fallback_mode: 'none' },
   { id: 12, name: '静态代理 B', initial_static_eligible: true, protocol: 'http', status: 'active', account_count: 1, oauth_usage_today: 3, fallback_mode: 'none' }
  ] } })
  if (url.pathname === '/api/v1/admin/openai/refresh-token') return route.fulfill({ status: 409, json: { code: 409, reason: 'OAUTH_INITIAL_PROXY_POOL_EXHAUSTED', message: '无法自动分配 IP，请补充 IP 代理池后再添加 OAuth 账号' } })
  return route.continue()
 })
 await page.goto('http://127.0.0.1:4186/')
 await page.getByTestId('auto-proxy-enabled').waitFor()
 await page.screenshot({ path: path.join(output, 'disabled.png') })
 await page.getByTestId('auto-proxy-enabled').check()
 await page.getByTestId('static-proxy-11').check(); await page.getByTestId('static-proxy-12').check()
 assert.equal(await page.getByTestId('oauth-usage-11').innerText(), '0')
 assert.equal(await page.getByTestId('oauth-usage-12').innerText(), '3')
 await page.screenshot({ path: path.join(output, 'selected.png') })
 await page.setViewportSize({ width: 390, height: 844 })
 await page.screenshot({ path: path.join(output, 'mobile.png') })
 await page.setViewportSize({ width: 1080, height: 650 })
 await page.getByTestId('exhaust-pool').click()
 await page.getByText('无法自动分配 IP，请补充 IP 代理池后再添加 OAuth 账号', { exact: true }).waitFor()
 await page.locator('[aria-live="polite"] .pointer-events-auto').evaluate(el => Promise.all(el.getAnimations({ subtree: true }).map(a => a.finished)))
 await page.screenshot({ path: path.join(output, 'exhausted.png') })
 await page.goto('http://127.0.0.1:4186/?twofa=1')
 await page.getByText('远程首次授权不要求代理', { exact: false }).waitFor()
 await page.screenshot({ path: path.join(output, 'twofa-remote-before-binding.png') })
 assert.deepEqual(errors, [])
 await fs.writeFile(path.join(output, 'README.txt'), `Real OAuthInitialProxyPool Vue component; mocked API, no production/backend navigation verified.\nSHA ${execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' }).trim()}\n`)
} finally { await browser.close(); await server.close() }
