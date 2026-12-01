// Actual AutoConfigView, synthetic API responses, local rendering only.
import { createRequire } from 'node:module'
import { execFileSync } from 'node:child_process'
import path from 'node:path'
import fs from 'node:fs/promises'
const root = process.cwd(), frontend = path.join(root, 'frontend')
const requireFrontend = createRequire(path.join(frontend, 'package.json'))
const { createServer } = requireFrontend('vite')
const vueModule = requireFrontend('@vitejs/plugin-vue')
const { chromium } = createRequire(path.join(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright')
const output = process.env.SCREENSHOT_DIR
await fs.mkdir(output, { recursive: true })
const before = process.env.SCREENSHOT_BEFORE
const html = `<!doctype html><html lang="zh"><meta charset="utf-8"><div id="app"></div><script type="module">
import {createApp} from 'vue';import {createPinia} from 'pinia';import {createRouter,createWebHistory} from 'vue-router';import {createI18n} from 'vue-i18n';
import {apiClient} from '/src/api/client.ts';import {useAuthStore} from '/src/stores/auth.ts';import View from '/src/views/admin/AutoConfigView.vue';import zh from '/src/i18n/locales/zh/index.ts';import '/src/style.css';
let config={enabled:false,platform:'openai',priority:50,load_factor:1,concurrency:3,cost_multiplier:.07,group_ids:[],upgrade_enabled:false,upgrade_group_ids:[],successes_per_step:20,upgrade_step:1,max_concurrency:100,cooldown_seconds:60,revision:''};
const groups=[{id:5,name:'虚构 OpenAI 组',platform:'openai',status:'active'}];
apiClient.defaults.adapter=async request=>{const url=request.url.split('?')[0];let data;
if(url==='/admin/account-ops/auto-config'){if(request.method==='put')config=JSON.parse(request.data);data=structuredClone(config)}
else if(url==='/admin/account-ops/auto-config/events')data={items:[],has_more:false};
else if(url==='/admin/groups/all')data=groups;
else if(url==='/admin/groups')data={items:groups,total:1,page:1,page_size:100,pages:1};
else if(url==='/admin/account-quality-plans')data=[];
else if(url==='/admin/accounts')data={items:[],total:0,page:1,page_size:100,pages:0};
else throw Error('Unexpected fixture endpoint: '+url);
return {data:{code:0,message:'success',data},status:200,statusText:'OK',headers:{},config:request}};
const app=createApp(View);app.use(createPinia());useAuthStore().user={id:41,email:'admin@example.invalid',role:'admin',status:'active'};
app.use(createRouter({history:createWebHistory(),routes:[{path:'/',component:{render:()=>null}}]}));app.use(createI18n({legacy:false,locale:'zh',messages:{zh}})).mount('#app');</script></html>`
const sourcePath = path.join(frontend, 'src/views/admin/AutoConfigView.vue')
process.chdir(frontend)
const server = await createServer({root:frontend,configFile:false,plugins:[{
 name:'offline-rpm-preview',enforce:'pre',
 load(id){if(before&&id===sourcePath)return execFileSync('git',['show',before+':frontend/src/views/admin/AutoConfigView.vue'],{cwd:root,encoding:'utf8'})},
 configureServer(vite){vite.middlewares.use((req,res,next)=>{if(req.url==='/'){res.setHeader('Content-Type','text/html');void vite.transformIndexHtml('/',html).then(value=>res.end(value));return}next()})}
},(vueModule.default||vueModule)()],resolve:{alias:[{find:'@/components/layout/AppLayout.vue',replacement:path.join(frontend,'.rpm-preview-layout.mjs')},{find:'@',replacement:path.join(frontend,'src')}]},css:{postcss:{plugins:[requireFrontend('tailwindcss')({config:path.join(frontend,'tailwind.config.js')}),requireFrontend('autoprefixer')()]}},server:{host:'127.0.0.1',port:4199,strictPort:true},optimizeDeps:{noDiscovery:true,include:['vue','vue-i18n','pinia','vue-router','axios','@vueuse/core','qrcode','dompurify','driver.js','file-saver']}})
const shell=path.join(frontend,'.rpm-preview-layout.mjs')
await fs.writeFile(shell,"import {h} from 'vue';export default {setup(_,ctx){return()=>h('main',{class:'p-6'},ctx.slots.default?.())}}",{flag:'wx'})
let browser
const errors=[],blocked=[]
try {
 await server.listen()
 browser=await chromium.launch({headless:true,executablePath:process.env.CHROMIUM_EXECUTABLE||undefined})
 const page=await browser.newPage({viewport:{width:1440,height:1050}})
 page.on('pageerror',err=>errors.push(err.message))
 await page.route('**/*',route=>{if(new URL(route.request().url()).hostname!=='127.0.0.1'){blocked.push(route.request().url());return route.abort()}return route.continue()})
 await page.goto('http://127.0.0.1:4199/',{waitUntil:'networkidle'})
 const section=page.locator('[data-testid="initial-enabled"]').locator('xpath=ancestor::section[1]')
 await section.waitFor();await section.evaluate(element=>element.scrollIntoView({block:'start',behavior:'instant'}))
 if(!before&&await page.getByTestId('base_rpm').inputValue()!=='200')throw Error('Missing default RPM 200')
 await page.screenshot({path:path.join(output,before?'auto-before.png':'auto-after.png')})
 if(errors.length||blocked.length)throw Error(JSON.stringify({errors,blocked}))
 await fs.writeFile(path.join(output,before?'auto-before.json':'auto-after.json'),JSON.stringify({head:before||execFileSync('git',['rev-parse','HEAD'],{cwd:root,encoding:'utf8'}).trim(),scope:'Actual AutoConfigView, synthetic configuration and local API adapter. No production, backend persistence or upstream verification.',errors,blocked},null,2))
} finally {if(browser)await browser.close();await server.close();await fs.rm(shell,{force:true})}
