// CI or explicitly enabled local evidence. Actual UsageView, error table/detail, dialogs and project CSS;
// shell, charts, API, clipboard sink and authentication use synthetic fixtures.
import assert from 'node:assert/strict'
import fs from 'node:fs/promises'
import path from 'node:path'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { pathToFileURL } from 'node:url'
const root = process.cwd(), frontend = path.join(root, 'frontend'), out = process.env.USAGE_SCREENSHOT_DIR
const environment = process.env.USAGE_LOCAL_EVIDENCE === '1' ? 'local' : 'ci'
assert((process.env.CI || process.env.USAGE_LOCAL_EVIDENCE === '1') && out)
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
assert.equal(head, process.env.USAGE_EXPECTED_HEAD)
const baseline = 'acc68be3e3aa885a09dcf200836ed88f04bf9c01'
await fs.mkdir(out, { recursive: true })
const fixture = path.join(frontend, '.usage-troubleshooting-fixture')
await fs.mkdir(fixture, { recursive: true })
const before = path.join(fixture, 'BaselineErrorDetail.vue')
await fs.writeFile(before, execFileSync('git', ['show', `${baseline}:frontend/src/components/user/UserErrorDetailModal.vue`]))
const detail = { id: 42, request_id: 'req-demo-499-0123456789-abcdef', created_at: '2026-12-06T03:00:00Z', model: 'demo-model-with-a-long-name-for-responsive-layout', group_name: '演示分组 Demo', inbound_endpoint: '/v1/responses', status_code: 499, category: 'upstream', platform: 'openai', message: 'context canceled', key_name: 'Demo Key', key_deleted: false, error_body: '{"error":{"message":"context canceled"}}', request_type: 2, stream: true }
const modules = {
  empty: 'export default {render:()=>null}',
  i18n: `import {createI18n} from 'vue-i18n';import zh from '/src/i18n/locales/zh/index.ts';import en from '/src/i18n/locales/en/index.ts';export const i18n=createI18n({legacy:false,locale:new URLSearchParams(location.search).get('locale')||'zh',messages:{zh,en}});export const getLocale=()=>i18n.global.locale.value;`,
  auth: `export const useAuthStore=()=>({user:{id:41},isAdmin:false});`,
  app: `export const useAppStore=()=>({cachedPublicSettings:{allow_user_view_error_requests:true,support_ticket_enabled:!new URLSearchParams(location.search).has('disabled'),server_utc_offset:8},showError:m=>{window.uiErrors.push(m)},showSuccess:()=>{},showInfo:()=>{},showWarning:()=>{}})`,
  clipboard: `export const useClipboard=()=>({copyToClipboard:async text=>{window.copiedText=text;return true}})`,
  layout: `import {h} from 'vue';export default {setup(_,{slots}){return()=>h('main',{class:'min-h-screen bg-gray-50 p-4 text-gray-900 dark:bg-dark-950 dark:text-gray-100 md:p-8'},slots.default?.())}}`,
  api: `export const row=${JSON.stringify(detail)};
    if(new URLSearchParams(location.search).has('transport')){row.status_code=200;row.category='transport_error';row.request_id='req-demo-stream-200';}
    export const getMyErrorDetail=async()=>row;
    const usage={...row,request_type:'stream',api_key:{name:'Demo Key'},group:{name:'演示分组 Demo',platform:'openai'},input_tokens:1000,output_tokens:100,cache_creation_tokens:0,cache_read_tokens:500,input_cost:0.01,output_cost:0.01,cache_creation_cost:0,cache_read_cost:0.005,total_cost:0.025,actual_cost:0.02,rate_multiplier:0.8,duration_ms:2000,first_token_ms:250,billing_mode:'token',billing_type:0};
    export const usageAPI={query:async()=>({items:[usage],total:1}),getStats:async()=>({total_requests:1,total_input_tokens:1000,total_output_tokens:100,total_cache_tokens:500,total_tokens:1600,total_cost:0.025,total_actual_cost:0.02,average_duration_ms:2000,endpoints:[]}),getDashboardModels:async()=>({models:[]}),getDashboardSnapshotV2:async()=>({trend:[],groups:[]}),listMyErrorRequests:async()=>({items:[row],total:1})};
    export const keysAPI={list:async()=>({items:[{id:1,name:'Demo Key'}],total:1,pages:1})};export const userGroupsAPI={getAvailable:async()=>[]};`,
  support: `export const SUPPORT_TICKET_TITLE_MAX=100,SUPPORT_TICKET_BODY_MAX=5000;export const supportTicketLength=s=>[...s].length;export const getMySummary=async()=>({open_count:0,max_open:5,categories:[],notice:''});export const createTicket=async()=>{throw Error('Ticket submission is not allowed in screenshot fixture')};`,
}
for (const [name, contents] of Object.entries(modules)) await fs.writeFile(path.join(fixture, `${name}.js`), contents)
await fs.writeFile(path.join(fixture, 'index.html'), `<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="app"></div><script type="module">
import {createApp,h,ref,onMounted} from 'vue';import {i18n} from './i18n.js';import Usage from '/src/views/user/UsageView.vue';import Before from '/@fs/${before}';import '/src/style.css';window.uiErrors=[];const params=new URLSearchParams(location.search);if(params.has('dark'))document.documentElement.classList.add('dark');createApp({setup(){const show=ref(false);onMounted(()=>show.value=true);return()=>params.has('baseline')?h(Before,{show:show.value,errorId:42}):h(Usage)}}).use(i18n).mount('#app');</script></html>`)
const req = createRequire(path.join(frontend, 'package.json'))
const { createServer } = req('vite'), vueModule = req('@vitejs/plugin-vue')
const { default: theme } = await import(pathToFileURL(path.join(frontend, 'tailwind.config.js')))
const { chromium } = createRequire(path.join(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright')
const alias = (find, name) => ({ find, replacement: path.join(fixture, `${name}.js`) })
const server = await createServer({ root: frontend, cacheDir:path.join(fixture,'vite-cache'), configFile: false, plugins: [(vueModule.default || vueModule)()],
  resolve: { alias: [alias(/^@\/i18n$/, 'i18n'),alias(/^@\/api$/, 'api'), alias('@/api/usage', 'api'), alias('@/api/supportTickets', 'support'), alias('@/stores/auth', 'auth'), alias('@/stores/app', 'app'), alias('@/composables/useClipboard', 'clipboard'), alias('@/components/layout/AppLayout.vue', 'layout'),
    ...['common/IpGeoBatchToolbar','common/IpGeoCell','common/NewFeatureBadge','usage/UsageApiGuide','charts/ModelDistributionChart','charts/GroupDistributionChart','charts/EndpointDistributionChart','charts/TokenUsageTrend'].map(p=>alias(`@/components/${p}.vue`,'empty')),
    {find:'@',replacement:path.join(frontend,'src')} ] },
  css: {postcss:{plugins:[req('tailwindcss')({...theme,content:[path.join(frontend,'src/**/*.{vue,ts}'),before,path.join(fixture,'*.js')]}),req('autoprefixer')()]}},
  define:{__INTLIFY_JIT_COMPILATION__:true},server:{host:'127.0.0.1',port:4186,strictPort:true,fs:{allow:[root,out]}},optimizeDeps:{entries:[path.join(fixture,'index.html')]}
})
await server.listen()
const browser = await chromium.launch()
const errors=[], shots=[]
async function open(query='',width=1366){const page=await browser.newPage({viewport:{width,height:900},reducedMotion:'reduce'});await page.route('**/*',r=>new URL(r.request().url()).hostname==='127.0.0.1'?r.continue():r.abort());page.on('pageerror',e=>errors.push(e.message));await page.addInitScript(()=>{Object.defineProperty(navigator,'clipboard',{value:{writeText:async text=>{window.copiedText=text}}})});await page.goto(`http://127.0.0.1:4186/.usage-troubleshooting-fixture/index.html${query}`,{waitUntil:'networkidle'});return page}
async function shot(page,name,sha=head){await page.evaluate(()=>document.fonts.ready);await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));await page.waitForFunction(()=>!document.querySelector('.modal-enter-active,.modal-enter-from,.modal-enter-to,.modal-leave-active'));await page.screenshot({path:path.join(out,name+'.png'),animations:'disabled'});shots.push({name,sha,viewport:page.viewportSize()})}
async function openError(page,english=false){await page.getByRole('button',{name:english?'Error Requests':'错误请求',exact:true}).click();const action=page.getByTestId('error-open-detail').first();await action.focus();await page.keyboard.press('Enter');await page.getByTestId('usage-troubleshooting').waitFor()}
try {
  const b=await open('?baseline=1');await b.getByRole('dialog').waitFor();await b.getByText('context canceled',{exact:true}).waitFor();await shot(b,'before-desktop',baseline);await b.close()
  const p=await open();await p.getByText('req-demo-499-0123456789-abcdef',{exact:true}).first().waitFor();await shot(p,'after-usage-entry');await openError(p);await shot(p,'after-error-desktop');await p.getByTestId('copy-error-request-id').click();assert.equal(await p.evaluate(()=>window.copiedText),detail.request_id);await p.getByTestId('copy-error-summary').click();const summary=await p.evaluate(()=>window.copiedText);assert(summary.includes('Category: upstream'));assert(!summary.includes('context canceled'));await p.getByTestId('error-create-ticket').click();await p.getByTestId('ticket-body').waitFor();assert.equal(await p.getByTestId('ticket-body').inputValue(),summary);await shot(p,'after-ticket-draft');await p.keyboard.press('Escape');await p.getByTestId('ticket-body').waitFor({state:'detached'});await p.close()
  const mobile=await open('?dark=1',390);await openError(mobile);const copy=mobile.getByTestId('copy-error-request-id');await copy.focus();await mobile.keyboard.press('Enter');assert.equal(await mobile.evaluate(()=>window.copiedText),detail.request_id);await shot(mobile,'after-mobile-dark');assert(await mobile.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));const panel=await mobile.getByRole('dialog').evaluate(e=>{const r=e.querySelector('.modal-content').getBoundingClientRect();return {left:r.left,right:r.right,width:innerWidth}});assert(panel.left>=0&&panel.right<=panel.width);await mobile.close()
  const en=await open('?locale=en&transport=1&disabled=1');await openError(en,true);assert.equal(await en.getByTestId('error-create-ticket').count(),0);assert(await en.getByText(/HTTP 200 does not guarantee/).isVisible());await shot(en,'after-stream-en');await en.close()
  assert.deepEqual(errors,[])
  await fs.writeFile(path.join(out,'evidence.json'),JSON.stringify({head,baseline,environment,platform:process.platform,arch:process.arch,shots,assertions:['request ID copy','summary allowlist','real ticket draft, no submit','Escape closes nested dialog','390px dark keyboard copy and no horizontal overflow','HTTP200 transport explanation','support disabled hides entry'],scope:'Real components; synthetic APIs/auth/shell/charts/clipboard. No production or paid requests.'},null,2))
}finally{await browser.close();await server.close()}
