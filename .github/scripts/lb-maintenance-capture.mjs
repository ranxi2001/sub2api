// Hosted CI. Render the source page with its actual locales and CSS, isolated from any site.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, realpathSync, symlinkSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

assert.equal(process.env.GITHUB_ACTIONS, 'true')
const [mode, out, expected] = process.argv.slice(2)
assert.ok(['before', 'after'].includes(mode))
const frontend = process.cwd()
assert.equal(execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(), expected)
const fixture = join(out,'fixture-'+mode)
mkdirSync(fixture,{recursive:true})
symlinkSync(join(frontend,'src'),join(fixture,'src'),'dir')
symlinkSync(join(frontend,'node_modules'),join(fixture,'node_modules'),'dir')
writeFileSync(join(fixture,'index.html'), '<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="app"></div><script type="module" src="/entry.js"></script></html>')
writeFileSync(join(fixture,'Shell.vue'), '<template><main class="mx-auto max-w-5xl p-6"><slot /></main></template>')
writeFileSync(join(fixture,'Navigation.vue'), '<template><span /></template>')
writeFileSync(join(fixture,'entry.js'), `
import {createApp} from 'vue'
import {createPinia} from 'pinia'
import Page from './src/views/admin/LoadBalancerView.vue'
import {i18n,loadLocaleMessages} from './src/i18n'
import {useAuthStore} from './src/stores/auth'
import {apiClient} from './src/api/client'
import './src/style.css'
await loadLocaleMessages('zh')
i18n.global.locale.value='zh'
const pinia=createPinia()
const app=createApp(Page).use(pinia).use(i18n)
useAuthStore(pinia).user={id:9,role:'admin'}
const nodes=['主节点','备用网关'].map((name,i)=>({name,id:['primary','gateway'][i],role:i?'gateway':'full',stale:false,
 telemetry:{health:true,ready:true,maintenance:false,traffic_control:true,version:'3.0.0',worker_version:'3.0.0',bundled_worker:true}}))
const state={site_id:'demo',configured:true,routing_enabled:false,worker_management:true,controller_version:'3.0.0',nodes,tasks:[]}
if (location.search === '?migration') Object.assign(state, {
 routing_enabled:true, drain_timeout_seconds:300, migration_write_enabled:true, supports_inline_migration_preview:true,
 tasks:[{id:'preview',kind:'schema_preview',state:'complete',version:'3.0.1',node_ids:['primary','gateway'],schema_plan:{pending:['demo.sql']},steps:[],created_at:1797060000,updated_at:1797060000}]
})
apiClient.defaults.adapter=async config=>{
 const url=String(config.url||'')
 let data
 if(url.endsWith('/releases')) data=[{version:'3.0.1',published_at:''}]
 else if(url.endsWith('/tasks')) {
  const input=typeof config.data==='string'?JSON.parse(config.data):config.data
  if(input.kind==='check_ingress')state.routing_enabled=true
  data={...input,state:'complete',created_at:1797060000,updated_at:1797060000,steps:[],cancel_requested:false}
  state.tasks.unshift(data)
 } else data=state
 return {data:{code:0,data},status:200,statusText:'OK',headers:{},config}
}
app.mount('#app')
`)
const require=createRequire(join(frontend,'package.json'))
const {createServer}=await import(pathToFileURL(join(dirname(require.resolve('vite/package.json')),'dist/node/index.js')).href)
const vue=(await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
const tw=(await import(pathToFileURL(join(frontend,'tailwind.config.js')).href)).default
const {chromium}=createRequire(resolve(process.env.PLAYWRIGHT_ROOT,'package.json'))('playwright')
const server=await createServer({configFile:false,root:fixture,plugins:[vue()],publicDir:false,
 define:{__INTLIFY_JIT_COMPILATION__:true},
 resolve:{dedupe:['vue','pinia'],alias:[{find:'vue-i18n',replacement:'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js'},{find:'@/components/layout/AppLayout.vue',replacement:join(fixture,'Shell.vue')},{find:'@/components/admin/operations/SmartOpsNav.vue',replacement:join(fixture,'Navigation.vue')},{find:'@',replacement:join(frontend,'src')}]},
 css:{postcss:{plugins:[require('tailwindcss')({...tw,content:[join(frontend,'src/**/*.{vue,ts}'),join(fixture,'*.vue')]}),require('autoprefixer')()]}},
 server:{host:'127.0.0.1',port:0,fs:{allow:[fixture,frontend,dirname(require.resolve('vue/package.json')),process.env.GITHUB_WORKSPACE,realpathSync(join(frontend,'node_modules'))]}}})
let browser
try {
 await server.listen()
 browser=await chromium.launch({headless:true})
 const page=await browser.newPage({viewport:{width:1152,height:940},locale:'zh-CN'})
 await page.goto('http://127.0.0.1:'+server.httpServer.address().port)
 await page.locator('#lb-tab-upgrades').click()
 await page.locator('#lb-panel-upgrades').waitFor()
 await page.screenshot({path:join(out,mode+'.png'),fullPage:true})
 if(mode==='after') {
  await page.getByRole('button',{name:'检查并启用自动切流',exact:true}).click()
  await page.getByRole('button',{name:'确认执行',exact:true}).click()
  await page.locator('#lb-panel-tasks').waitFor()
  await page.locator('#lb-tab-upgrades').click()
  const start=page.getByRole('button',{name:'开始滚动升级',exact:true})
  await start.waitFor()
  assert.ok(await start.isEnabled())
  await page.screenshot({path:join(out,'ready.png'),fullPage:true})
 }
 await page.goto('http://127.0.0.1:'+server.httpServer.address().port+'/?migration')
 await page.locator('#lb-tab-upgrades').click()
 await page.getByRole('button',{name:'开始滚动升级',exact:true}).click()
 await page.getByRole('button',{name:'确认执行',exact:true}).waitFor()
 await page.screenshot({path:join(out,'migration-'+mode+'.png'),fullPage:true})
 writeFileSync(join(out,mode+'-sha.txt'),expected+'\n')
} finally {
 await browser?.close()
 await server.close()
}
