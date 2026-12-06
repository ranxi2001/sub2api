// Remote-only journey through the actual app entry, auth, admin middleware,
// HTTP handlers and PostgreSQL. Only the mail transport is captured by the seed.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { randomBytes, createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import { BlockList, isIPv4 } from 'node:net'
import { mkdir, readFile, writeFile, chmod } from 'node:fs/promises'
import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { probeFailure, startupDiagnostics } from './issue1166-startup-diagnostics.mjs'

assert.equal(process.env.GITHUB_ACTIONS, 'true', 'remote CI only')
const repo = process.cwd(), root = path.join(repo, 'frontend')
const output = process.env.OPS_REPORT_EVIDENCE_DIR
const privateDir = path.join(process.env.RUNNER_TEMP, 'issue1166-e2e-private')
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
assert.equal(head, process.env.EXPECTED_HEAD_SHA)
assert.equal((await readFile(path.join(output, 'head.txt'), 'utf8')).trim(), head)
await mkdir(privateDir, { recursive: true, mode: 0o700 })
await mkdir(path.join(privateDir, 'data'), { mode: 0o700 })
execFileSync('tar', ['-xzf', path.join(process.env.RUNNER_TEMP, 'issue1166-e2e-binaries.tgz'), '-C', privateDir])
for (const name of ['issue1166-server', 'issue1166-fixture']) await chmod(path.join(privateDir, name), 0o755)
const build = JSON.parse(await readFile(path.join(output, 'production-build.json'), 'utf8'))
assert.equal(build.head, head)
assert.equal(createHash('sha256').update(await readFile(path.join(privateDir, 'issue1166-server'))).digest('hex'), build.sha256)
const prefix = `issue1166-${process.env.GITHUB_RUN_ID}-${process.env.GITHUB_RUN_ATTEMPT}`
const network = `${prefix}-isolated`, containers = []
const origin = 'http://127.0.0.1:4317'
const password = randomBytes(24).toString('hex')
const requests = [], errors = [], blocked = []
const startupProbes = []
let productionStartAttempted = false
let server, browser, stage = 'prepare'
let diagnosticPage, exportedTarget, adminLoggedIn = false, complianceAccepted = false
let refreshClickCompleted = false, recordResponseObserved = false
const refreshObservations = []
const onboardingExit = { popover_observed: false, user_control: 'not_used', popover_closed: false, overlay_closed: false, original_url_preserved: false }
const requireFrontend = createRequire(path.join(root, 'package.json'))
const { createServer } = requireFrontend('vite')
const { chromium } = await import(pathToFileURL(process.env.SUB2API_PLAYWRIGHT_MODULE).href)

function safeBrowserError(error) {
  const name = ['TimeoutError', 'Error', 'AssertionError'].includes(error?.name) ? error.name : 'Unclassified'
  const message = typeof error?.message === 'string' ? error.message : ''
  // Match locally; neither the raw message nor any captured substring leaves.
  const category = /strict mode violation/.test(message) ? 'locator_not_unique'
    : /intercepts pointer events/.test(message) ? 'pointer_intercepted'
      : /Target page, context or browser has been closed/.test(message) ? 'page_closed'
        : name === 'TimeoutError' ? 'timeout' : name === 'AssertionError' ? 'assertion' : 'unclassified'
  return { name, category }
}
async function refreshDiagnostics(page) {
  if (!page || page.isClosed()) return { available: false }
  try {
    const candidates = await page.getByRole('button', { name: 'Refresh', exact: true }).evaluateAll(nodes => ({
      count: Math.min(nodes.length, 100), count_capped: nodes.length > 100,
      candidates: nodes.slice(0, 5).map(node => {
        const style = getComputedStyle(node)
        return { visible: node.getClientRects().length > 0 && style.visibility !== 'hidden' && style.display !== 'none', enabled: !node.disabled && node.getAttribute('aria-disabled') !== 'true' }
      }),
    }))
    const ui = await page.evaluate(() => {
      const visible = node => !!node && node.getClientRects().length > 0 && getComputedStyle(node).visibility !== 'hidden' && getComputedStyle(node).display !== 'none'
      const dialogs = [...document.querySelectorAll('[role="dialog"]')]
      const lang = document.documentElement.lang.toLowerCase()
      return {
        locale: lang.startsWith('en') ? 'en' : lang.startsWith('zh') ? 'zh' : 'other',
        visible_dialog_count: Math.min(dialogs.filter(visible).length, 20),
        compliance_input_visible: visible(document.querySelector('#admin-compliance-phrase')),
        announcement_dismiss_visible: visible(document.querySelector('[data-testid="announcement-popup-dismiss"]')),
        onboarding_popover_visible: visible(document.querySelector('.driver-popover.theme-tour-popover')),
        onboarding_overlay_visible: visible(document.querySelector('.driver-overlay')),
        usage_tabs_visible: [...document.querySelectorAll('[data-testid="usage-detail-tab"]')].some(visible),
        login_fields_present: !!document.querySelector('#email, #password, input[type="password"]'),
      }
    })
    return { available: true, exact_refresh: candidates, ...ui }
  } catch { return { available: false } }
}
async function safeUsageFailureScreenshot() {
  if (!diagnosticPage || diagnosticPage.isClosed() || !adminLoggedIn || !complianceAccepted || !exportedTarget) return 'not_eligible'
  try {
    // No login, token/config page, arbitrary return URL or changed filters.
    if (diagnosticPage.url() !== exportedTarget || new URL(exportedTarget).origin !== origin || new URL(exportedTarget).pathname !== '/admin/usage') return 'route_guard_rejected'
    if (await diagnosticPage.locator('#email, #password, input[type="password"]').count()) return 'login_field_guard_rejected'
    await diagnosticPage.screenshot({
      path: path.join(output, 'e2e-usage-failure.png'), fullPage: true,
      mask: [diagnosticPage.locator('input, textarea, [contenteditable]')],
    })
    return 'captured_synthetic_usage'
  } catch { return 'capture_unavailable' }
}

function docker(args, options = {}) {
  try { return execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], ...options }).trim() }
  catch (error) {
    const fixedStage = String(error.stderr || '').match(/issue1166 fixture failed stage=([a-z-]+)/)?.[1]
    if (fixedStage) stage += ` / fixture:${fixedStage}`
    throw new Error(`isolated Docker operation failed at ${stage}; private credentials/logs withheld`)
  }
}
function internalAPI(name, networkID) {
  // Host processes can reach a Linux bridge container directly without port
  // publication. Only inspect this run's network and this server's attachment;
  // never export addresses, full inspect output, environment or configuration.
  const identity = JSON.parse(docker(['network', 'inspect', '--format',
    '{"id":{{json .Id}},"internal":{{json .Internal}},"driver":{{json .Driver}}}', network]))
  assert.ok(identity.id === networkID && identity.internal === true && identity.driver === 'bridge', 'exact isolated bridge required')
  const subnets = docker(['network', 'inspect', '--format', '{{range .IPAM.Config}}{{println .Subnet}}{{end}}', network]).split(/\s+/).filter(Boolean)
  assert.ok(subnets.length > 0, 'isolated bridge requires an assigned subnet')
  const ranges = new BlockList()
  for (const subnet of subnets) {
    const parts = subnet.split('/')
    const bits = Number(parts[1])
    assert.ok(parts.length === 2 && isIPv4(parts[0]) && Number.isInteger(bits) && bits >= 1 && bits <= 30, 'valid IPv4 bridge subnet required')
    ranges.addSubnet(parts[0], bits, 'ipv4')
  }
  const attachment = JSON.parse(docker(['inspect', '--format',
    `{"only_network":{{eq (len .NetworkSettings.Networks) 1}},"network_matches":{{with index .NetworkSettings.Networks "${network}"}}{{eq .NetworkID "${networkID}"}}{{else}}false{{end}},"ip":{{with index .NetworkSettings.Networks "${network}"}}{{json .IPAddress}}{{else}}""{{end}}}`, name]))
  assert.ok(attachment.only_network === true && attachment.network_matches === true, 'server must attach only to this run\'s isolated bridge')
  assert.ok(isIPv4(attachment.ip), 'assigned server IPv4 required')
  const octets = attachment.ip.split('.').map(Number)
  const privateAddress = octets[0] === 10 || (octets[0] === 172 && octets[1] >= 16 && octets[1] <= 31) || (octets[0] === 192 && octets[1] === 168)
  assert.ok(privateAddress && ranges.check(attachment.ip, 'ipv4'), 'server address must be private and inside this exact bridge subnet')
  return `http://${attachment.ip}:8080`
}
async function until(check, label) {
  for (let i = 0; i < 60; i++) {
    if (await check()) return
    await new Promise(resolve => setTimeout(resolve, 1000))
  }
  throw new Error(`fixture readiness failed: ${label}`)
}
const user = `${process.getuid()}:${process.getgid()}`
function fixture(mode) {
  return docker(['run', '--rm', '--network', network, '--user', user,
    '-e', 'ISSUE1166_ISOLATED=1', '-e', 'EXPECTED_HEAD_SHA', '-e', 'ISSUE1166_PASSWORD',
    '-v', `${privateDir}:/fixture:ro`, '-v', `${output}:/evidence`,
    'alpine:3.22', '/fixture/issue1166-fixture', mode], { env: { ...process.env, ISSUE1166_PASSWORD: password } })
}
async function context() {
  const ctx = await browser.newContext({ viewport: { width: 1500, height: 1050 }, locale: 'en-US', timezoneId: 'UTC' })
  await ctx.addInitScript(() => { try { localStorage.setItem('sub2api_locale', 'en') } catch { /* about:blank mail document */ } })
  // No API fulfillment, auth injection, fake route or synthetic response.
  await ctx.route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.origin === origin) return route.continue()
    blocked.push(url.origin) // never record credentials/query strings
    return route.abort()
  })
  return ctx
}
async function login(page, role) {
  await page.locator('#email').fill(`${role}@example.invalid`)
  await page.locator('#password').fill(password)
  const response = page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/auth/login' && r.request().method() === 'POST')
  await page.locator('form button[type="submit"]').click()
  const result = await response
  assert.equal(result.status(), 200, 'normal production password login must succeed')
  // Validate identity without retaining password/token/auth response bodies.
  const body = await result.json()
  assert.equal(body.data.user.role, role)
  return body.data.access_token
}
try {
  // Pull before creating the internal-only application network.
  for (const image of ['postgres:16-alpine', 'redis:7-alpine', 'alpine:3.22']) docker(['pull', image])
  const networkID = docker(['network', 'create', '--internal', network])
  assert.match(networkID, /^[a-f0-9]{64}$/, 'exact created network identity required')
  assert.equal(docker(['network', 'inspect', '--format', '{{.Internal}}', network]), 'true')
  for (const [suffix, alias, image, env] of [
    ['pg', 'issue1166-pg', 'postgres:16-alpine', ['-e', 'POSTGRES_USER=fixture', '-e', 'POSTGRES_PASSWORD=fixture', '-e', 'POSTGRES_DB=issue1166_e2e']],
    ['redis', 'issue1166-redis', 'redis:7-alpine', []],
  ]) {
    const name = `${prefix}-${suffix}`
    docker(['run', '-d', '--name', name, '--network', network, '--network-alias', alias, ...env, image])
    containers.push(name)
  }
  stage = 'database readiness'
  await until(() => { try { docker(['exec', `${prefix}-pg`, 'pg_isready', '-U', 'fixture', '-d', 'issue1166_e2e']); return true } catch { return false } }, 'PostgreSQL')
  stage = 'seed and actual report mail export'
  fixture('seed')
  const expected = JSON.parse(await readFile(path.join(output, 'e2e-expected.json'), 'utf8'))
  assert.equal(expected.head, head)
  exportedTarget = expected.url
  const mail = await readFile(path.join(output, 'e2e-mail.html'), 'utf8')
  stage = 'ordinary production server'
  const env = {
    AUTO_SETUP: 'true', DATA_DIR: '/data', TZ: 'UTC', SERVER_HOST: '0.0.0.0', SERVER_PORT: '8080', SERVER_MODE: 'release',
    DATABASE_HOST: 'issue1166-pg', DATABASE_PORT: '5432', DATABASE_USER: 'fixture', DATABASE_PASSWORD: 'fixture', DATABASE_DBNAME: 'issue1166_e2e', DATABASE_SSLMODE: 'disable',
    REDIS_HOST: 'issue1166-redis', REDIS_PORT: '6379', ADMIN_EMAIL: 'admin@example.invalid', ADMIN_PASSWORD: password,
    JWT_SECRET: randomBytes(48).toString('hex'), SERVER_FRONTEND_URL: origin,
  }
  const envFile = path.join(privateDir, 'server.env')
  await writeFile(envFile, Object.entries(env).map(([key, value]) => `${key}=${value}`).join('\n'), { mode: 0o600 })
  const name = `${prefix}-server`
  productionStartAttempted = true
  docker(['run', '-d', '--name', name, '--network', network, '--user', user, '--workdir', '/data',
    '--env-file', envFile, '-v', `${privateDir}:/fixture:ro`,
    '-v', `${privateDir}/data:/data`, 'alpine:3.22', '/fixture/issue1166-server'])
  containers.push(name)
  const api = internalAPI(name, networkID)
  await until(async () => {
    try {
      const result = await fetch(`${api}/health`, { signal: AbortSignal.timeout(1000) })
      startupProbes.push({ attempt: startupProbes.length + 1, status: result.status, connectivity: 'HTTP_RESPONSE' })
      await result.body?.cancel().catch(() => {}) // never read or export a health response body
      return result.ok
    } catch (error) {
      startupProbes.push({ attempt: startupProbes.length + 1, status: null, connectivity: probeFailure(error) })
      return false
    }
  }, 'ordinary server')
  process.chdir(root)
  process.env.VITE_DEV_PROXY_TARGET = api
  process.env.VITE_DEV_PORT = '4317'
  server = await createServer({ root, configFile: path.join(root, 'vite.config.ts'), server: { host: '127.0.0.1', port: 4317, strictPort: true } })
  await server.listen()
  browser = await chromium.launch({ headless: true })
  stage = 'anonymous mail link and login'
  const ctx = await context(), page = await ctx.newPage()
  diagnosticPage = page
  page.on('pageerror', err => errors.push(err.message))
  page.on('response', response => {
    const url = new URL(response.url())
    if (url.pathname.startsWith('/api/')) requests.push({ method: response.request().method(), path: url.pathname, status: response.status() })
  })
  await page.setContent(mail)
  const link = page.locator(`a[href=${JSON.stringify(expected.url)}]`)
  assert.equal(await link.count(), 1, 'click the actual exported error row')
  await link.click()
  await page.waitForURL(url => url.pathname === '/login')
  const target = new URL(expected.url)
  assert.equal(new URL(page.url()).searchParams.get('redirect'), target.pathname + target.search)
  const apiQuery = new URLSearchParams(target.search)
  apiQuery.delete('tab')
  apiQuery.set('start_time', apiQuery.get('start_date')); apiQuery.delete('start_date')
  apiQuery.set('end_time', apiQuery.get('end_date')); apiQuery.delete('end_date')
  apiQuery.set('usage_insights', 'true'); apiQuery.set('view', 'all')
  const errorAPI = `${origin}/api/v1/admin/ops/errors?${apiQuery}`
  const anonymous = await ctx.request.get(errorAPI)
  assert.equal(anonymous.status(), 401, 'anonymous HTTP negative control')
  const anonymousBody = await anonymous.json()
  assert.equal(anonymousBody.code, 'UNAUTHORIZED')
  assert.equal(anonymousBody.data?.items, undefined)
  // Observe the original login return and UsageView request. Re-navigating to
  // expected.url here would conceal a lost redirect/filter regression.
  const recordResponse = page.waitForResponse(r => {
    const url = new URL(r.url())
    const matches = url.pathname === '/api/v1/admin/ops/errors' && url.searchParams.get('report_key') === target.searchParams.get('report_key') && r.status() === 200
    if (matches) recordResponseObserved = true
    return matches
  })
  void recordResponse.catch(() => {}) // still awaited below; avoid an unhandled rejection during a failed login
  const adminToken = await login(page, 'admin')
  adminLoggedIn = true
  await page.waitForURL(url => url.pathname + url.search === target.pathname + target.search)
  const loginReturnURL = page.url()
  assert.equal(new URL(loginReturnURL).pathname + new URL(loginReturnURL).search, target.pathname + target.search, 'login itself must retain the complete mail filters')
  // Exercise, rather than bypass, the production administrator compliance gate.
  await page.locator('#admin-compliance-phrase').waitFor()
  await page.locator('#admin-compliance-phrase').fill('I have read, understood, and agree to the Sub2API Deployment and Operation Compliance Commitment')
  const ack = page.waitForResponse(r => new URL(r.url()).pathname === '/api/v1/admin/compliance/accept')
  await page.locator('[role="dialog"] button.btn-primary').click()
  assert.equal((await ack).status(), 200)
  await page.locator('#admin-compliance-phrase').waitFor({ state: 'hidden' })
  const complianceReturnURL = page.url()
  assert.equal(new URL(complianceReturnURL).pathname + new URL(complianceReturnURL).search, target.pathname + target.search, 'compliance acceptance must retain the original destination')
  complianceAccepted = true
  // AppLayout auto-starts the real tour for a fresh standard-mode admin. Wait
  // for its UI, then use the application's normal Escape handler to exit it.
  stage = 'onboarding popover wait'
  const onboardingPopover = page.locator('.driver-popover.theme-tour-popover')
  const onboardingOverlay = page.locator('.driver-overlay')
  await onboardingPopover.waitFor({ state: 'visible' })
  onboardingExit.popover_observed = true
  await onboardingOverlay.waitFor({ state: 'visible' })
  stage = 'onboarding Escape exit'
  await page.keyboard.press('Escape')
  onboardingExit.user_control = 'Escape'
  stage = 'onboarding closed assertions'
  await onboardingPopover.waitFor({ state: 'hidden' })
  onboardingExit.popover_closed = true
  await onboardingOverlay.waitFor({ state: 'hidden' })
  onboardingExit.overlay_closed = true
  const onboardingReturnURL = page.url()
  assert.equal(onboardingReturnURL, expected.url, 'exiting onboarding must retain the complete original mail URL and filters')
  onboardingExit.original_url_preserved = true
  stage = 'refresh locator inspection'
  refreshObservations.push({ point: 'before_click', ...await refreshDiagnostics(page) })
  // The real compliance dialog does not replay previously blocked requests.
  // Retry through the existing page control, without replacing route or filters.
  stage = 'refresh click'
  await page.getByRole('button', { name: 'Refresh', exact: true }).click()
  refreshClickCompleted = true
  stage = 'admin ops response wait'
  const response = await recordResponse
  stage = 'admin ops response decode'
  const body = await response.json(), data = body.data
  stage = 'admin ops response body assertions'
  assert.equal(data.total, expected.count)
  assert.equal(data.insights.total, expected.count)
  assert.deepEqual(data.items.map(row => row.id).sort((a, b) => a - b), expected.ids)
  assert.equal(data.insights.details.length, 1)
  const row = data.insights.details[0]
  assert.equal(row.reason, 'Concurrency limit of 20 reached; retry after 3 seconds')
  assert.equal(row.model, 'model/a + 漢')
  assert.equal(row.code, 'rate_limit_exceeded')
  assert.equal(row.account_id, expected.account_id)
  assert.equal(row.group_id, expected.group_id)
  assert.equal(new URL(page.url()).pathname + new URL(page.url()).search, target.pathname + target.search)
  stage = 'UsageView DOM assertions'
  await page.getByTestId('error-report-details').waitFor()
  assert.match(await page.getByTestId('error-report-details').innerText(), /Concurrency limit of 20/)
  await page.screenshot({ path: path.join(output, 'e2e-usage-admin.png'), fullPage: true })
  // Real tokens are only held in memory, never put in evidence or request logs.
  assert.ok(adminToken)
  const negative = [401]
  for (const role of ['user', 'observer']) {
    stage = `${role} negative control`
    const wrong = await context(), wrongPage = await wrong.newPage()
    await wrongPage.goto(expected.url)
    await wrongPage.waitForURL(url => url.pathname === '/login')
    const token = await login(wrongPage, role)
    assert.ok(token)
    await wrongPage.waitForURL(url => url.pathname === '/dashboard')
    // Use the logged-in browser's IP/UA and its genuinely issued JWT, so a
    // session-binding rejection cannot masquerade as the wrong-role oracle.
    const denied = await wrongPage.evaluate(async ({ url, token }) => {
      const response = await fetch(url, { headers: { Authorization: `Bearer ${token}` } })
      const body = await response.json()
      return { status: response.status, hasItems: body.data?.items !== undefined, code: body.code }
    }, { url: errorAPI, token })
    assert.equal(denied.status, 403, 'wrong-role production middleware must deny')
    assert.equal(denied.code, 'FORBIDDEN')
    assert.equal(denied.hasItems, false)
    negative.push(denied.status)
    await wrong.close()
  }
  assert.deepEqual(errors, [])
  await writeFile(path.join(output, 'e2e-browser.json'), JSON.stringify({ head, login_return_url: loginReturnURL, compliance_return_url: complianceReturnURL, onboarding_return_url: onboardingReturnURL, onboarding_exit: onboardingExit, retry_control: 'UsageView Refresh', request_url: response.url(), ids: data.items.map(item => item.id), count: data.total, report_count: data.insights.total, negative_statuses: negative, requests, blocked_external_origins: [...new Set(blocked)] }, null, 2))
  stage = 'independent database count and ID oracle'
  fixture('verify')
  const db = JSON.parse(await readFile(path.join(output, 'e2e-db.json'), 'utf8'))
  assert.equal(db.count, expected.count)
  assert.deepEqual(db.ids, expected.ids)
  await writeFile(path.join(output, 'e2e-complete.json'), JSON.stringify({ head, production_server_sha256: build.sha256, real_password_login: true, onboarding_exit: onboardingExit, full_usage_view: true, actual_http_postgresql: true, negative_statuses: negative, count: db.count, screenshot: 'e2e-usage-admin.png' }, null, 2))
} catch (error) {
  if (productionStartAttempted && stage === 'ordinary production server') {
    // Capture before stopping the container. Only whitelisted classifications
    // and typed state/status fields leave the bounded in-memory raw capture.
    await writeFile(path.join(output, 'e2e-startup.json'), JSON.stringify({ head, probes: startupProbes, ...startupDiagnostics(prefix) }, null, 2))
  }
  if (adminLoggedIn && complianceAccepted) {
    refreshObservations.push({ point: 'failure', ...await refreshDiagnostics(diagnosticPage) })
  }
  const failureScreenshot = await safeUsageFailureScreenshot()
  // Do not serialize Playwright request bodies, JWTs, server env or Docker logs.
  await writeFile(path.join(output, 'e2e-failure.json'), JSON.stringify({ head, stage, error: safeBrowserError(error), onboarding_exit: onboardingExit, refresh_click_completed: refreshClickCompleted, record_response_observed: recordResponseObserved, refresh_observations: refreshObservations, failure_screenshot: failureScreenshot, requests }, null, 2))
  throw new Error(`issue1166 end-to-end evidence failed at ${stage}`)
} finally {
  await browser?.close()
  await server?.close()
  process.chdir(repo)
  for (const name of containers.reverse()) { try { docker(['stop', '--time', '2', name]) } catch {} }
  // No project/cache/reserve cleanup. Fixture directories and stopped isolated
  // containers remain for this disposable runner's teardown; never upload secrets.
}
