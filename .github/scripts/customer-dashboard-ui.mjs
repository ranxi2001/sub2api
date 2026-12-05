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
const manifest = {head,base:process.env.SOURCE_BASE,scope:'Real Vue dashboard components, mock APIs and synthetic data; no full DashboardView, production or billing validation.',images:[],errors:[],passed:false}
const {chromium} = createRequire(join(process.env.PLAYWRIGHT_ROOT,'package.json'))('playwright')
const browser = await chromium.launch({headless:true})
try {
 for (const mode of ['before','after']) {
  const root = realpathSync(resolve(mode==='before'?process.env.BASELINE_ROOT:'frontend'))
  const req = createRequire(join(root,'package.json'))
  const {build,preview} = req('vite'), vue = req('@vitejs/plugin-vue')
  const theme = (await import(pathToFileURL(join(root,'tailwind.config.js')).href)).default
  const entry = join(root,'.ci-dashboard.js'), html = join(root,'.ci-dashboard.html')
  writeFileSync(entry,readFileSync('.github/scripts/customer-dashboard-fixture.mjs'),{flag:'wx'})
  writeFileSync(html,'<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="data:,"></head><body><div id="app"></div><script type="module" src="/.ci-dashboard.js"></script></body></html>',{flag:'wx'})
  let server
  try {
   const outDir = join(out,mode+'-build')
   await build({root,configFile:false,plugins:[(vue.default||vue)()],resolve:{alias:{'@':join(root,'src')},dedupe:['vue','pinia','vue-router','vue-i18n']},css:{postcss:{plugins:[req('tailwindcss')({...theme,content:[entry,join(root,'src/**/*.{vue,js,ts}')]}),req('autoprefixer')()]}},build:{outDir,target:'esnext',emptyOutDir:true,minify:false,rollupOptions:{input:html}}})
   server = await preview({root,configFile:false,build:{outDir},preview:{host:'127.0.0.1',port:4198,strictPort:true}})
   for (const scenario of [{name:'desktop-zh',width:1440,lang:'zh'}, {name:'mobile-dark-zh',width:390,lang:'zh',dark:true}, {name:'simple-en',width:1280,lang:'en',simple:true}]) {
    const page = await browser.newPage({viewport:{width:scenario.width,height:1000},reducedMotion:'reduce'})
    const errors = []
    page.on('pageerror',e=>errors.push(e.message))
    page.on('console',m=>{if(m.type()==='error')errors.push(m.text())})
    await page.route('**/*',route=>{
     const url = new URL(route.request().url())
     if(url.origin==='http://127.0.0.1:4198'&&!url.pathname.startsWith('/api/')) return route.continue()
     errors.push('Unexpected network request '+url);return route.abort()
    })
    await page.addInitScript(dark=>{if(dark)document.documentElement.classList.add('dark')},scenario.dark)
    await page.goto('http://127.0.0.1:4198/.ci-dashboard.html?lang='+scenario.lang+(scenario.simple?'&simple=1':''))
    await page.waitForFunction(()=>window.fixtureReady)
    await page.waitForLoadState('networkidle')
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
    const name=mode+'-'+scenario.name+'.png'
    const png=await page.screenshot({path:join(out,name),fullPage:true,animations:'disabled'})
    assert.ok(png.length>20000,'screenshot must contain rendered components')
    manifest.images.push({name,source:mode==='before'?manifest.base:head,sha256:createHash('sha256').update(png).digest('hex')})
    await page.close()
   }
  } finally {await server?.httpServer.close();rmSync(entry,{force:true});rmSync(html,{force:true})}
 }
 manifest.passed=true
} catch(error){manifest.errors.push(String(error));throw error}
finally {writeFileSync(join(out,'manifest.json'),JSON.stringify(manifest,null,2));await browser.close()}
