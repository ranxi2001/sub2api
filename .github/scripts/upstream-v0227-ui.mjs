// Real Vue components with synthetic data. No live API or provider requests.
import assert from 'node:assert/strict'
import {execFileSync} from 'node:child_process'
import {createRequire} from 'node:module'
import {mkdirSync,writeFileSync,rmSync,realpathSync} from 'node:fs'
import {join,resolve} from 'node:path'
import {pathToFileURL} from 'node:url'
import {createHash} from 'node:crypto'
const head=execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim()
assert.equal(head,process.env.EXPECTED_HEAD_SHA)
assert.equal(process.env.SOURCE_BASE,'d6d99d04ded59b89df6505169090dc4d870b879d')
const out=process.env.SCREENSHOT_DIR
mkdirSync(out,{recursive:true})
const manifest={head,base:process.env.SOURCE_BASE,renderer:'vite-static-build-preview',scope:'Actual components, CSS and locales; synthetic accounts and mocked APIs. No production, login or real save verification.',images:[],diagnostics:[],errors:[],passed:false}
const {chromium}=createRequire(join(process.env.PLAYWRIGHT_ROOT,'package.json'))('playwright')
const browser=await chromium.launch({headless:true})
try {
 for(const mode of ['before','after']){
  const root=realpathSync(resolve(mode==='before'?process.env.BASELINE_ROOT:'frontend'))
  assert.equal(execFileSync('git',['-C',root,'rev-parse','HEAD'],{encoding:'utf8'}).trim(),mode==='before'?manifest.base:head)
  const req=createRequire(join(root,'package.json'))
  const theme=(await import(pathToFileURL(join(root,'tailwind.config.js')).href)).default
  const {build,preview}=req('vite'),vueMod=req('@vitejs/plugin-vue')
  const entry=join(root,'.ci-upstream-v0227.js')
  const source=[
   "import {createApp,h,ref,nextTick} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';import {createRouter,createMemoryHistory} from 'vue-router';",
   "import {apiClient} from '/src/api/client.ts';import {useAuthStore} from '/src/stores/auth';",
   "import Edit from '/src/components/account/EditAccountModal.vue';import Manifest from '/src/components/admin/group/CodexManifestAccountsField.vue';",
   mode==='after'?"import Excluded from '/src/components/admin/RiskControlExcludedAccountsSelector.vue';":"",
   "import zh from '/src/i18n/locales/zh/index';import en from '/src/i18n/locales/en/index';import '/src/style.css';",
   "const q=new URLSearchParams(location.search),scenario=q.get('scenario'),lang=q.get('lang');window.fixtureErrors=[];window.fixtureRequests=[];window.fixturePending=0;window.fixtureReady=false;window.fixtureDocument=crypto.randomUUID();window.fixtureNextTick=nextTick;",
   "window.addEventListener('unhandledrejection',e=>window.fixtureErrors.push(String(e.reason)));",
   `apiClient.defaults.adapter=async config=>{
    const method=(config.method||'get').toUpperCase(),url=config.url||'';
    window.fixtureRequests.push({method,url,params:config.params});window.fixturePending++;
    try{
     let data;
     if(scenario==='account'&&method==='GET'&&url==='/admin/accounts/management-capabilities')data={web_search_enabled:false,account_quota_notify_enabled:false,concurrency_upgrade_enabled:false};
     else if(scenario==='account'&&method==='GET'&&url==='/admin/accounts/7/cost-guard')data={ config: { enabled: false, auto_resume: true, max_rate_multiplier: 0, max_age_seconds: 900, hysteresis_percent: 5 }, revision: '2026-12-06T12:00:00Z', evaluation: { status: 'disabled', reason: 'disabled', source: 'sub2api.effective_rate_multiplier', checked_at: '2026-12-06T12:00:00Z', held: false } };
     else if(scenario==='account'&&method==='GET'&&url==='/admin/tls-fingerprint-profiles')data=[];
     else if(scenario==='excluded'&&method==='GET'&&url==='/admin/risk-control/accounts/search'&&config.params?.all_groups===true)data=[{id:77,name:'Example OAuth account',platform:'openai',type:'oauth'}];
     else throw new Error('Unexpected fixture API: '+method+' '+url);
     return {data:{code:0,message:'success',data},status:200,statusText:'OK',headers:{},config};
    }catch(error){window.fixtureErrors.push(String(error));throw error}finally{window.fixturePending--}
   };`,
   "const pinia=createPinia();useAuthStore(pinia).user={id:41,role:'admin',status:'active',email:'fixture@example.invalid'};",
   "const router=createRouter({history:createMemoryHistory(),routes:[{path:'/:pathMatch(.*)*',component:{render:()=>null}}]});await router.push('/admin/accounts');await router.isReady();",
   "const account={id:7,name:'Example Kimi account',platform:'kimi',type:'apikey',credentials:{api_key:'synthetic-fixture'},extra:{},concurrency:10,load_factor:10,priority:1,rate_multiplier:1,cost_multiplier:1,group_rate_multiplier:1,status:'active',group_ids:[]};",
   "const config=ref({enabled:false,account_ids:[],fallback_to_scheduler:false,keep_hidden_auto_modes:false}),excluded=ref([]);",
   "const title=lang==='zh'?'上游 v0.2.27 · 实际组件 · 虚构数据':'Upstream v0.2.27 · Actual components · Synthetic data';",
   "const app=createApp({setup:()=>()=>h('main',{class:'p-6 max-w-4xl mx-auto space-y-4'},[h('h1',{class:'text-xl font-semibold'},title),scenario==='account'?h(Edit,{show:true,account,groups:[],proxies:[]}):scenario==='manifest'?h(Manifest,{groupId:7,modelValue:config.value,'onUpdate:modelValue':v=>config.value=v}):"+(mode==='after'?"h(Excluded,{modelValue:excluded.value,allGroups:true,groupIds:[],'onUpdate:modelValue':v=>excluded.value=v})":"null")+"])}).use(pinia).use(router).use(createI18n({legacy:false,locale:lang,messages:{zh,en}}));app.config.errorHandler=(error)=>{window.fixtureErrors.push(String(error));console.error(error)};app.config.warnHandler=(message)=>{window.fixtureErrors.push(message);console.warn(message)};app.mount('#app');await nextTick();window.fixtureReady=true;"
  ].join('\n')
  writeFileSync(entry,source,{flag:'wx'})
  const html='<!doctype html><html><head><link rel="icon" href="data:,"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="app"></div><script type="module" src="/.ci-upstream-v0227.js"></script></body></html>'
  const htmlPath=join(root,'.ci-upstream-v0227.html')
  writeFileSync(htmlPath,html,{flag:'wx'})
  const outDir=join(out,mode+'-build')
  let server
  try{
   // Build each source revision once. Preview has no optimizer/HMR navigation
   // that can replace a mounted scene between assertions and its screenshot.
   await build({root,configFile:false,plugins:[(vueMod.default||vueMod)()],resolve:{alias:{'@':join(root,'src')},dedupe:['vue','vue-router','pinia','vue-i18n']},css:{postcss:{plugins:[req('tailwindcss')({...theme,content:[entry,htmlPath,join(root,'src/**/*.{vue,js,ts,jsx,tsx}')]}),req('autoprefixer')()]}},build:{outDir,target:'esnext',emptyOutDir:true,minify:false,rollupOptions:{input:htmlPath}}})
   server=await preview({root,configFile:false,build:{outDir},preview:{host:'127.0.0.1',port:4197,strictPort:true}})
   for(const lang of ['zh','en'])for(const scenario of ['manifest','account',...(mode==='after'?['excluded']:[])]){
    const page=await browser.newPage({viewport:{width:1280,height:1000}})
    page.setDefaultTimeout(90000)
    const diagnostics={mode,lang,scenario,navigations:[],console:[],requests:[],failures:[]}
    manifest.diagnostics.push(diagnostics)
    const fail=message=>{diagnostics.failures.push(message);manifest.errors.push({mode,lang,scenario,message})}
    page.on('pageerror',e=>fail('pageerror: '+e.message))
    page.on('console',message=>{diagnostics.console.push({type:message.type(),text:message.text()});if(['error','warning'].includes(message.type()))fail('console '+message.type()+': '+message.text())})
    page.on('framenavigated',frame=>{if(frame===page.mainFrame())diagnostics.navigations.push(frame.url())})
    page.on('requestfailed',request=>fail('requestfailed: '+request.url()+' '+request.failure()?.errorText))
    page.on('response',response=>{if(response.status()>=400)fail('HTTP '+response.status()+': '+response.url())})
    await page.route('**/*',async route=>{
     const request=route.request(),url=new URL(request.url())
     diagnostics.requests.push({method:request.method(),url:request.url()})
     if(url.origin==='http://127.0.0.1:4197'&&request.method()==='GET'&&!url.pathname.startsWith('/api/'))return route.continue()
     fail('Unexpected network request: '+request.method()+' '+request.url());await route.abort()
    })
    await page.goto('http://127.0.0.1:4197/.ci-upstream-v0227.html?scenario='+scenario+'&lang='+lang,{waitUntil:'domcontentloaded',timeout:120000})
    await page.waitForFunction(()=>window.fixtureReady===true&&window.fixturePending===0)
    await page.locator('main h1').waitFor({state:'visible'})
    // Static output avoids HMR; still wait for assets and Vue to settle.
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
    const component=page.locator(scenario==='account'?'[role="dialog"] .modal-content':scenario==='excluded'?'[data-test="excluded-accounts-section"]':'main')
    const control=scenario==='manifest'?page.getByTestId(mode==='after'?'codex-manifest-keep-hidden-auto-modes-toggle':'codex-manifest-toggle'):scenario==='account'?page.locator(mode==='after'?'[data-testid="account-scheduling-threshold-override-enabled"]':'[data-testid="account-group-rate-multiplier"]'):page.locator('[data-test="excluded-account-chip-77"]')
    const verifyState=async()=>{
     assert.ok(await page.locator('main h1').isVisible(),'fixture heading must remain visible')
     assert.equal(await component.isVisible(),true,'component must remain visible')
     assert.equal(await control.isVisible(),true,'scenario control must remain visible')
     if(scenario==='manifest'){
      const toggle=page.getByTestId('codex-manifest-keep-hidden-auto-modes-toggle')
      assert.equal(await toggle.count(),mode==='after'?1:0)
      if(mode==='after')assert.equal(await toggle.getAttribute('aria-checked'),'true')
     }else if(scenario==='excluded')assert.match(await control.innerText(),/Example OAuth account/)
     else if(mode==='after')assert.equal(await page.getByTestId('account-scheduling-threshold-section').isVisible(),true)
     const errors=await page.evaluate(()=>window.fixtureErrors)
     assert.deepEqual(errors,[],'Vue/fixture diagnostics must be clean')
     assert.deepEqual(diagnostics.failures,[],'browser diagnostics must be clean')
    }
    const capture=async(name)=>{
     await page.waitForFunction(()=>window.fixtureReady===true&&window.fixturePending===0)
     await page.waitForLoadState('networkidle')
     await control.scrollIntoViewIfNeeded()
     await page.evaluate(async()=>{
      await window.fixtureNextTick();await document.fonts.ready
      await Promise.all(document.getAnimations().filter(a=>a.effect?.getTiming().iterations!==Infinity).map(a=>a.finished))
      await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)))
     })
     // Playwright visibility alone permits opacity:0. Wait for the actual
     // component and every ancestor to finish any enter/fade transition.
     for(const locator of [component,control])await locator.evaluate(async element=>{
      let previous='',stableFrames=0
      for(let frame=0;frame<120;frame++){
       let opaque=element.isConnected
       for(let node=element;node instanceof Element;node=node.parentElement){const style=getComputedStyle(node);if(Number(style.opacity)<0.99||style.visibility!=='visible'||style.display==='none')opaque=false}
       const rect=element.getBoundingClientRect(),position=JSON.stringify([rect.x,rect.y,rect.width,rect.height,scrollX,scrollY])
       const visible=opaque&&rect.width>0&&rect.height>0&&rect.bottom>0&&rect.right>0&&rect.top<innerHeight&&rect.left<innerWidth
       stableFrames=visible&&position===previous?stableFrames+1:0;previous=position
       if(stableFrames>=3)return
       await new Promise(requestAnimationFrame)
      }
      throw new Error('Component/control did not settle visibly')
     })
     await verifyState()
     const documentID=await page.evaluate(()=>window.fixtureDocument)
     const navigations=diagnostics.navigations.length
     const png=await page.screenshot({path:join(out,name),fullPage:scenario!=='account',animations:'disabled'})
     const pixels=await page.evaluate(async base64=>{
      const image=new Image();image.src='data:image/png;base64,'+base64;await image.decode()
      const canvas=document.createElement('canvas');canvas.width=image.width;canvas.height=image.height
      const context=canvas.getContext('2d');context.drawImage(image,0,0)
      const {data}=context.getImageData(0,0,canvas.width,canvas.height),colors=new Map()
      for(let i=0;i<data.length;i+=4){const color=(data[i]<<16)|(data[i+1]<<8)|data[i+2];colors.set(color,(colors.get(color)||0)+1)}
      let dominant=0;for(const count of colors.values())dominant=Math.max(dominant,count)
      return {width:image.width,height:image.height,colors:colors.size,nonUniformPixels:image.width*image.height-dominant}
     },png.toString('base64'))
     assert.ok(pixels.colors>8&&pixels.nonUniformPixels>Math.max(100,pixels.width*pixels.height/1000),'blank/near-blank screenshot: '+JSON.stringify(pixels))
     assert.equal(await page.evaluate(()=>window.fixtureDocument),documentID,'page reloaded during capture')
     assert.equal(diagnostics.navigations.length,navigations,'navigation during capture')
     await verifyState()
     diagnostics.fixtureRequests=await page.evaluate(()=>window.fixtureRequests)
     manifest.images.push({name,mode,scenario,lang,source:mode==='before'?manifest.base:head,documentID,pixels,sha256:createHash('sha256').update(png).digest('hex')})
    }
    await capture(mode+'-'+scenario+'-'+lang+'.png')
    if(mode==='after'&&scenario==='excluded'&&lang==='zh'){
     await page.setViewportSize({width:420,height:900});await page.evaluate(()=>document.documentElement.classList.add('dark'))
     await capture('after-excluded-mobile-dark.png')
    }
    await page.close()
   }
  }finally{
   try{if(server)await new Promise((resolve,reject)=>server.httpServer.close(error=>error?reject(error):resolve()))}
   finally{rmSync(entry,{force:true});rmSync(htmlPath,{force:true})}
  }
 }
 assert.equal(manifest.images.length,11);assert.deepEqual(manifest.errors,[]);manifest.passed=true
}catch(error){manifest.errors.push({message:String(error),stack:error.stack});throw error}finally{writeFileSync(join(out,'manifest.json'),JSON.stringify(manifest,null,2));await browser.close()}
