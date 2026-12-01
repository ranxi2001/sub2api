// Actual EditAccountModal, offline fixtures only. No backend or upstream calls.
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
import {createApp,h} from 'vue';import {createPinia} from 'pinia';import {createRouter,createWebHistory} from 'vue-router';import {createI18n} from 'vue-i18n';
import {apiClient} from '/src/api/client.ts';import {useAuthStore} from '/src/stores/auth.ts';import {defaultExcelBPSDefaults} from '/src/utils/excelBPSDefaults.ts';
import Edit from '/src/components/account/EditAccountModal.vue';import zh from '/src/i18n/locales/zh/index.ts';import '/src/style.css';
apiClient.defaults.adapter=async config=>{let data={};const url=config.url||'';
if(url.includes('auto-config'))data={excel_bps:defaultExcelBPSDefaults()};
else if(url.includes('profiles')||url.includes('groups')||url.includes('proxies'))data=[];
else if(url.includes('web-search'))data={enabled:false,providers:[]};
return {data:{code:0,message:'success',data},status:200,statusText:'OK',headers:{},config}};
const account={id:7,name:'演示 OpenAI OAuth 账号',platform:'openai',type:'oauth',credentials:{access_token:'synthetic-fixture'},extra:{},concurrency:10,load_factor:10,priority:1,rate_multiplier:1,cost_multiplier:1,group_rate_multiplier:1,status:'active',group_ids:[]};
const app=createApp({render:()=>h(Edit,{show:true,account,groups:[],proxies:[]})});app.use(createPinia());const auth=useAuthStore();auth.user={id:41,email:'admin@example.invalid',role:'admin',status:'active'};
app.use(createRouter({history:createWebHistory(),routes:[{path:'/',component:{render:()=>null}}]}));app.use(createI18n({legacy:false,locale:'zh',messages:{zh}})).mount('#app');</script></html>`
const componentPath = path.join(frontend, 'src/components/account/EditAccountModal.vue')
process.chdir(frontend)
const server = await createServer({ root: frontend, configFile: false, plugins: [{
  name: 'offline-rpm-preview', enforce: 'pre',
  load(id) { if (before && id === componentPath) return execFileSync('git', ['show', before + ':frontend/src/components/account/EditAccountModal.vue'], { cwd: root, encoding: 'utf8' }) },
  configureServer(vite) { vite.middlewares.use((req,res,next)=>{if(req.url==='/'){res.setHeader('Content-Type','text/html');void vite.transformIndexHtml('/',html).then(value=>res.end(value));return}next()}) }
}, (vueModule.default || vueModule)()], resolve:{alias:{'@':path.join(frontend,'src')}},
css:{postcss:{plugins:[requireFrontend('tailwindcss')({config:path.join(frontend,'tailwind.config.js')}),requireFrontend('autoprefixer')()]}},
server:{host:'127.0.0.1',port:4197,strictPort:true}, optimizeDeps:{noDiscovery:true,include:['vue','vue-i18n','pinia','vue-router','axios','@vueuse/core','qrcode','dompurify','driver.js','file-saver']} })
await server.listen()
const browser = await chromium.launch({headless:true, executablePath:process.env.CHROMIUM_EXECUTABLE || undefined})
const page = await browser.newPage({viewport:{width:1440,height:1050}})
const errors=[], blocked=[]
page.on('pageerror',err=>errors.push(err.message))
await page.route('**/*',route=>{const url=new URL(route.request().url());if(url.hostname!=='127.0.0.1'){blocked.push(url.hostname);return route.abort()}return route.continue()})
try {
  await page.goto('http://127.0.0.1:4197/',{waitUntil:'networkidle'})
  await page.locator('[data-testid="account-group-rate-multiplier"]').waitFor()
  const grid = page.locator('[data-testid="account-group-rate-multiplier"]').locator('../..')
  await grid.scrollIntoViewIfNeeded()
  if (!before && await page.locator('[data-testid="account-rpm-limit"]').inputValue() !== '200') throw Error('Missing default 200')
  await page.screenshot({path:path.join(output,before?'before.png':'after.png')})
  if(!before){
    await page.locator('[data-testid="account-rpm-limit"]').fill('0')
    await page.screenshot({path:path.join(output,'disabled.png')})
  }
  if(errors.length||blocked.length)throw Error(JSON.stringify({errors,blocked}))
  await fs.writeFile(path.join(output,before?'before.json':'after.json'),JSON.stringify({head:before||execFileSync('git',['rev-parse','HEAD'],{cwd:root,encoding:'utf8'}).trim(),scope:'Actual complete EditAccountModal; offline synthetic account and API responses. Screenshot only; no server save or production verification.',errors,blocked},null,2))
} catch(error){await fs.writeFile(path.join(output,'error.txt'),String(error)+'\n'+JSON.stringify({errors,blocked})+'\n'+await page.locator('body').innerText());throw error}
finally {await browser.close();await server.close()}
