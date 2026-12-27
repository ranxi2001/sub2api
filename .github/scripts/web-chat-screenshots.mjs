// Capture the real production bundle with only synthetic, same-origin responses.
import { createRequire } from 'node:module'
import { mkdir, readFile } from 'node:fs/promises'
import { join } from 'node:path'
import assert from 'node:assert/strict'

const { chromium } = createRequire(import.meta.url)(process.env.PLAYWRIGHT_ROOT)
const output = process.env.SCREENSHOT_DIR
const dist = process.env.PANEL_DIST || 'backend/internal/web/dist'
const origin = 'https://console.example.test'
const user = { id: 1, role: 'user', username: 'Demo', balance: 100, status: 'active' }
const group = { id: 1, name: 'Standard', platform: 'openai', rate_multiplier: 1, status: 'active' }
const keys = ['Example A', 'Example B'].map((name, i) => ({
  id: i + 1, name, user_id: 1, key: 'example-' + i, group_id: 1, group_ids: [1], group,
  status: 'active', created_at: '2026-01-01T12:00:00Z', quota: 0, quota_used: 0,
  ip_whitelist: [], ip_blacklist: []
}))
const data = {
  '/auth/me': user,
  '/user/key-risks': { items: [] },
  '/groups/available': [group],
  '/keys': { items: keys, page: 1, pages: 1, total: keys.length, page_size: 20 },
  '/settings/public': { site_name: 'Sub2API' },
  '/usage/dashboard/stats': { total_api_keys: 2, active_api_keys: 2 },
  '/usage/dashboard/trend': { trend: [] },
  '/usage/dashboard/models': { models: [] },
  '/usage': { items: [] }
}

await mkdir(output, { recursive: true })
const browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_BIN })
try {
  for (const width of [1440, 390]) {
    const page = await browser.newPage({ viewport: { width, height: 940 }, locale: 'zh-CN' })
    await page.addInitScript((profile) => {
      localStorage.auth_user = JSON.stringify(profile)
      localStorage.auth_token = 'demo'
      localStorage.sub2api_locale = 'zh'
    }, user)
    let enabled = false
    await page.route('**/*', async (route) => {
      const url = new URL(route.request().url())
      if (url.origin !== origin) return route.abort()
      const path = url.pathname
      if (path === '/dashboard' || path === '/keys') {
        return route.fulfill({ contentType: 'text/html', body: await readFile(join(dist, 'index.html')) })
      }
      if (/^\/assets\/[\w.-]+$/.test(path) || path === '/logo.svg') {
        return route.fulfill({ path: join(dist, path.slice(1)) })
      }
      const key = path.replace(/^\/api\/v1/, '')
      const value = key === '/web-chat/status' ? { enabled } : data[key] || {}
      return route.fulfill({ json: { code: 0, data: value } })
    })
    for (const path of ['dashboard', 'keys']) {
      for (const on of [false, true]) {
        enabled = on
        await page.goto(origin + '/' + path)
        await page.locator(path === 'keys' ? '[data-testid="magpie-import-button"]' : '.signal-actions').first().waitFor({ state: 'attached' })
        await page.waitForLoadState('networkidle')
        const entry = page.getByTestId(path === 'keys' ? 'keys-top-chat' : 'dashboard-chat')
        if (on) await entry.waitFor()
        else assert.equal(await entry.count(), 0)
        if (path === 'keys') assert.equal((await page.getByTestId('webchat-try-button').count()) > 0, on)
        await page.screenshot({ path: join(output, width + '-' + path + '-' + (on ? 'enabled' : 'disabled') + '.png'), fullPage: true })
      }
    }
    await page.close()
  }
} finally {
  await browser.close()
}
