import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { readFileSync, writeFileSync, mkdirSync, rmSync, realpathSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { createHash } from 'node:crypto'
const head = execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim()
assert.equal(head,process.env.EXPECTED_HEAD_SHA)
const out = process.env.SCREENSHOT_DIR
mkdirSync(out,{recursive:true})
const manifest = {renderer:process.env.EVIDENCE_DEV?'vite-dev':'vite-static-build',head,base:process.env.SOURCE_BASE,scope:'Real Vue dashboard components, mock APIs and synthetic data; no full DashboardView, production or billing validation.',images:[],errors:[],passed:false}
const {chromium} = createRequire(join(process.env.PLAYWRIGHT_ROOT,'package.json'))('playwright')
const browser = await chromium.launch({headless:true})
try {
 for (const mode of ['before','after']) {
  const root = realpathSync(resolve(mode==='before'?process.env.BASELINE_ROOT:'frontend'))
  const req = createRequire(join(root,'package.json'))
  const {build,preview,createServer} = req('vite'), vue = req('@vitejs/plugin-vue')
  const theme = (await import(pathToFileURL(join(root,'tailwind.config.js')).href)).default
  const entry = join(root,'.ci-dashboard.js'), html = join(root,'.ci-dashboard.html')
  const fixture = readFileSync('.github/scripts/customer-dashboard-fixture.mjs','utf8').replace('/* THEME_SETUP */',mode==='after'?`
import {applySiteTheme, DEFAULT_SITE_THEME, setThemePreset, setColorModePreference} from '/src/composables/useSiteTheme.ts'
applySiteTheme(DEFAULT_SITE_THEME, {colorMode:true})
setThemePreset(query.get('preset') || null)
setColorModePreference(query.has('dark') ? 'dark' : 'light')
window.fixtureSwitchTheme = () => setThemePreset('orange')
`: '')
  writeFileSync(entry,fixture,{flag:'wx'})
  writeFileSync(html,'<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="data:,"></head><body><div id="app"></div><script type="module" src="/.ci-dashboard.js"></script></body></html>',{flag:'wx'})
  let server
  try {
   const outDir = join(out,mode+'-build')
   const config = {root,configFile:false,plugins:[(vue.default||vue)()],resolve:{alias:{'@':join(root,'src')},dedupe:['vue','pinia','vue-router','vue-i18n']},css:{postcss:{plugins:[req('tailwindcss')({...theme,content:[entry,join(root,'src/**/*.{vue,js,ts}')]}),req('autoprefixer')()]}}}
   if(process.env.EVIDENCE_DEV){
    server = await createServer({...config,cacheDir:join(out,'vite-cache-'+mode),server:{host:'127.0.0.1',port:4198,strictPort:true,fs:{allow:[root,resolve('frontend/node_modules')]}},optimizeDeps:{include:['vue','pinia','vue-router','vue-i18n','axios','chart.js','vue-chartjs','@vueuse/core']}})
    await server.listen()
   }else{
    await build({...config,build:{outDir,target:'esnext',emptyOutDir:true,minify:false,rollupOptions:{input:html}}})
    server = await preview({root,configFile:false,build:{outDir},preview:{host:'127.0.0.1',port:4198,strictPort:true}})
   }
   for (const scenario of [{name:'desktop-zh',width:1440,lang:'zh'}, {name:'mobile-dark-zh',width:390,lang:'zh',dark:true}, {name:'simple-en',width:1280,lang:'en',simple:true}, {name:'orange-desktop-zh',width:1440,lang:'zh',preset:'orange'}]) {
    const page = await browser.newPage({viewport:{width:scenario.width,height:1000},reducedMotion:'reduce'})
    const errors = []
    page.on('pageerror',e=>errors.push(e.message))
    page.on('console',m=>{if(m.type()==='error')errors.push(m.text())})
    await page.route('**/*',route=>{
     const url = new URL(route.request().url())
     if(url.origin==='http://127.0.0.1:4198'&&!url.pathname.startsWith('/api/')) return route.continue()
     errors.push('Unexpected network request '+url);return route.abort()
    })
    await page.goto('http://127.0.0.1:4198/.ci-dashboard.html?lang='+scenario.lang+(scenario.simple?'&simple=1':'')+(scenario.dark?'&dark=1':'')+(scenario.preset?'&preset='+scenario.preset:''))
    await page.waitForFunction(()=>window.fixtureReady)
    await page.waitForLoadState('networkidle')
    await page.waitForFunction(()=>window.fixtureReady)
    await page.locator('canvas').first().waitFor()
    if(mode==='after') {
     assert.equal(await page.locator('.signal-metric--balance').count(),scenario.simple?0:1)
     assert.equal(await page.locator('.signal-platforms').count(),scenario.simple?0:1)
     assert.ok((await page.locator('.signal-recent').innerText()).includes('2026-12-01 – 2026-12-07'))
     assert.ok((await page.locator('.signal-recent').innerText()).includes('example-upstream-revision'))
     await page.locator('.signal-refresh').click()
     assert.ok(await page.evaluate(()=>window.fixtureEvents.includes('refresh')))
     const key = page.locator('.signal-actions button').first()
     await key.focus();await page.keyboard.press('Enter')
     await page.waitForFunction(()=>window.fixtureEvents.includes('/keys'))
     assert.equal(await page.locator('.signal-actions button').count(),4,'batch access must remain available')
     assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'page must not overflow')
    }
    await page.evaluate(async()=>{await document.fonts.ready;await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))})
    assert.deepEqual(await page.evaluate(()=>window.fixtureErrors),[])
    assert.deepEqual(errors,[])
    await page.evaluate(()=>scrollTo({top:0,left:0,behavior:'instant'}))
    const name=mode+'-'+scenario.name+'.png'
    const png=await page.screenshot({path:join(out,name),fullPage:true,animations:'disabled'})
    assert.ok(png.length>20000,'screenshot must contain rendered components')
    manifest.images.push({name,source:mode==='before'?manifest.base:head,sha256:createHash('sha256').update(png).digest('hex')})
    await page.close()
   }
  } finally {if(process.env.EVIDENCE_DEV)await server?.close();else await server?.httpServer.close();rmSync(entry,{force:true});rmSync(html,{force:true})}
 }
 manifest.passed=true
} catch(error){manifest.errors.push(String(error));throw error}
finally {writeFileSync(join(out,'manifest.json'),JSON.stringify(manifest,null,2));await browser.close()}
