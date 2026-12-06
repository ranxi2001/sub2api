// Actual Vue component with synthetic API fixtures; no production or build.
import {createHash} from 'node:crypto'
import {createRequire} from 'node:module'
import {pathToFileURL} from 'node:url'
import {join,resolve} from 'node:path'
import {realpathSync,mkdtempSync,readFileSync,writeFileSync,mkdirSync,existsSync,symlinkSync,unlinkSync,rmSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {execFileSync} from 'node:child_process'
const [repo,deps,playwright,output]=process.argv.slice(2)
if(!output)throw Error('Usage: node screenshot-model-sync.mjs REPO FRONTEND_DEPS PLAYWRIGHT_MODULE OUTPUT')
const root=realpathSync(resolve(repo,'frontend')),out=resolve(output),req=createRequire(join(deps,'package.json'))
const {createServer}=await import(pathToFileURL(join(deps,'node_modules/vite/dist/node/index.js')).href)
const vue=(await import(pathToFileURL(req.resolve('@vitejs/plugin-vue')).href)).default
const {chromium}=await import(pathToFileURL(playwright).href)
const entry=join(root,'model-sync-preview.js'),cache=mkdtempSync(join(tmpdir(),'model-sync-vite-'))
const source=execFileSync('git',['rev-parse','HEAD'],{cwd:repo,encoding:'utf8'}).trim();
const dirty=execFileSync('git',['status','--porcelain','--untracked-files=no'],{cwd:repo,encoding:'utf8'}).trim()!=='';
const originalCwd=process.cwd();process.chdir(root)
let server,browser,linked=false
mkdirSync(out,{recursive:true})
try{
if(!existsSync(join(root,'node_modules'))){symlinkSync(join(deps,'node_modules'),join(root,'node_modules'));linked=true}
writeFileSync(entry,`
import {createApp,h,ref} from 'vue';import {createPinia} from 'pinia';import {i18n,loadLocaleMessages} from '/src/i18n';
import Modal from '/src/components/account/EditAccountModal.vue';import {useAuthStore} from '/src/stores/auth';import '/src/style.css';
await loadLocaleMessages('zh');i18n.global.locale.value='zh';
const account={id:41,name:'示例模型供应商',platform:'openai',type:'apikey',status:'active',schedulable:true,concurrency:1000,priority:1,rate_multiplier:1,extra:{model_whitelist_auto_sync:{enabled:false}},credentials:{base_url:'https://provider.example/v1',model_mapping:{'gpt-6-astra':'gpt-6-astra'}},group_ids:[],groups:[]};
const pinia=createPinia();const auth=useAuthStore(pinia);auth.user={id:41,role:'admin',username:'fixture-admin'};
createApp({render:()=>h(Modal,{account,show:true,groups:[],proxies:[]})}).use(pinia).use(i18n).mount('#app');
`)
server=await createServer({root,configFile:false,cacheDir:cache,plugins:[vue(),{name:'fixture',configureServer(s){s.middlewares.use((r,res,next)=>{if(r.url==='/'){res.setHeader('Content-Type','text/html');res.end('<html lang="zh"><meta charset="utf-8"><div id="app"></div><script type="module" src="/model-sync-preview.js"></script></html>')}else next()})}}],resolve:{alias:{'@':join(root,'src'),'vue-i18n':'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js'}},define:{__INTLIFY_JIT_COMPILATION__:true},server:{host:'127.0.0.1',port:4214,strictPort:true,fs:{allow:[root,deps]}},optimizeDeps:{entries:[],include:['vue','vue-i18n','pinia']}})
await server.listen();browser=await chromium.launch({headless:true});const page=await browser.newPage({viewport:{width:1280,height:900},locale:'zh-CN',timezoneId:'Asia/Shanghai'})
const errors=[],unexpected=[];page.on('pageerror',e=>errors.push(e.message))
await page.route('**/*',route=>{const u=new URL(route.request().url());if(u.origin!=='http://127.0.0.1:4214')return route.abort();if(u.pathname.startsWith('/api/')){let data=[];if(u.pathname.endsWith('/accounts/41/cost-guard'))data={config:{enabled:false,auto_resume:true,max_rate_multiplier:0,max_age_seconds:900,hysteresis_percent:5},revision:'2026-12-06T12:00:00Z',evaluation:{status:'disabled',reason:'disabled',source:'sub2api.effective_rate_multiplier',held:false,checked_at:'2026-12-06T12:00:00Z'}};else if(u.pathname.endsWith('/accounts/management-capabilities'))data={web_search_enabled:false,account_quota_notify_enabled:false,concurrency_upgrade_enabled:false};else if(u.pathname.endsWith('/accounts/openai-request-timezones'))data={default:'UTC',timezones:['UTC','Asia/Shanghai']};else if(u.pathname.endsWith('/tls-fingerprint-profiles'))data=[];else if(u.pathname.includes('auto-config'))data={};else if(u.pathname.includes('settings'))data={};else if(u.pathname.includes('platform'))data=[];else if(!u.pathname.includes('/groups')&&!u.pathname.includes('/proxies')&&!u.pathname.includes('/models'))unexpected.push(u.pathname);return route.fulfill({status:200,contentType:'application/json',body:JSON.stringify({code:0,data})})}return route.continue()})
await page.goto('http://127.0.0.1:4214');const setting=page.getByTestId('model-auto-sync-setting');await setting.waitFor({timeout:30000}).catch(async e=>{console.log('errors',errors,'body',await page.locator('body').innerText());throw e});await setting.scrollIntoViewIfNeeded();await page.screenshot({path:join(out,'disabled.png')});
await page.getByTestId('model-auto-sync-toggle').click();await page.waitForTimeout(250);if(await page.getByTestId('model-auto-sync-toggle').getAttribute('aria-checked')!=='true')throw Error('toggle did not enable');await page.screenshot({path:join(out,'enabled.png')});
await page.getByTestId('model-auto-sync-setting').getByRole('button',{name:/新功能/}).click();await page.reload();await setting.waitFor();await setting.scrollIntoViewIfNeeded();if(await setting.getByRole('button',{name:/新功能/}).count())throw Error('notice dismissal did not persist');await page.screenshot({path:join(out,'dismissed.png')});
if(errors.length||unexpected.length)throw Error([...errors,...unexpected].join('\n'))
writeFileSync(join(out,'manifest.json'),JSON.stringify({source,environment:process.env.GITHUB_ACTIONS==='true'?'github-actions':'local-authorized',harness_sha256:createHash('sha256').update(readFileSync(new URL(import.meta.url))).digest('hex'),screenshots:Object.fromEntries(['disabled.png','enabled.png','dismissed.png'].map(name=>[name,createHash('sha256').update(readFileSync(join(out,name))).digest('hex')])),source_files:Object.fromEntries(['src/components/account/EditAccountModal.vue','src/components/account/ModelWhitelistSelector.vue','src/components/account/UpstreamCostGuardCard.vue','src/constants/newFeatureNotices.ts','src/style.css'].map(p=>[p,createHash('sha256').update(readFileSync(join(root,p))).digest('hex')])),mode:'actual components with synthetic data, not full-page or production acceptance',components:['EditAccountModal'],dirty,errors,unexpected},null,2)+'\n')
console.log(out)
}finally{await browser?.close();await server?.close();if(existsSync(entry))unlinkSync(entry);if(linked)unlinkSync(join(root,'node_modules'));rmSync(cache,{recursive:true,force:true});process.chdir(originalCwd)}
