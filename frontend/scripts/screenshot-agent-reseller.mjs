// Actual Vue views with synthetic API/store fixtures; never connects to production.
import { createRequire } from 'node:module'
import { writeFileSync, unlinkSync, mkdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { execFileSync } from 'node:child_process'
const root=resolve(process.argv[2] || 'frontend')
const require=createRequire(resolve(root,'package.json'))
const {createServer}=await import(pathToFileURL(resolve(root,'node_modules/vite/dist/node/index.js')).href)
const vue=(await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
const {chromium}=await import(pathToFileURL(process.argv[3] || require.resolve('playwright')).href)
const output=resolve(root,'../docs/screenshots/agent-reseller')
mkdirSync(output,{recursive:true})
const filename='.agent-preview-entry.js',entryPath=resolve(root,filename)
const role=process.env.AGENT_PREVIEW_ROLE || 'admin'
const data={
 profiles:[{user_id:9,email:'agent@example.invalid',username:'示例代理商',is_agent:true,aff_code:'AGENTDEMO'}],
 groups:[{id:7,name:'Claude 标准',subscription_type:'standard'},{id:8,name:'GPT 标准',subscription_type:'standard'}],
 rates:[{group_id:7,group_name:'Claude 标准',purchase_multiplier:.7,sell_multiplier:.9,enabled:true}],
 ledger:[{id:1,user_id:11,user_email:'customer@example.invalid',group_id:7,group_name:'Claude 标准',actual_cost:9,purchase_amount:7,commission_amount:2,purchase_multiplier:.7,sell_multiplier:.9,kind:'accrual',settlement_status:'pending',created_at:'2026-12-09T08:00:00Z'}],
 totals:{commission:2,pending:2,settled:0},
 detail:{user_id:9,is_agent:true,aff_code:'AGENTDEMO',aff_count:1,aff_quota:0,aff_frozen_quota:0,aff_history_quota:0,effective_rebate_rate_percent:20,invitees:[{user_id:11,email:'c***@example.invalid',username:'示例客户',total_rebate:0,created_at:'2026-12-09T07:00:00Z'}]}
}
const adminMock=`const d=${JSON.stringify(data)};export default {groups:{getAll:async()=>d.groups},affiliates:{listAgents:async()=>d.profiles,listAgentRates:async()=>d.rates,listAgentLedger:async()=>d.ledger,getAgentTotals:async()=>d.totals,setAgentEnabled:async()=>{},setAgentPurchaseRate:async()=>{},setAgentGroupEnabled:async()=>{},settleAgent:async()=>({amount:2,entry_count:1}),reverseAgentUsage:async()=>{}}};`
const userMock=`const d=${JSON.stringify(data)};export default {getAffiliateDetail:async()=>d.detail,getMyAgentGroupRates:async()=>d.rates,getMyAgentSettlements:async()=>d.ledger,getMyAgentTotals:async()=>d.totals,updateMyAgentSellMultiplier:async()=>{},transferAffiliateQuota:async()=>({transferred_quota:0,balance:0})};`
const mocks={
 '@/api/admin':adminMock,'@/api/user':userMock,
 '@/components/layout/AppLayout.vue':`import {h} from 'vue';export default {setup(_,{slots}){return()=>h('main',{class:'mx-auto max-w-7xl p-4'},slots.default?.())}}`,
 '@/stores/app':`export const useAppStore=()=>({cachedPublicSettings:{affiliate_enabled:false,agent_reseller_enabled:true,timezone:'Asia/Shanghai'},showError:console.error,showSuccess:()=>{}});`,
 '@/stores/auth':`export const useAuthStore=()=>({user:{id:1},refreshUser:async()=>{}});`
}
writeFileSync(entryPath,`
import {createApp} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';
import Panel from '/src/views/${role==='admin'?'admin/affiliates/AdminAgentResellerView':'user/AffiliateView'}.vue';
import dashboard from '/src/i18n/locales/zh/dashboard';import common from '/src/i18n/locales/zh/common';import '/src/style.css';
createApp(Panel).use(createPinia()).use(createI18n({legacy:false,locale:'zh',messages:{zh:{...dashboard,...common}}})).mount('#app');
`,{flag:'wx'})
let server,browser
const previousCwd=process.cwd();process.chdir(root)
try{
 server=await createServer({root,configFile:false,plugins:[{name:'agent-preview',enforce:'pre',resolveId(id){const key=id.replace(root+'/src/', '@/');if(mocks[key])return '\0agent-mock:'+Object.keys(mocks).indexOf(key)},load(id){if(id.startsWith('\0agent-mock:'))return mocks[Object.keys(mocks)[Number(id.slice(12))]]},configureServer(s){s.middlewares.use((req,res,next)=>{if(req.url==='/'){res.setHeader('Content-Type','text/html');res.end(`<html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><body class="bg-gray-50 text-gray-900 dark:bg-gray-950 dark:text-gray-200"><div id="app"></div><script type="module" src="/${filename}"></script></body></html>`)}else next()})}},vue()],resolve:{alias:{'@':resolve(root,'src')}},server:{host:'127.0.0.1',port:4197,strictPort:true},optimizeDeps:{entries:[],include:['vue','pinia','vue-i18n']}})
 await server.listen();browser=await chromium.launch({headless:true})
 const page=await browser.newPage({viewport:{width:1440,height:1040},locale:'zh-CN'})
 const errors=[];page.on('pageerror',e=>errors.push(e.message))
 await page.route('**/*',route=>route.request().url().startsWith('http://127.0.0.1:4197')?route.continue():route.abort())
 await page.goto('http://127.0.0.1:4197')
 if(role==='admin'){
  await page.getByRole('button',{name:/示例代理商/}).click()
  await page.getByText('Claude 标准',{exact:false}).first().waitFor()
  await page.screenshot({path:resolve(output,'admin-light.png'),fullPage:true})
  await page.locator('[data-testid="new-feature-badge"]').first().click()
  await page.reload();await page.getByRole('button',{name:/示例代理商/}).waitFor()
  if(await page.locator('[data-testid="new-feature-badge"]').count())throw Error('dismissal did not persist')
 }else{
  await page.getByText('Claude 标准',{exact:true}).first().waitFor()
  if(await page.getByText('我的返利比例',{exact:true}).count())throw Error('recharge controls visible in agent-only mode')
  await page.screenshot({path:resolve(output,'agent-only.png'),fullPage:true})
  await page.setViewportSize({width:390,height:844});await page.evaluate(()=>document.documentElement.classList.add('dark'))
  await page.screenshot({path:resolve(output,'agent-mobile-dark.png'),fullPage:true,animations:'disabled'})
 }
 if(errors.length)throw Error(errors.join('\n'))
 writeFileSync(resolve(output,`${role}-manifest.json`),JSON.stringify({source:execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(),role,synthetic:true,browser_errors:errors,created_at:new Date().toISOString()},null,2)+'\n')
 console.log('Captured '+role+' to '+output)
}finally{await browser?.close();await server?.close();unlinkSync(entryPath);process.chdir(previousCwd)}
