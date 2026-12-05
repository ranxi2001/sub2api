// Adapted from gateway-models-ui.mjs: serve the unmodified built SPA and intercept
// canonical HTTP at the browser boundary. No AppLayout/router/store aliases.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createServer } from 'node:http'
import { createHash } from 'node:crypto'
import { existsSync, mkdirSync, readFileSync, readdirSync, realpathSync, statSync, writeFileSync } from 'node:fs'
import { resolve, join, extname, relative, sep } from 'node:path'
import { pathToFileURL } from 'node:url'
import { customerFlowFixture } from './customer-flow-fixture.mjs'

const local = process.env.CUSTOMER_FLOW_LOCAL === '1'
assert(local || process.env.GITHUB_ACTIONS === 'true', 'Require explicit local authorization or GitHub Actions')
for (const name of ['CUSTOMER_FLOW_SOURCE', 'CANDIDATE_SHA', 'DIST_DIR', 'DIST_SOURCE_SHA', 'EVIDENCE_DIR', 'PLAYWRIGHT_ROOT']) assert(process.env[name], `Missing ${name}`)
const source = realpathSync(process.env.CUSTOMER_FLOW_SOURCE), dist = realpathSync(process.env.DIST_DIR), output = resolve(process.env.EVIDENCE_DIR)
const git = (...args) => execFileSync('git', ['-C', source, ...args], { encoding: 'utf8' }).trim()
const candidate = git('rev-parse', 'HEAD')
assert.match(candidate, /^[a-f0-9]{40}$/)
assert.equal(candidate, process.env.CANDIDATE_SHA, 'Source must be the coordinator fixed integration commit')
assert.equal(candidate, process.env.DIST_SOURCE_SHA, 'Coordinator must explicitly bind the prebuilt dist to this source')
assert.equal(git('diff', '--name-only', 'HEAD', '--', 'frontend'), '', 'No frontend source overlays')
assert(existsSync(join(dist, 'index.html')), 'Build the fixed integration tree separately; this script never builds')
assert(!output.startsWith(dist + sep) && output !== dist, 'Evidence must not mutate the supplied dist')
mkdirSync(output, { recursive: true })
const hash = file => createHash('sha256').update(readFileSync(file)).digest('hex')
const distFiles = {}
function inventory(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true }).sort((a,b) => a.name.localeCompare(b.name))) {
    const file = join(dir, entry.name)
    assert(!entry.isSymbolicLink(), 'Build output must not contain symlinks')
    if (entry.isDirectory()) inventory(file)
    else if (entry.isFile()) distFiles[relative(dist, file)] = hash(file)
  }
}
inventory(dist)
const origin = 'http://127.0.0.1:4197'
const manifest = { candidate, environment: local ? 'local-authorized' : 'github-actions', platform: process.platform,
  dist_provenance: 'Prebuilt dist source binding supplied explicitly by parent coordinator; no build performed by this script', dist_files_sha256: distFiles,
  harness_sha256: hash(new URL(import.meta.url)), fixture_sha256: hash(new URL('./customer-flow-fixture.mjs', import.meta.url)),
  boundary: 'Unmodified compiled index.html, real App/router/stores/layouts/components, lazy locale and route chunks. Synthetic auth and canonical mock HTTP APIs. Actual sidebar route navigation, client selection, existing Key configuration, billing orders/redemption and usage error details. No production, real login, payment, model calls or external network.',
  source_blobs: Object.fromEntries(['frontend/index.html','frontend/src/main.ts','frontend/src/App.vue','frontend/src/router/index.ts','frontend/src/components/layout/AppSidebar.vue','frontend/src/views/user/DashboardView.vue','frontend/src/views/user/ConnectHubView.vue','frontend/src/views/user/BillingView.vue','frontend/src/views/user/UsageView.vue'].map(path=>[path,git('rev-parse',`${candidate}:${path}`)])),
  screenshots: [], cases: [], requests: [], errors: [], unexpected: [], external: [], passed: false }
const mime = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png', '.ico': 'image/x-icon', '.woff2': 'font/woff2', '.json': 'application/json' }
const spaRoutes = new Set(['/dashboard','/connect','/billing','/usage','/keys','/'])
const server = createServer((req,res) => {
  const pathname = new URL(req.url, origin).pathname
  if (pathname.startsWith('/api/') || pathname.startsWith('/setup/')) { res.writeHead(500); res.end('Mock interceptor required'); return }
  let file = resolve(dist, '.' + decodeURIComponent(pathname))
  if (spaRoutes.has(pathname)) file = join(dist, 'index.html')
  if (!file.startsWith(dist + sep) || !existsSync(file) || !statSync(file).isFile()) { res.writeHead(404); res.end(); return }
  res.setHeader('Content-Type', mime[extname(file)] || 'application/octet-stream'); res.setHeader('Cache-Control','no-store');res.end(readFileSync(file))
})
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT,'index.mjs')).href)
let browser, activePage, activeCase
const money = text => Number(text.replace(/[^0-9.-]/g, ''))
async function settle(page) {
  await page.evaluate(() => document.fonts.ready)
  await page.waitForFunction(() => !document.querySelector('.modal-enter-active,.modal-enter-from,.modal-leave-active'))
  await page.evaluate(() => Promise.all(document.getAnimations().filter(a => a.effect?.getComputedTiming().iterations !== Infinity).map(a => a.finished.catch(() => {}))))
  await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))))
}
async function shot(page, label) {
  const hasDialog = await page.getByRole('dialog').count() > 0
  if (!hasDialog) await page.evaluate(() => window.scrollTo({ top: 0, left: 0, behavior: 'instant' }))
  await settle(page)
  // Chart.js draws on canvas outside the Web Animations API. Wait for actual
  // pixels to stabilize, instead of capturing an early partial doughnut.
  assert(await page.evaluate(async () => {
    let previous = '', stable = 0
    for (let i = 0; i < 60; i++) {
      const current = [...document.querySelectorAll('canvas')].map(canvas => canvas.toDataURL()).join('|')
      stable = current === previous ? stable + 1 : 0
      if (stable >= 3) return true
      previous = current
      await new Promise(done => setTimeout(done, 100))
    }
    return false
  }), 'Chart pixels must settle: ' + label)
  const text = await page.locator('body').innerText()
  assert(!/\b(?:connectHub|billing|dashboard|nav\.customer\w*|usage\.errors|usage\.troubleshooting)\.[A-Za-z][\w.]*/.test(text), 'No raw new locale key: ' + label)
  assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), 'No document overflow: '+label)
  const name = `${activeCase}-${label}.png`
  await page.screenshot({ path:join(output,name),fullPage:!hasDialog,animations:'disabled' })
  manifest.screenshots.push({ file:name, candidate, path:new URL(page.url()).pathname, viewport:page.viewportSize(), sha256:hash(join(output,name)) })
}
async function sidebarGo(page, path, lang, mobile) {
  if (mobile) await page.getByRole('button',{name:lang==='zh'?'切换菜单':'Toggle menu',exact:true}).click()
  const link=page.locator(`aside nav a[href="${path}"]`)
  await link.scrollIntoViewIfNeeded();await link.click();await page.waitForURL(url=>url.pathname===path)
  if (mobile) await page.waitForFunction(()=>document.querySelector('aside')?.classList.contains('-translate-x-full'))
}
try {
  await new Promise((done,fail)=>{server.once('error',fail);server.listen(4197,'127.0.0.1',done)})
  browser=await chromium.launch({headless:true});manifest.browser=browser.version()
  for (const scenario of [{lang:'zh',width:1440,dark:false},{lang:'zh',width:390,dark:true},{lang:'en',width:1440,dark:true}]) {
    activeCase=`${scenario.lang}-${scenario.width}-${scenario.dark?'dark':'light'}`
    const state=customerFlowFixture(), mobile=scenario.width<1024
    const context=await browser.newContext({viewport:{width:scenario.width,height:900},locale:scenario.lang==='zh'?'zh-CN':'en-US',reducedMotion:'reduce',serviceWorkers:'block'})
    await context.addInitScript(({user,settings,lang})=>{
      // A fictional auth fixture only; real auth stores/router guards still execute.
      if(!sessionStorage.getItem('customer-flow-fixture')) {
        localStorage.setItem('auth_token','synthetic-customer-flow-session');localStorage.setItem('auth_user',JSON.stringify(user));localStorage.setItem('theme','light')
        localStorage.setItem('user_guide_1177_user_v4_interactive','true');sessionStorage.setItem('customer-flow-fixture','true')
      }
      localStorage.setItem('sub2api_locale',lang);window.__APP_CONFIG__=settings
    },{user:state.user,settings:state.publicSettings,lang:scenario.lang})
    await context.route('**/*',async route=>{
      const url=new URL(route.request().url())
      if(url.origin!==origin) {manifest.external.push({case:activeCase,origin:url.origin,path:url.pathname});return route.abort('blockedbyclient')}
      if(url.pathname.startsWith('/api/')||url.pathname.startsWith('/setup/')) {
        try{return await state.handle(route)}catch(error){manifest.unexpected.push({case:activeCase,message:error.message});return route.fulfill({status:500,contentType:'application/json',body:JSON.stringify({code:500,message:'Fixture contract failure'})})}
      }
      const path=decodeURIComponent(url.pathname).replace(/^\//,'')
      if(!spaRoutes.has(url.pathname)&&!Object.hasOwn(distFiles,path)){manifest.unexpected.push({case:activeCase,asset:url.pathname});return route.abort('blockedbyclient')}
      return route.continue()
    })
    const page=await context.newPage();activePage=page;page.setDefaultTimeout(25000)
    page.on('pageerror',error=>manifest.errors.push({case:activeCase,message:error.message}))
    page.on('console',message=>{if(message.type()==='error')manifest.errors.push({case:activeCase,console:message.text()})})
    await page.goto(origin+'/dashboard')
    await page.locator('.signal-metric--cost .signal-value').waitFor()
    assert.equal(money(await page.locator('.signal-metric--cost .signal-value').innerText()),1.25)
    assert.equal(money(await page.getByTestId('sidebar-today-cost').innerText()),1.25)
    assert.equal(state.statsCount,1,'Sidebar and dashboard share the initial summary request')
    await page.waitForLoadState('networkidle')
    const beforeThemeRequests=state.requests.length
    await page.getByRole('button',{name:scenario.lang==='zh'?'外观与主题':'Appearance and themes',exact:true}).click()
    await page.locator('input[name="customer-preset"][value="orange"]').check()
    if(scenario.dark)await page.locator('#customer-theme-picker').getByLabel(scenario.lang==='zh'?'深色':'Dark',{exact:true}).check()
    await page.keyboard.press('Escape')
    await page.waitForFunction(dark=>document.documentElement.classList.contains('dark')===dark,scenario.dark)
    assert.equal(await page.evaluate(()=>localStorage.getItem('site-theme-preset')),'orange')
    assert.equal(money(await page.locator('.signal-metric--cost .signal-value').innerText()),1.25)
    assert.equal(state.requests.length,beforeThemeRequests,'Theme changes must not fetch business APIs')
    await shot(page,'dashboard-orange')
    await sidebarGo(page,'/connect',scenario.lang,mobile);await page.getByTestId('connect-hub').waitFor()
    await page.getByTestId('connect-agent-card-codex').click();await page.getByTestId('connect-key-select').selectOption('201')
    await page.getByTestId('connect-manual').waitFor();await shot(page,'connect-selected-key')
    await page.getByTestId('connect-manual').click();await page.getByRole('dialog').waitFor()
    assert((await page.getByRole('dialog').innerText()).includes('Codex'))
    await shot(page,'connect-manual');await page.keyboard.press('Escape');await page.getByRole('dialog').waitFor({state:'detached'})
    await sidebarGo(page,'/billing',scenario.lang,mobile);await page.getByTestId('billing-page').waitFor();await page.getByText('FIXTURE-ORDER-1177',{exact:true}).waitFor()
    assert.equal(money(await page.getByTestId('billing-balance').innerText()),25.5)
    assert.equal(money(await page.getByTestId('billing-today').innerText()),1.25)
    await shot(page,'billing-orders')
    await page.getByTestId('billing-tab-redeem').focus();await page.keyboard.press('Enter');await page.locator('#code').fill('FIXTURE-REDEEM-1177')
    await page.locator('form button[type="submit"]').click()
    await page.waitForFunction(()=>document.querySelector('[data-testid="billing-balance"]')?.textContent==='$35.50')
    assert.equal(money(await page.getByTestId('sidebar-balance').innerText()),35.5);assert.equal(state.redeemCount,1)
    await shot(page,'billing-redeemed-shared-balance')
    await sidebarGo(page,'/usage',scenario.lang,mobile)
    await page.getByRole('button',{name:scenario.lang==='zh'?'错误请求':'Error Requests',exact:true}).click()
    await page.getByTestId('error-open-detail').first().focus();await page.keyboard.press('Enter');await page.getByTestId('usage-troubleshooting').waitFor()
    assert((await page.getByTestId('usage-troubleshooting').innerText()).includes('req-fixture-1177-499'))
    await shot(page,'usage-error-detail');await page.keyboard.press('Escape');await page.getByRole('dialog').waitFor({state:'detached'})
    // Reload checks persisted appearance and real route/lazy-locale boot at /usage.
    await page.reload();await page.getByRole('button',{name:scenario.lang==='zh'?'错误请求':'Error Requests',exact:true}).waitFor()
    assert.equal(await page.evaluate(()=>localStorage.getItem('site-theme-preset')),'orange')
    assert.equal(await page.evaluate(()=>document.documentElement.classList.contains('dark')),scenario.dark)
    await shot(page,'usage-reloaded')
    assert.deepEqual(state.requests.filter(r=>r.method!=='GET'),[{method:'POST',path:'/redeem'}],'Only the explicitly requested mock redemption may write')
    manifest.cases.push({...scenario,summary_requests:state.statsCount,redemptions:state.redeemCount,checks:['real-sidebar-routes','shared-summary-single-initial-request','theme-without-business-requests','real-key-configuration','billing-orders','mock-redemption-updates-shared-balance','usage-error-detail','persisted-theme','no-raw-locale-keys','no-overflow']})
    manifest.requests.push({case:activeCase,requests:state.requests});await context.close();activePage=null
  }
  assert.deepEqual(manifest.errors,[]);assert.deepEqual(manifest.unexpected,[]);assert.deepEqual(manifest.external,[])
  manifest.passed=true
} catch(error) {
  manifest.errors.push({case:activeCase,message:String(error.stack||error)})
  if(activePage)await activePage.screenshot({path:join(output,'failure.png'),fullPage:true}).catch(()=>{})
  throw error
} finally {
  if(browser)await browser.close()
  await new Promise(done=>server.close(done))
  writeFileSync(join(output,'manifest.json'),JSON.stringify(manifest,null,2)+'\n')
}
