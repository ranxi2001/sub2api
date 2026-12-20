import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import { mkdirSync, writeFileSync, readFileSync, symlinkSync, rmSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { stores, batchAccess, html, usage } from './customer-navigation-fixture.mjs'
// Fictional VIP auto-credit state: a non-zero outstanding amount so the
// evidence covers the same-line balance suffix (Xi 2026-12-21).
const autoCredit = `export async function getMyAutoCredit(){return {enabled:true,outstanding:'5000',entries:[],has_more:false,next_before_id:0}}`
const local = process.env.CUSTOMER_NAV_LOCAL === '1'
assert(local || process.env.CI === 'true', 'Use CI or explicit CUSTOMER_NAV_LOCAL=1')
const root = process.cwd(), head = process.env.CANDIDATE_SHA, base = 'acc68be3e3aa885a09dcf200836ed88f04bf9c01'
const git = (...args) => execFileSync('git', args, { encoding:'utf8' }).trim()
assert.equal(git('rev-parse','HEAD'),head)
const output=resolve(process.env.EVIDENCE_DIR), temp=resolve(process.env.RUNNER_TEMP)
mkdirSync(output,{recursive:true})
const requireFrontend=createRequire(join(root,'frontend/package.json'))
const {createServer}=requireFrontend('vite'), vueModule=requireFrontend('@vitejs/plugin-vue')
const tailwind=requireFrontend('tailwindcss'), autoprefixer=requireFrontend('autoprefixer')
const {chromium}=await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT,'index.mjs')).href)
const browser=await chromium.launch({headless:true})
const manifest={base,head,environment:local?'local-authorized':'github-actions',browser:browser.version(),scenarios:[],screenshots:[],errors:[],passed:false,boundary:'Actual AppSidebar, FeatureSearch, BaseDialog, AnnouncementBell, NewFeatureBadge and VersionBadge; full source archives and repository CSS/locales. Fictional Pinia stores and destination route records. No component stubs, backend, real account data, production or paid requests.'}
const hash = file => createHash('sha256').update(readFileSync(file)).digest('hex')
manifest.fixture_sha256=hash('.github/scripts/customer-navigation-fixture.mjs')
manifest.harness_sha256=hash('.github/scripts/customer-navigation-evidence.mjs')
try {
 for(const mode of ['before','after']) {
  const revision=mode==='before'?base:head, tree=join(temp,`customer-nav-${mode}-${head}`)
  mkdirSync(tree,{recursive:true})
  const tar=join(tree,'source.tar');execFileSync('git',['archive','--format=tar',`--output=${tar}`,revision]);execFileSync('tar',['-xf',tar,'-C',tree])
  const frontend=join(tree,'frontend');symlinkSync(join(root,'frontend/node_modules'),join(frontend,'node_modules'),'dir')
  const virtual={ 'virtual:customer-stores':stores, 'virtual:batch-access':batchAccess, 'virtual:customer-usage':usage, 'virtual:auto-credit':autoCredit }
  process.chdir(frontend)
  const server=await createServer({root:frontend,configFile:false,cacheDir:process.env.VITE_CACHE_DIR?join(process.env.VITE_CACHE_DIR,mode):join(tree,'.vite-cache'),plugins:[(vueModule.default||vueModule)(),{
   name:'customer-navigation-fixture',resolveId(id){if(virtual[id])return '\0'+id},load(id){return virtual[id.slice(1)]},
   configureServer(vite){vite.middlewares.use((req,res,next)=>{if(req.url?.split('?')[0]==='/'){res.setHeader('Content-Type','text/html');void vite.transformIndexHtml('/',html).then(value=>res.end(value));return}next()})}
  }],resolve:{alias:[{find:/^@\/stores(?:\/(?:app|auth|announcements|lottery))?$/,replacement:'virtual:customer-stores'},{find:'@/api/usage',replacement:'virtual:customer-usage'},{find:'@/api/autoCredit',replacement:'virtual:auto-credit'},{find:'@/composables/useBatchImageAccess',replacement:'virtual:batch-access'},{find:'@',replacement:join(frontend,'src')}]},css:{postcss:{plugins:[tailwind({config:join(frontend,'tailwind.config.js')}),autoprefixer()]}},server:{host:'127.0.0.1',port:4181,strictPort:true},optimizeDeps:{include:['vue','vue-router','pinia','vue-i18n']}})
  await server.listen()
  try {
   for(const scenario of [{name:'desktop-light',width:1280,dark:false,lang:'zh'},{name:'mobile-dark',width:390,dark:true,lang:'zh'},{name:'desktop-english',width:1280,dark:false,lang:'en'}]) {
    const context=await browser.newContext({viewport:{width:scenario.width,height:1000},reducedMotion:'reduce'})
    const page=await context.newPage()
    await page.route('**/*',route=>{const url=new URL(route.request().url());if(url.origin==='http://127.0.0.1:4181'&&!url.pathname.startsWith('/api/'))return route.continue();manifest.errors.push('Blocked network: '+url.origin+url.pathname);return route.abort()})
    page.on('pageerror',error=>manifest.errors.push(error.message))
    await page.goto(`http://127.0.0.1:4181/?lang=${scenario.lang}`,{waitUntil:'networkidle'})
    await page.locator('aside nav a[href="/keys"]').waitFor()
    if(scenario.dark)await page.evaluate(()=>document.documentElement.classList.add('dark'))
    const shot=async label=>{await page.evaluate(()=>document.fonts.ready);await page.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))));await page.waitForFunction(()=>!document.querySelector('.modal-enter-active,.modal-enter-from,.modal-enter-to,.modal-leave-active'));const file=`${mode}-${scenario.name}-${label}.png`;await page.screenshot({path:join(output,file),fullPage:true,animations:'disabled'});manifest.screenshots.push({file,revision,sha256:hash(join(output,file))})}
    await shot('initial')
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),'No page overflow')
    if(mode==='after') {
     assert.equal(await page.locator('[data-customer-section]').count(),4)
     await page.getByTestId('sidebar-today-cost').filter({hasText:'1.25'}).waitFor()
     assert((await page.getByTestId('sidebar-balance').innerText()).includes('12.50'))
     assert.equal(await page.evaluate(()=>window.__summaryRequests),1)
     assert.equal(await page.getByTestId('customer-sidebar-summary').locator('button').count(),0)
     assert.equal(await page.getByTestId('customer-sidebar-summary').locator('a[href="/purchase"]').count(),1)
     assert.equal(await page.getByTestId('customer-sidebar-summary').locator('a[href="/usage"]').count(),1)
     assert.equal(await page.getByTestId('sidebar-outstanding').count(),1)
     assert((await page.getByTestId('sidebar-outstanding').innerText()).includes('5,000.00'))
     const balanceBox=await page.getByTestId('sidebar-balance').boundingBox(), outstandingBox=await page.getByTestId('sidebar-outstanding').boundingBox()
     assert(balanceBox&&outstandingBox&&outstandingBox.x>=balanceBox.x&&outstandingBox.y<balanceBox.y+balanceBox.height&&balanceBox.y<outstandingBox.y+outstandingBox.height,'Outstanding suffix shares the balance line')
     await shot('summary-card')
     const section=page.locator('[data-customer-section="support"]'), toggle=section.locator('button').first()
     await toggle.click();assert.equal(await toggle.getAttribute('aria-expanded'),'false')
     await page.evaluate(()=>window.__nav.router.push('/support-tickets/42'))
     await page.waitForFunction(()=>document.querySelector('[data-customer-section="support"] button')?.getAttribute('aria-expanded')==='true')
     assert.equal(await section.locator('a[href="/support-tickets"]').getAttribute('aria-current'),'page')
     await section.locator('a[target="_blank"]').scrollIntoViewIfNeeded()
     await shot('support-and-docs')
     await page.keyboard.press('Control+k');await page.getByRole('combobox').waitFor()
     await page.getByRole('combobox').fill('API');await page.waitForFunction(()=>document.querySelectorAll('[role=option]').length===1)
     await shot('keyboard-search')
     await page.getByRole('combobox').press('Enter');await page.waitForFunction(()=>window.__nav.router.currentRoute.value.path==='/keys')
     if(scenario.width===390)await page.waitForFunction(()=>window.__nav.app.mobileOpen===false)
     await page.evaluate(()=>{window.__nav.app.mobileOpen=true;window.__nav.app.cachedPublicSettings.payment_enabled=false;window.__nav.app.cachedPublicSettings.subscription_enabled=false;window.__nav.app.cachedPublicSettings.support_ticket_enabled=false})
     await page.waitForFunction(()=>!document.querySelector('nav a[href="/purchase"]'))
     for(const path of ['/purchase','/orders','/subscriptions','/support-tickets'])assert.equal(await page.locator(`nav a[href="${path}"]`).count(),0)
     await page.keyboard.press('Control+k');await page.getByRole('combobox').fill('/orders');await page.waitForFunction(()=>document.querySelectorAll('[role=option]').length===0)
     await page.keyboard.press('Escape');await page.getByRole('combobox').waitFor({state:'detached'})
     await page.evaluate(()=>window.__nav.app.sidebarCollapsed=true)
     await shot('collapsed-disabled-features')
     assert(await page.locator('a[href="/keys"]').getAttribute('aria-label'))
     await page.evaluate(()=>{window.__nav.app.sidebarCollapsed=false;window.__nav.auth.isSimpleMode=true})
     await page.waitForFunction(()=>!document.querySelector('nav a[href="/billing"]'))
     assert.equal(await page.locator('nav a[href="/connect"]').count(),1)
     await page.evaluate(()=>window.__nav.auth.user.role='observer')
     await page.waitForFunction(()=>!document.querySelector('[data-customer-section]'))
     assert.equal(await page.locator('[aria-haspopup="dialog"]').count(),0)
     manifest.scenarios.push({...scenario,mode,checks:['shared-summary','unknown-and-stale-regression-in-vitest','summary-quick-links','summary-outstanding-same-line','sections','deep-link-reveal','nested-active','keyboard-search-enter','escape','mobile-close','feature-flags-and-search','collapsed-label','simple-mode','observer-isolation','no-overflow']})
    } else manifest.scenarios.push({...scenario,mode,checks:['original-flat-sidebar','no-overflow']})
    await context.close()
   }
  } finally {await server.close();process.chdir(root);rmSync(tree,{recursive:true,force:true})}
 }
 assert.deepEqual(manifest.errors,[]);manifest.passed=true
} catch(error) {manifest.errors.push(String(error.stack || error));throw error
} finally {await browser.close();writeFileSync(join(output,'manifest.json'),JSON.stringify(manifest,null,2)+'\n')}
