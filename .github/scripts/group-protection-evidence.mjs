// Render real before/after components and repository CSS with fictional data.
import assert from 'node:assert/strict'
import {execFileSync} from 'node:child_process'
import {mkdirSync,readFileSync,symlinkSync,writeFileSync} from 'node:fs'
import {createRequire} from 'node:module'
import {join,resolve} from 'node:path'
import {pathToFileURL} from 'node:url'
assert.equal(process.env.CI,'true')
const git=(...args)=>execFileSync('git',args,{encoding:'utf8'}).trim()
const candidate=process.env.CANDIDATE_SHA
assert.match(candidate||'',/^[0-9a-f]{40}$/)
assert.equal(git('rev-parse','HEAD'),candidate)
const baseline='c6bcdb314c5788d9c65996c9fbe0e9bf2619ac5d'
const output=resolve(process.env.SCREENSHOT_DIR)
mkdirSync(output,{recursive:true})
const manifest={candidate,baseline,boundary:'Real component preview with mock admin API; GroupsView entry is covered separately in vitest. No production calls.',screenshots:[],errors:[]}
const entry=`
import {createApp} from 'vue';import {createPinia} from 'pinia';
import {createI18n} from 'vue-i18n';import zh from '/src/i18n/locales/zh/admin/overview.ts';import en from '/src/i18n/locales/en/admin/overview.ts';
import {apiClient} from '/src/api/client.ts';import Component from '/src/components/admin/group/GroupAntiDistillationSettings.vue';import '/src/style.css';
const locale=new URL(location.href).searchParams.get('locale')||'zh';
const state=window.__protection={reads:0,writes:[],config:JSON.parse(localStorage.getItem('fixture-protection')||'null')||{enabled:false,pause_minutes:5}};
apiClient.defaults.adapter=async request=>{
 if(request.url!=='/admin/groups/41/anti-distillation')throw Error('Unexpected mock endpoint '+request.url);
 if(request.method==='put'){state.config=JSON.parse(request.data);state.writes.push(state.config);localStorage.setItem('fixture-protection',JSON.stringify(state.config));}
 else if(request.method==='get')state.reads++;else throw Error('Unexpected method');
 return{data:{code:0,message:'success',data:{...state.config}},status:200,statusText:'OK',headers:{},config:request};
};
const app=createApp({components:{Component},template:'<main class="mx-auto max-w-3xl p-6"><Component :group-id="41" :user-id="7" /></main>'});
app.use(createPinia());app.use(createI18n({legacy:false,locale,messages:{zh:{admin:zh,common:{newFeature:'新功能',loading:'加载中',saving:'保存中'}},en:{admin:en,common:{newFeature:'New',loading:'Loading',saving:'Saving'}}}}));app.mount('#app');
`
const {chromium}=await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT,'index.mjs')).href)
const browser=await chromium.launch({headless:true})
try{
 for(const mode of ['before','after']){
  const revision=mode==='before'?baseline:candidate
  const tree=join(process.env.RUNNER_TEMP,`protection-${mode}-${candidate}`)
  mkdirSync(tree)
  const archive=join(tree,'source.tar')
  execFileSync('git',['archive','--format=tar',`--output=${archive}`,revision]);execFileSync('tar',['-xf',archive,'-C',tree])
  const root=join(tree,'frontend')
  symlinkSync(resolve('frontend/node_modules'),join(root,'node_modules'),'dir')
  const require=createRequire(join(root,'package.json'))
  const {build,preview}=await import(pathToFileURL(join(root,'node_modules/vite/dist/node/index.js')).href)
  const vue=(await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
  const theme=(await import(pathToFileURL(join(root,'tailwind.config.js')).href)).default
  const html=join(root,'.ci-protection.html'),module=join(root,'.ci-protection.mjs'),outDir=join(tree,'rendered')
  writeFileSync(html,'<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="data:,"></head><body><div id="app"></div><script type="module" src="./.ci-protection.mjs"></script></body></html>')
  writeFileSync(module,entry)
  await build({root,configFile:false,resolve:{alias:{'@':join(root,'src')}},plugins:[vue()],css:{postcss:{plugins:[require('tailwindcss')({...theme,content:[html,module,join(root,'src/**/*.{vue,js,ts}')]}),require('autoprefixer')()]}},build:{target:'esnext',outDir,minify:false,rollupOptions:{input:html}}})
  const server=await preview({root,configFile:false,build:{outDir},preview:{host:'127.0.0.1',port:4199,strictPort:true}})
  try{
   for(const locale of ['zh','en']){
    const context=await browser.newContext({viewport:{width:1000,height:800}})
    await context.route('**/*',route=>{
     const url=new URL(route.request().url())
     if(url.origin==='http://127.0.0.1:4199'&&route.request().method()==='GET'&&!url.pathname.startsWith('/api/'))return route.continue()
     manifest.errors.push('Unexpected network: '+url.origin+url.pathname);return route.abort()
    })
    const page=await context.newPage()
    page.on('pageerror',err=>manifest.errors.push(err.message))
    const load=async()=>{
     await page.goto(`http://127.0.0.1:4199/.ci-protection.html?locale=${locale}`)
     await page.waitForFunction(()=>window.__protection?.reads>0)
     await page.getByTestId('anti-distillation-save').waitFor()
    }
    const capture=async scenario=>{
     await page.evaluate(()=>document.fonts.ready)
     const file=`${mode}-${locale}-${scenario}.png`
     await page.screenshot({path:join(output,file),fullPage:true})
     manifest.screenshots.push({file,revision,scenario,locale,mode})
    }
    await load();await capture('disabled')
    await page.getByTestId('anti-distillation-toggle').click()
    await page.getByTestId('anti-distillation-minutes').fill('9')
    await page.getByTestId('anti-distillation-save').click()
    await page.waitForFunction(()=>window.__protection.writes.length===1)
    await load()
    assert.equal(await page.getByTestId('anti-distillation-minutes').inputValue(),'9')
    await capture('saved-reloaded')
    if(mode==='after'){
     await page.getByTestId('new-feature-badge').click();await load()
     assert.equal(await page.getByTestId('new-feature-badge').count(),0)
     await page.setViewportSize({width:390,height:844});await page.evaluate(()=>document.documentElement.classList.add('dark'))
     await capture('mobile-dark-dismissed')
    }
    await context.close()
   }
  }finally{await new Promise(done=>server.httpServer.close(done))}
 }
 assert.deepEqual(manifest.errors,[])
}finally{
 writeFileSync(join(output,'manifest.json'),JSON.stringify(manifest,null,2))
 await browser.close()
}
