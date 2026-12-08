// Real AutoConfigView, mocked management responses, no production traffic.
import { createRequire } from 'node:module'
import { execFileSync } from 'node:child_process'
import { mkdir, writeFile, unlink } from 'node:fs/promises'
import path from 'node:path'
import { pathToFileURL } from 'node:url'
const repo = process.cwd(), root = path.join(repo, 'frontend'), output = process.env.EVIDENCE_DIR
const req = createRequire(path.join(root, 'package.json'))
const { createServer } = req('vite'), vue = req('@vitejs/plugin-vue')
const { chromium } = await import(pathToFileURL(process.env.SUB2API_PLAYWRIGHT_MODULE).href)
const baseline = 'c41cd77a2baff98cf0cf4a4037e55e8e6e756266'
const entry = path.join(root, '.oauth-pool-preview.js')
let before = false, server, browser
await mkdir(output, { recursive: true })
try {
 await writeFile(entry, `
import {h} from 'vue';import { mount } from '@vue/test-utils';import {createPinia} from 'pinia';
import {i18n,loadLocaleMessages} from '/src/i18n/index.ts';import {useAuthStore} from '/src/stores/auth.ts';
import {apiClient} from '/src/api/client.ts';import View from '/src/views/admin/AutoConfigView.vue';import '/src/style.css';
import { defaultOAuthPoolPolicy } from '/src/utils/oauthPoolPolicy.ts';
const lang=new URL(location.href).searchParams.get('lang')||'zh';await loadLocaleMessages(lang);i18n.global.locale.value=lang;
const pinia=createPinia();useAuthStore(pinia).user={id:99999,role:'admin',username:'Demo operator'};
const before=new URL(location.href).searchParams.get('before')==='1';
const groups=[{id:1,name:'Demo OpenAI',platform:'openai',status:'active'}];
const config={enabled:false,platform:'openai',priority:50,load_factor:1,concurrency:3,base_rpm:200,cost_multiplier:.07,group_ids:[],upgrade_enabled:false,upgrade_group_ids:[],successes_per_step:20,upgrade_step:1,max_concurrency:100,cooldown_seconds:60,revision:'preview',openai_apikey_fallback:{enabled:true,account_ids:[101],metric:'sla',threshold:95,window_minutes:5,...(before?{}:{pool_policy:{...defaultOAuthPoolPolicy(),trigger_seconds:30,recovery_action:'pause'}})},openai_apikey_fallback_status:{pool:before?undefined:{phase:'waiting_trigger',observation:{at:'2026-12-07T08:00:00Z',quota_samples:18,total:20,available:0,exhausted:18,unknown:2,mean_remaining:0,median_remaining:0},history:[{at:'2026-12-07T08:00:00Z',account_id:101,action:'open',result:'changed'}]}}};
apiClient.defaults.adapter=async r=>{let data;if(r.url.includes('auto-config'))data=config;else if(r.url.includes('groups'))data=r.url.endsWith('/all')?groups:{items:groups,page:1,pages:1,total:1,page_size:100};else if(r.url==='/admin/accounts')data={items:[{id:101,name:'Demo channel A',platform:'openai',type:'apikey',status:'active',schedulable:false,group_ids:[1]}],page:1,pages:1,page_size:100,total:1};else if(r.url.includes('proxies'))data=[];else data=[];return {config:r,status:200,statusText:'OK',headers:{},data:{code:0,data}}};
mount(View,{attachTo:'#app',global:{plugins:[pinia,i18n],stubs:{AppLayout:{setup(_,context){return ()=>h('main',{style:'padding:24px'},context.slots.default?.())}},SmartOpsNav:true,AutoConfigHistory:true}}});
`, { flag: 'wx' })
 process.chdir(root)
 server=await createServer({root,configFile:false,envFile:false,resolve:{alias:{'@':path.join(root,'src')}},plugins:[{name:'pool-preview',enforce:'pre',transformIndexHtml(){return '<!doctype html><html><body><div id="app"></div><script type="module" src="/.oauth-pool-preview.js"></script></body></html>'},load(id){const relative=path.relative(root,id);if(before&&['src/views/admin/AutoConfigView.vue','src/components/admin/operations/OpenAIAPIKeyFallbackCard.vue','src/components/admin/operations/OAuthAPIKeyDispositionCard.vue'].includes(relative))return execFileSync('git',['show',baseline+':frontend/'+relative],{cwd:repo,encoding:'utf8'})}},vue.default()],server:{host:'127.0.0.1',port:4198,strictPort:true},optimizeDeps:{include:['vue','pinia','vue-i18n','axios','@vue/test-utils']}})
 server.middlewares.use((request,response,next)=>{if(request.url?.startsWith('/?')){response.setHeader('Content-Type','text/html');response.end('<div id="app"></div><script type="module" src="/.oauth-pool-preview.js"></script>')}else next()})
 await server.listen();browser=await chromium.launch({headless:true})
 const errors=[]
 for(const mode of ['before','after','mobile','dark']){
  before=mode==='before';server.moduleGraph.invalidateAll()
  const page=await browser.newPage({viewport:{width:mode==='mobile'?430:1600,height:1000}})
  page.on('requestfailed',r=>console.error('REQUEST FAILED',r.url(),r.failure()?.errorText))
  page.on('response',r=>{if(r.status()>=400)console.error('HTTP',r.status(),r.url())})
  page.on('pageerror',error=>{errors.push(error.message);console.error('PAGE',error.message)})
  page.on('console',message=>{if(message.type()==='error')console.error('CONSOLE',message.text())})
  await page.route('**/*',route=>new URL(route.request().url()).origin==='http://127.0.0.1:4198'?route.continue():route.abort())
  await page.goto('http://127.0.0.1:4198/?lang=zh&before='+(before?'1':'0'))
  try { await page.locator('[data-testid="apikey-fallback"]').waitFor({timeout:20000}) } catch(error) {console.error((await page.content()).slice(-7000));console.error(await page.locator('body').innerText());throw error}
  if(mode==='dark')await page.locator('html').evaluate(el=>el.classList.add('dark'))
  const target=page.locator(before?'[data-testid="oauth-handling-panels"]':'[data-testid="oauth-channel-scheduling"]')
  await target.screenshot({path:path.join(output,mode+'.png')})
  if(!before){await page.locator('[data-testid="pool-settings-toggle"]').click();await target.screenshot({path:path.join(output,mode+'-options.png')});await page.locator('[data-testid="pool-recovery"]').selectOption('keep');await page.locator('[data-testid="pool-mode"]').selectOption('true');await target.screenshot({path:path.join(output,mode+'-observe.png')})}
  await page.close()
 }
 await writeFile(path.join(output,'evidence.json'),JSON.stringify({baseline,head:execFileSync('git',['rev-parse','HEAD'],{cwd:repo,encoding:'utf8'}).trim(),scope:'Real AutoConfigView, mocked management data, shell layout stub, no backend or production validation',errors},null,2))
 if(errors.length)throw Error(errors.join('\n'))
}finally{await browser?.close();await server?.close();await unlink(entry)}
