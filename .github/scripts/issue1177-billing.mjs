// CI/local opt-in evidence: actual BillingView, UserOrdersView, RedeemView, shared tables/dialogs/CSS.
// The shell and authenticated APIs use synthetic data; no real payment is sent.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'
const root = process.cwd(), frontend = join(root, 'frontend'), out = process.env.SCREENSHOT_DIR
assert((process.env.CI || process.env.LOCAL_EVIDENCE === '1') && out, 'Set CI or LOCAL_EVIDENCE=1 and SCREENSHOT_DIR')
mkdirSync(out, { recursive: true })
const fixture = join(frontend, '.billing-fixture')
mkdirSync(fixture, { recursive: true })
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
const modules = {
  state: `import {reactive} from 'vue';
    export const calls=[];window.fixtureCalls=calls;
    const params=new URLSearchParams(location.search);
    export const auth=reactive({user:{id:41,role:'admin',balance:25.50,frozen_balance:4,concurrency:5},isAuthenticated:true,$onAction:()=>()=>{},isAdmin:true,isSimpleMode:params.has('simple'),refreshUser:async()=>auth.user});
    export const app=reactive({cachedPublicSettings:{payment_enabled:!params.has('disabled'),subscription_enabled:!params.has('disabled'),payment_balance_disabled:false,server_timezone:'Asia/Shanghai',server_utc_offset:'+08:00',lottery_enabled:false},showError:()=>{},showSuccess:()=>{},showWarning:()=>{}});
    let status='PENDING';let redeemed=false;let fail=params.has('error');
    const order=()=>({id:101,out_trade_no:'DEMO-ORDER-101',amount:20,pay_amount:140,currency:'CNY',fee_rate:0,payment_type:'alipay',order_type:'balance',status,created_at:'2026-12-06T02:00:00Z'});
    export const paymentAPI={getMyOrders:async p=>{calls.push({method:'orders',...p});if(fail){fail=false;throw Error('offline fixture')}return{data:{items:!p.status||p.status===status?[order()]:[],total:!p.status||p.status===status?1:0}}},getRefundEligibleProviders:async()=>({data:{provider_instance_ids:[]}}),cancelOrder:async id=>{calls.push({method:'cancel',id});status='CANCELLED'}};
    export const redeemAPI={getHistory:async()=>{calls.push({method:'redeem-history'});return {items:[{id:10,code:'DEMO-HISTORY',type:'balance',value:redeemed?10:5,status:'used',used_at:'2026-12-06T02:00:00Z',created_at:'2026-12-06T02:00:00Z'}],total:1}},redeem:async code=>{calls.push({method:'redeem',code});redeemed=true;auth.user.balance+=10;return{type:'balance',value:10,new_balance:auth.user.balance,message:'ok'}}};
    export const authAPI={getPublicSettings:async()=>({contact_info:''})};`,
  stores: `export {auth as default} from './state.js';import {auth,app} from './state.js';export const useAuthStore=()=>auth;export const useAppStore=()=>app;`,
  usage: `export const usageAPI={getDashboardStats:async()=>({today_actual_cost:1.25})};`,
  payment: `export {paymentAPI} from './state.js';`,
  api: `export {redeemAPI,authAPI} from './state.js';`,
  lottery: `export const useLotteryStore=()=>({refresh:async()=>{}});`,
  subscriptions: `export const useSubscriptionStore=()=>({fetchActiveSubscriptions:async()=>{}});`,
  empty: `export default {render:()=>null};`,
  layout: `import {h} from 'vue';export default {setup(_,{slots}){return()=>h('main',{class:'min-h-screen bg-gray-50 p-4 text-gray-900 dark:bg-dark-950 dark:text-gray-100 sm:p-8'},slots.default?.())}};`,
}
for (const [name, source] of Object.entries(modules)) writeFileSync(join(fixture, name+'.js'), source)
writeFileSync(join(fixture, 'index.html'), `<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="app"></div><script type="module">
import {createApp,h} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';import {createRouter,createMemoryHistory,RouterView} from 'vue-router';
import Billing from '/src/views/user/BillingView.vue';import Orders from '/src/views/user/UserOrdersView.vue';import zh from '/src/i18n/locales/zh/index.ts';import en from '/src/i18n/locales/en/index.ts';import '/src/style.css';
const p=new URLSearchParams(location.search);document.documentElement.classList.toggle('dark',p.has('dark'));
const router=createRouter({history:createMemoryHistory(),routes:[{path:'/billing',component:Billing},{path:'/orders',component:Orders},{path:'/:pathMatch(.*)*',component:{template:'<div>Existing destination</div>'}}]});
await router.push(p.has('before')?'/orders':'/billing'+(p.has('redeem')?'?tab=redeem':''));
createApp({render:()=>h(RouterView)}).use(createPinia()).use(createI18n({legacy:false,locale:'zh',messages:{zh,en}})).use(router).mount('#app');</script></html>`)
const requireFrontend = createRequire(join(frontend, 'package.json'))
const { createServer } = requireFrontend('vite')
const vueModule = requireFrontend('@vitejs/plugin-vue')
const { default: theme } = await import(pathToFileURL(join(frontend, 'tailwind.config.js')))
const { chromium } = createRequire(join(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright')
const alias=(find,name)=>({find,replacement:join(fixture,name+'.js')})
const server=await createServer({root:frontend,cacheDir:process.env.BILLING_VITE_CACHE || join(frontend,'node_modules/.vite-billing'),configFile:false,plugins:[(vueModule.default||vueModule)()],resolve:{alias:[
  alias(/^@\/stores$/, 'stores'),alias('@/stores/auth','stores'),alias('@/stores/app','stores'),alias('@/stores/lottery','lottery'),alias('@/stores/subscriptions','subscriptions'),
  alias(/^@\/api$/, 'api'),alias('@/api/payment','payment'),alias('@/api/usage','usage'),alias('@/components/layout/AppLayout.vue','layout'),alias('@/components/user/UserAutoCredit.vue','empty'),alias('@/components/lottery/LotteryRechargeNotice.vue','empty'),
  {find:'@',replacement:join(frontend,'src')},
]},css:{postcss:{plugins:[requireFrontend('tailwindcss')({...theme,content:[join(frontend,'src/**/*.{vue,ts,js}'),join(fixture,'*.{js,html}')]}),requireFrontend('autoprefixer')()]}},
  server:{host:'127.0.0.1',port:4195,strictPort:true},optimizeDeps:{noDiscovery:true,include:['vue','vue-router','vue-i18n','pinia','@tanstack/vue-virtual']}})
await server.listen()
const browser=await chromium.launch({headless:true})
const manifest={head,dirty:execFileSync('git',['status','--porcelain','--untracked-files=no'],{encoding:'utf8'}).trim() !== '',platform:process.platform,environment:process.env.LOCAL_EVIDENCE === '1'?'local mock':'CI mock',boundary:'Actual Vue pages and shared components; synthetic API/auth/shell; no real payment/provider or production verification.',checks:[],screenshots:[]}
try {
  const page=await browser.newPage({viewport:{width:1440,height:1100},reducedMotion:'reduce'})
  const errors=[];page.on('pageerror',err=>errors.push(err.message))
  const navigate=async(query='')=>{const url='http://127.0.0.1:4195/.billing-fixture/index.html'+query;try{await page.goto(url)}catch(err){if(!String(err).includes('ERR_ABORTED'))throw err;await page.goto(url)}await page.waitForLoadState('networkidle')}
  const open=async(query='')=>{await navigate(query);await page.getByTestId('billing-page').waitFor()}
  const shot=async name=>{await page.waitForLoadState('networkidle');await page.screenshot({path:join(out,name),fullPage:true,animations:'disabled'});manifest.screenshots.push(name)}
  await navigate('?before');await page.getByText('DEMO-ORDER-101',{exact:true}).waitFor();await shot('existing-orders-desktop.png')
  await open();await page.getByText('DEMO-ORDER-101',{exact:true}).waitFor();await shot('billing-desktop.png')
  await page.getByRole('button',{name:'取消订单',exact:true}).click();await page.getByRole('dialog').waitFor();await page.waitForFunction(()=>getComputedStyle(document.querySelector('[role=dialog]')).opacity==='1');await shot('billing-cancel-dialog.png')
  await page.getByRole('dialog').getByRole('button',{name:'取消订单',exact:true}).last().click();
  await page.waitForFunction(()=>window.fixtureCalls.some(c=>c.method==='cancel'))
  manifest.checks.push('Existing cancellation dialog sends one mocked cancelOrder; no new payment flow')
  await page.getByTestId('billing-tab-redeem').focus();await page.keyboard.press('Enter')
  await page.locator('#code').waitFor();await page.locator('#code').fill('DEMO-REDEEM')
  await page.locator('form button[type="submit"]').click()
  await page.waitForFunction(()=>document.querySelector('[data-testid="billing-balance"]')?.textContent==='$35.50')
  assert.equal(await page.evaluate(()=>window.fixtureCalls.filter(c=>c.method==='redeem').length),1)
  manifest.checks.push('Keyboard navigation mounts existing redemption form; one submission updates shared balance and history')
  await shot('billing-redeemed.png')
  await open('?error');await page.locator('[role="alert"]').waitFor();await shot('billing-orders-error.png');await page.locator('[role="alert"] button').click();await page.getByText('DEMO-ORDER-101',{exact:true}).waitFor()
  manifest.checks.push('Order failure stays visible and retry succeeds')
  await page.setViewportSize({width:390,height:844});await open('?dark');await page.getByText('DEMO-ORDER-101',{exact:true}).waitFor();await shot('billing-mobile-dark.png')
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'No page-level horizontal overflow')
  await open('?dark&redeem');await page.locator('#code').waitFor();await shot('billing-mobile-redeem.png')
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'Redemption has no horizontal overflow')
  await open('?disabled');await page.locator('#code').waitFor();assert.equal(await page.getByTestId('billing-tab-orders').count(),0)
  assert.equal(await page.evaluate(()=>window.fixtureCalls.filter(c=>c.method==='orders').length),0)
  await shot('billing-payment-disabled.png');manifest.checks.push('Disabled payments hide checkout/orders and send no order requests')
  await open('?simple');assert.equal(await page.locator('#code').count(),0);assert.equal(await page.evaluate(()=>window.fixtureCalls.length),0)
  manifest.checks.push('Simple mode mounts no billing APIs; 390px dark pages have no document overflow; reduced-motion enabled')
  assert.deepEqual(errors,[])
  writeFileSync(join(out,'evidence.json'),JSON.stringify(manifest,null,2))
} finally {await browser.close();await server.close();rmSync(fixture,{recursive:true,force:true})}
