// CI only: actual component and stylesheet with synthetic quotations.
import { createRequire } from 'node:module'
import path from 'node:path'
import fs from 'node:fs/promises'
import assert from 'node:assert/strict'
const frontend = path.join(process.cwd(), 'frontend')
const requireFrontend = createRequire(path.join(frontend, 'package.json'))
const { createServer } = requireFrontend('vite')
const vueModule = requireFrontend('@vitejs/plugin-vue')
const vue = vueModule.default || vueModule
const requireBrowser = createRequire(path.join(process.env.PLAYWRIGHT_ROOT, 'package.json'))
const { chromium } = requireBrowser('playwright')
const tailwind = requireFrontend('tailwindcss'), autoprefixer = requireFrontend('autoprefixer')
const output = process.env.SCREENSHOT_DIR
await fs.mkdir(output, { recursive: true })
const html = [
 '<!doctype html><meta charset="utf-8"><div id="app"></div><script type="module">',
 "import {createApp,h,ref} from 'vue'; import {createI18n} from 'vue-i18n'; import {createPinia} from 'pinia';",
 "import View from '/src/components/payment/CryptoRateSettings.vue'; import settings from '/src/i18n/locales/zh/admin/settings.ts'; import '/src/style.css';",
 "const policies=ref([{crypto:'USDT',fiat:'CNY',source:'binance_c2c',trade_type:'SELL',adjustment:'-0.05',fixed_rate:'',base_rate:'6.65',effective_rate:'6.6',quoted_at:'2026-12-02T07:00:00Z'}]);",
 "createApp({setup:()=>()=>h('main',{class:'mx-auto max-w-3xl space-y-4 p-6'},[h('h1',{class:'text-xl font-semibold'},'加密货币充值汇率 — 组件预览'),h('p',{class:'text-sm text-gray-500'},'系统设置 → 支付设置 → 内置收款管理。虚构报价，未连接真实收款。'),h(View,{policies:policies.value,busy:false,userId:41,onSave:p=>{policies.value=[{...p,base_rate:p.source==='manual'?p.fixed_rate:'6.65',effective_rate:p.source==='manual'?p.fixed_rate:'6.6',quoted_at:p.source==='manual'?'':'2026-12-02T07:00:00Z'}]}})])}).use(createPinia()).use(createI18n({legacy:false,locale:'zh',messages:{zh:{admin:settings,common:{save:'保存',newFeature:'新功能',dismissNewFeature:'关闭新功能提示'}}}})).mount('#app');",
 '</script>'
].join('\n')
process.chdir(frontend)
const server = await createServer({root:frontend,configFile:false,plugins:[vue(),{name:'crypto-rate-offline',configureServer(vite){vite.middlewares.use((req,res,next)=>{if(req.url==='/'){res.setHeader('Content-Type','text/html');void vite.transformIndexHtml('/',html).then(value=>res.end(value));return}next()})}}],resolve:{alias:{'@':path.join(frontend,'src')}},css:{postcss:{plugins:[tailwind({config:path.join(frontend,'tailwind.config.js')}),autoprefixer()]}},server:{host:'127.0.0.1',port:4179,strictPort:true},optimizeDeps:{include:['vue','vue-i18n','pinia']}})
await server.listen()
const browser=await chromium.launch({headless:true})
try {
 const page=await browser.newPage({viewport:{width:1100,height:1100}}),errors=[]
 page.on('pageerror',error=>errors.push(error.message))
 await page.goto('http://127.0.0.1:4179/',{waitUntil:'networkidle'})
 await page.locator('#crypto-rate-source').waitFor()
 assert.equal(await page.locator('#crypto-rate-source').inputValue(),'binance_c2c')
 assert.match(await page.locator('body').innerText(), /币安 C2C/)
 assert.ok(!(await page.locator('body').innerText()).includes('admin.settings.payment.'))
 assert.match(await page.getByTestId('saved-rate').innerText(),/6\.65/)
 assert.match(await page.getByTestId('saved-rate').innerText(),/6\.6/)
 await page.screenshot({path:path.join(output,'binance-c2c-adjustment.png'),fullPage:true})
 await page.locator('#crypto-rate-source').selectOption('manual')
 await page.locator('#crypto-rate-fixed').fill('6.62')
 await page.locator('button[type=submit]').click()
 assert.match(await page.getByTestId('saved-rate').innerText(),/6\.62/)
 assert.equal(await page.locator('#crypto-rate-adjustment').count(),0)
 await page.screenshot({path:path.join(output,'manual-rate-lock.png'),fullPage:true})
 await page.setViewportSize({width:420,height:1000})
 await page.evaluate(()=>document.documentElement.classList.add('dark'))
 await page.screenshot({path:path.join(output,'manual-rate-lock-mobile-dark.png'),fullPage:true})
 assert.deepEqual(errors,[])
 await fs.writeFile(path.join(output,'verification.json'),JSON.stringify({commit:process.env.CANDIDATE_SHA,component:'CryptoRateSettings.vue',synthetic:true,liveApiCalls:0,errors},null,2))
}finally{await browser.close();await server.close()}
