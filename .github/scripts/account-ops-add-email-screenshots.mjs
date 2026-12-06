import { execFileSync } from 'node:child_process'
import { mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { resolve, join } from 'node:path'
import { pathToFileURL } from 'node:url'
const root = resolve('frontend'), out = join(process.env.EVIDENCE_DIR, 'add-email')
const { createServer } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')))
const { default: vue } = await import(pathToFileURL(join(root, 'node_modules/@vitejs/plugin-vue/dist/index.mjs')))
const { chromium } = await import(pathToFileURL(process.env.SUB2API_PLAYWRIGHT_MODULE))
// Keep the actual disabled-entry implementation as the regression baseline.
const baseline = process.env.EVIDENCE_EMAIL_BASE_SHA || '6dc962e5f6d0f11521e981c435acd0613c3b1d82'
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
const component = join(root, 'src/components/admin/operations/AccountOpsAddChannelDialog.vue')
const oldComponent = execFileSync('git', ['show', `${baseline}:frontend/src/components/admin/operations/AccountOpsAddChannelDialog.vue`], { encoding: 'utf8' })
const entry = join(root, '.add-email-preview.js'), origin = 'http://127.0.0.1:4316'
async function settleDialog(page, selector) {
 await page.waitForFunction(selector => {
  const element = document.querySelector(selector), overlay = element?.closest('.modal-overlay')
  const overlays = document.querySelectorAll('.modal-overlay')
  if (!overlay || overlays.length !== 1 || /modal-(enter|leave)/.test(overlay.className)) return false
  const panel = overlay.querySelector('.modal-content'), bounds = panel?.getBoundingClientRect()
  return panel && getComputedStyle(overlay).opacity === '1' && getComputedStyle(panel).opacity === '1'
   && bounds.width > 0 && bounds.height > 0 && bounds.top >= 0 && bounds.bottom <= innerHeight
 }, selector)
}
let before = false, server, browser
mkdirSync(out, { recursive: true })
try {
 writeFileSync(entry, `
import {createApp,h,ref} from 'vue';import {createPinia} from 'pinia';
import {i18n,loadLocaleMessages} from '/src/i18n/index.ts';import {apiClient} from '/src/api/client.ts';
import Add from '/src/components/admin/operations/AccountOpsAddChannelDialog.vue';
import Email from '/src/components/admin/operations/AccountOpsEmailDialog.vue';import '/src/style.css';
const language=new URLSearchParams(location.search).get('lang')||'zh';await loadLocaleMessages(language);i18n.global.locale.value=language;
const choose=ref(true),email=ref(false),config=ref({enabled:true,recipient:'ops@example.test',email_name:'示例值班团队',balance_low:true,weekly_quota:true,cooldown_minutes:60});
apiClient.defaults.adapter=async c=>{const body=JSON.parse(c.data);return {config:c,status:200,statusText:'OK',headers:{},data:{code:0,data:{...config.value,...body}}}};
createApp({setup(){return()=>h('main',{class:'p-6'},[
h('p',{},'实际组件 · 虚构邮箱 · Mock API'),h('p',{'data-testid':'recipients'},config.value.recipient),
h(Add,{show:choose.value,emailConfigured:true,emailCount:1,webhookCount:5,encryptionConfigured:false,onClose:()=>choose.value=false,onSelect:provider=>{if(provider==='email'){choose.value=false;email.value=true}}}),
h(Email,{show:email.value,addRecipients:true,config:config.value,smtpConfigured:true,userId:42,onClose:()=>email.value=false,onSaved:value=>config.value=value})
])}}).use(createPinia()).use(i18n).mount('#app');`)
 process.chdir(root)
 server = await createServer({root,configFile:false,server:{host:'127.0.0.1',port:4316,strictPort:true},resolve:{alias:{'@':join(root,'src')}},plugins:[{name:'add-email-baseline',enforce:'pre',load(id){if(before&&id===component)return oldComponent},configureServer(vite){vite.middlewares.use((req,res,next)=>{if(req.url?.split('?')[0]!=='/preview')return next();res.setHeader('Content-Type','text/html');res.end('<!doctype html><html><meta charset="utf-8"><div id="app"></div><script type="module" src="/.add-email-preview.js"></script></html>')})}},vue()]})
 await server.listen();browser=await chromium.launch({headless:true})
 for(const language of ['zh','en'])for(const phase of ['before','after']){
  before=phase==='before';server.moduleGraph.invalidateAll()
  const context=await browser.newContext({viewport:{width:1280,height:960}})
  await context.route('**/*',route=>route.request().url().startsWith(origin)?route.continue():route.abort())
  const page=await context.newPage(),errors=[];page.on('pageerror',e=>errors.push(e.message))
  await page.goto(`${origin}/preview?lang=${language}`,{waitUntil:'networkidle'})
  await page.getByTestId('add-channel-email').waitFor()
  if(await page.getByTestId('add-channel-email').isDisabled()!==before)throw new Error('Email addition availability differs')
  await settleDialog(page, '[data-testid="add-channel-email"]')
  await page.screenshot({path:join(out,`${phase}-${language}-entry.png`),fullPage:true,animations:'disabled'})
  if(!before){
   await page.getByTestId('add-channel-email').click();await page.locator('#account-ops-email').fill('oncall@example.test')
   await settleDialog(page, '#account-ops-email')
   await page.screenshot({path:join(out,`after-${language}-append.png`),fullPage:true,animations:'disabled'})
   await page.locator('button[form="account-ops-email-form"]').click()
   await page.waitForFunction(()=>document.querySelector('[data-testid="recipients"]')?.textContent==='ops@example.test\noncall@example.test')
  }
  if(errors.length)throw new Error(errors.join('\n'))
  await context.close()
 }
 writeFileSync(join(out,'source.json'),JSON.stringify({head,baseline,scope:'Actual AddChannel and Email components with mocked settings API; no production or email delivery'},null,2))
}finally{await browser?.close();await server?.close();rmSync(entry,{force:true})}
