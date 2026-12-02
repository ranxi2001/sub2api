// Real Vue components with synthetic data. No live API or provider requests.
import assert from 'node:assert/strict'
import {execFileSync} from 'node:child_process'
import {createRequire} from 'node:module'
import {mkdirSync,writeFileSync,readFileSync,rmSync,realpathSync} from 'node:fs'
import {join,resolve} from 'node:path'
import {pathToFileURL} from 'node:url'
import {createHash} from 'node:crypto'
const head=execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim()
assert.equal(head,process.env.EXPECTED_HEAD_SHA)
const out=process.env.SCREENSHOT_DIR
mkdirSync(out,{recursive:true})
const manifest={head,base:process.env.SOURCE_BASE,scope:'Actual components, CSS and locales; synthetic accounts and mocked APIs. No production, login or real save verification.',images:[],errors:[],passed:false}
const {chromium}=createRequire(join(process.env.PLAYWRIGHT_ROOT,'package.json'))('playwright')
const browser=await chromium.launch({headless:true})
try {
 for(const mode of ['before','after']){
  const root=realpathSync(resolve(mode==='before'?process.env.BASELINE_ROOT:'frontend'))
  const req=createRequire(join(root,'package.json'))
  const theme=(await import(pathToFileURL(join(root,'tailwind.config.js')).href)).default
  const {createServer}=req('vite'),vueMod=req('@vitejs/plugin-vue')
  const entry=join(root,'.ci-upstream-v0227.js')
  const source=[
   "import {createApp,h,ref} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';import {createRouter,createMemoryHistory} from 'vue-router';",
   "import {apiClient} from '/src/api/client.ts';import {adminAPI} from '/src/api/admin';import {useAuthStore} from '/src/stores/auth';import {defaultExcelBPSDefaults} from '/src/utils/excelBPSDefaults';",
   "import Edit from '/src/components/account/EditAccountModal.vue';import Manifest from '/src/components/admin/group/CodexManifestAccountsField.vue';",
   mode==='after'?"import Excluded from '/src/components/admin/RiskControlExcludedAccountsSelector.vue';":"",
   "import zh from '/src/i18n/locales/zh/index';import en from '/src/i18n/locales/en/index';import '/src/style.css';",
   "const q=new URLSearchParams(location.search),scenario=q.get('scenario'),lang=q.get('lang');window.fixtureErrors=[];",
   "apiClient.defaults.adapter=async config=>{let data={};const url=config.url||'';if(url.includes('auto-config'))data={excel_bps:defaultExcelBPSDefaults()};else if(url.includes('profiles')||url.includes('groups')||url.includes('proxies'))data=[];else if(url.includes('web-search'))data={enabled:false,providers:[]};return {data:{code:0,message:'success',data},status:200,statusText:'OK',headers:{},config}};",
   "adminAPI.accounts.list=async()=>({items:[],total:0,pages:1});",
   mode==='after'?"adminAPI.riskControl.searchAccounts=async()=>[{id:77,name:'Example OAuth account',platform:'openai',type:'oauth'}];":"",
   "const pinia=createPinia();useAuthStore(pinia).user={id:41,role:'admin',status:'active',email:'fixture@example.invalid'};",
   "const router=createRouter({history:createMemoryHistory(),routes:[{path:'/:pathMatch(.*)*',component:{render:()=>null}}]});await router.push('/admin/accounts');await router.isReady();",
   "const account={id:7,name:'Example Kimi account',platform:'kimi',type:'apikey',credentials:{api_key:'synthetic-fixture'},extra:{},concurrency:10,load_factor:10,priority:1,rate_multiplier:1,cost_multiplier:1,group_rate_multiplier:1,status:'active',group_ids:[]};",
   "const config=ref({enabled:false,account_ids:[],fallback_to_scheduler:false,keep_hidden_auto_modes:false}),excluded=ref([]);",
   "const title=lang==='zh'?'上游 v0.2.27 · 实际组件 · 虚构数据':'Upstream v0.2.27 · Actual components · Synthetic data';",
   "createApp({setup:()=>()=>h('main',{class:'p-6 max-w-4xl mx-auto space-y-4'},[h('h1',{class:'text-xl font-semibold'},title),scenario==='account'?h(Edit,{show:true,account,groups:[],proxies:[]}):scenario==='manifest'?h(Manifest,{groupId:7,modelValue:config.value,'onUpdate:modelValue':v=>config.value=v}):"+(mode==='after'?"h(Excluded,{modelValue:excluded.value,allGroups:true,groupIds:[],'onUpdate:modelValue':v=>excluded.value=v})":"null")+"])}).use(pinia).use(router).use(createI18n({legacy:false,locale:lang,messages:{zh,en}})).mount('#app');"
  ].join('\n')
  writeFileSync(entry,source,{flag:'wx'})
  const html='<!doctype html><html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="app"></div><script type="module" src="/.ci-upstream-v0227.js"></script></html>'
  const server=await createServer({root,cacheDir:join(out,mode+'-vite-cache'),configFile:false,plugins:[(vueMod.default||vueMod)(),{name:'offline-v0227',configureServer(vite){vite.middlewares.use((request,response,next)=>{if(request.url?.split('?')[0]!=='/')return next();response.setHeader('Content-Type','text/html');void vite.transformIndexHtml('/',html).then(v=>response.end(v))})}}],resolve:{alias:{'@':join(root,'src')}},css:{postcss:{plugins:[req('tailwindcss')({...theme,content:[entry,join(root,'src/**/*.{vue,js,ts,jsx,tsx}')]}),req('autoprefixer')()]}},server:{host:'127.0.0.1',port:4197,strictPort:true},optimizeDeps:{noDiscovery:true,include:['vue','vue-i18n','pinia','vue-router','axios','@vueuse/core','qrcode','dompurify','driver.js','file-saver']}})
  await server.listen()
  try{
   for(const lang of ['zh','en'])for(const scenario of ['manifest','account',...(mode==='after'?['excluded']:[])]){
    const page=await browser.newPage({viewport:{width:1280,height:1000}})
    page.setDefaultTimeout(90000)
    page.on('pageerror',e=>manifest.errors.push(e.message))
    await page.route('**/*',route=>new URL(route.request().url()).hostname==='127.0.0.1'?route.continue():route.abort())
    await page.goto('http://127.0.0.1:4197/?scenario='+scenario+'&lang='+lang,{waitUntil:'domcontentloaded',timeout:120000})
    await page.locator('main h1').waitFor()
    // Wait for Vite dependency discovery before interacting with the page.
    await page.waitForLoadState('networkidle')
    if(scenario==='manifest'){
     const toggle=page.getByTestId('codex-manifest-keep-hidden-auto-modes-toggle')
     assert.equal(await toggle.count(),mode==='after'?1:0)
     if(mode==='after'){await toggle.click();assert.equal(await toggle.getAttribute('aria-checked'),'true')}
    }else if(scenario==='account'){
     const threshold=page.locator('label').filter({hasText:lang==='zh'?'账号自动停调阈值覆盖':'Account Auto-Pause Threshold Override'}).first()
     if(mode==='after'){await threshold.waitFor();await threshold.scrollIntoViewIfNeeded()}
     else await page.locator('[data-testid="account-group-rate-multiplier"]').scrollIntoViewIfNeeded()
    }else{
     await page.locator('[data-test="excluded-account-search"]').fill('Example')
     await page.locator('[data-test="excluded-account-option-77"]').click()
     await page.locator('[data-test="excluded-account-chip-77"]').waitFor()
    }
    await page.waitForLoadState('networkidle')
    await page.evaluate(async()=>{await document.fonts.ready;await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))})
    const name=mode+'-'+scenario+'-'+lang+'.png'
    await page.screenshot({path:join(out,name),fullPage:scenario!=='account',animations:'disabled'})
    manifest.images.push({name,sha256:createHash('sha256').update(readFileSync(join(out,name))).digest('hex')})
    if(mode==='after'&&scenario==='excluded'&&lang==='zh'){
     await page.setViewportSize({width:420,height:900});await page.evaluate(()=>document.documentElement.classList.add('dark'))
     const mobile='after-excluded-mobile-dark.png';await page.screenshot({path:join(out,mobile),fullPage:true,animations:'disabled'});manifest.images.push({name:mobile,sha256:createHash('sha256').update(readFileSync(join(out,mobile))).digest('hex')})
    }
    await page.close()
   }
  }finally{await server.close();rmSync(entry,{force:true})}
 }
 assert.deepEqual(manifest.errors,[]);manifest.passed=true
}finally{writeFileSync(join(out,'manifest.json'),JSON.stringify(manifest,null,2));await browser.close()}
