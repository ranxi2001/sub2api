// Real SPA, routes, styles and stores with synthetic HTTP responses. No production access.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { mkdirSync, writeFileSync, realpathSync } from 'node:fs'
import { resolve, join } from 'node:path'
import { pathToFileURL } from 'node:url'
import { customerFlowFixture } from './customer-flow-fixture.mjs'

const output = process.env.EVIDENCE_DIR
mkdirSync(output, { recursive: true })
const { chromium } = createRequire(join(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright')
const browser = await chromium.launch()
const manifest = { scope: 'Actual SPA in Vite dev server; synthetic auth and HTTP, no live backend or payment verification', images: [], errors: [] }
try {
  for (const [phase, source] of [['before', process.env.BASELINE_ROOT], ['after', process.cwd()]]) {
    const root = realpathSync(resolve(source, 'frontend')), req = createRequire(join(root, 'package.json'))
    const { createServer } = req('vite'), vue = req('@vitejs/plugin-vue').default
    const theme = (await import(pathToFileURL(join(root, 'tailwind.config.js')).href)).default
    const sha = execFileSync('git', ['-C', source, 'rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
    const server = await createServer({
      root, configFile: false, plugins: [vue()],
      resolve: { alias: { '@': join(root, 'src'), 'vue-i18n': 'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js' } },
      define: { __INTLIFY_JIT_COMPILATION__: true },
      css: { postcss: { plugins: [req('tailwindcss')({ ...theme, content: [join(root, 'src/**/*.{vue,ts,js}'), join(root, 'index.html')] }), req('autoprefixer')()] } },
      server: { host: '127.0.0.1', port: 4196, strictPort: true, fs: { allow: [root, realpathSync('frontend/node_modules')] } },
    })
    await server.listen()
    try {
      for (const [name, width, lang, dark, empty] of [['desktop', 1440, 'zh', false, false], ['empty', 1440, 'zh', false, true], ['mobile-dark', 390, 'zh', true, false], ['english', 1440, 'en', false, false], ['payments-disabled', 390, 'zh', false, false]]) {
        const state = customerFlowFixture()
        state.user.frozen_balance = empty ? 0 : 2
        if (name === 'mobile-dark') state.user.balance = 1234567.89
        if (name === 'payments-disabled') { state.publicSettings.payment_enabled = false; state.publicSettings.subscription_enabled = false }
        let failSummary = false
        state.publicSettings.site_name = 'Example Site'
        state.publicSettings.theme_neutral = 'zinc'
        state.publicSettings.theme_default_mode = dark ? 'dark' : 'light'
        const context = await browser.newContext({ viewport: { width, height: 1000 }, reducedMotion: 'reduce' })
        await context.addInitScript(({ user, settings, lang, dark }) => {
          localStorage.setItem('auth_token', 'synthetic-customer-flow-session')
          localStorage.setItem('auth_user', JSON.stringify(user))
          localStorage.setItem('theme', dark ? 'dark' : 'light')
          localStorage.setItem('user_guide_1177_user_v4_interactive', 'true')
          localStorage.setItem('sub2api_locale', lang)
          window.__APP_CONFIG__ = settings
        }, { user: state.user, settings: state.publicSettings, lang, dark })
        await context.route('**/*', async route => {
          const url = new URL(route.request().url())
          if (url.origin !== 'http://127.0.0.1:4196') return route.abort()
          if (url.pathname.startsWith('/api/') || url.pathname.startsWith('/setup/')) {
            if (failSummary && url.pathname === '/api/v1/usage/dashboard/stats') return route.fulfill({ status: 503, json: { code: 503, message: 'Synthetic unavailable' } })
            if (url.pathname === '/api/v1/payment/checkout-info') return route.fulfill({ json: { code: 0, data: { methods: {}, plans: [], global_min: 1, global_max: 100, balance_disabled: false, balance_recharge_multiplier: 1, subscription_usd_to_cny_rate: 7, recharge_fee_rate: 0, help_text: '', help_image_url: '', stripe_publishable_key: '' } } })
            if (empty && ['/api/v1/usage/dashboard/trend', '/api/v1/usage/dashboard/models', '/api/v1/usage', '/api/v1/payment/orders/my'].includes(url.pathname)) {
              return route.fulfill({ json: { code: 0, data: { trend: [], models: [], items: [], total: 0, pages: 0 } } })
            }
            try { return await state.handle(route) }
            catch (error) { manifest.errors.push(String(error)); return route.fulfill({ status: 500, json: { code: 500, message: 'Fixture error' } }) }
          }
          return route.continue()
        })
        const page = await context.newPage()
        page.on('pageerror', error => manifest.errors.push(String(error)))
        for (const route of ['dashboard', 'billing']) {
          await page.goto(`http://127.0.0.1:4196/${route}`, { waitUntil: 'networkidle' })
          await page.locator(route === 'billing' ? '[data-testid="billing-balance"]' : '.signal-stat-strip').waitFor()
          await page.evaluate(() => document.fonts.ready)
          if (phase === 'after') {
            assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `${name}/${route} must fit viewport`)
            assert.equal(await page.locator('[data-testid="summary-updated"], [data-testid="billing-summary-updated"]').count(), 0)
          }
          const file = `${phase}-${name}-${route}.png`
          await page.screenshot({ path: join(output, file), fullPage: true, animations: 'disabled' })
          manifest.images.push({ file, sha })
        }
        if (phase === 'after') {
          const nav = page.locator('aside nav')
          const openSidebar = async () => {
            if (width < 1024) await page.getByRole('button', { name: lang === 'zh' ? '切换菜单' : 'Toggle menu', exact: true }).click()
          }
          await openSidebar()
          const file = `${phase}-${name}-sidebar.png`
          await page.screenshot({ path: join(output, file), fullPage: true, animations: 'disabled' })
          manifest.images.push({ file, sha })
          assert.equal(await page.getByTestId('customer-sidebar-summary').count(), 0)
          assert(await nav.evaluate(el => el.scrollWidth <= el.clientWidth), 'Sidebar navigation must fit')
          await nav.locator('a[href="/usage"]').click()
          await page.waitForURL('**/usage')
          await page.waitForLoadState('networkidle')
          await openSidebar()
          await nav.locator('a[href="/billing"]').click()
          await page.waitForURL('**/billing')
          await page.getByTestId('billing-redeem').click()
          await page.waitForURL('**/billing?tab=redeem')
          await page.locator('#code').waitFor()
          if (name === 'payments-disabled') {
            assert.equal(await page.getByTestId('billing-recharge').count(), 0)
            assert.equal(await page.getByTestId('billing-buy-subscription').count(), 0)
          } else {
            await page.getByTestId('billing-tab-orders').click()
            await page.waitForURL('**/billing?tab=orders')
            await page.getByTestId('billing-recharge').click()
            await page.waitForURL('**/purchase?tab=recharge')
            await page.waitForLoadState('networkidle')
          }
          if (name === 'desktop') {
            await page.goto('http://127.0.0.1:4196/dashboard', { waitUntil: 'networkidle' })
            failSummary = true
            await page.locator('.signal-refresh').click()
            const summaryError = page.getByTestId('summary-error')
            await summaryError.waitFor()
            failSummary = false
            await summaryError.getByRole('button').click()
            await summaryError.waitFor({ state: 'detached' })
          }
        }
        await context.close()
      }
    } finally { await server.close() }
  }
  assert.deepEqual(manifest.errors, [])
} finally {
  writeFileSync(join(output, 'manifest.json'), JSON.stringify(manifest, null, 2))
  await browser.close()
}
