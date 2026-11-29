// CI-only, real components with synthetic data and a minimal layout shell.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
const base = process.env.SOURCE_BASE, head = process.env.EXPECTED_HEAD_SHA
const output = process.env.SCREENSHOT_DIR
assert.equal(process.env.CI, 'true')
assert.match(base || '', /^[a-f0-9]{40}$/)
assert.equal(execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim(), head)
mkdirSync(output, { recursive: true })
const manifest = { base, head, scope: 'Real source components, CSS and locales; synthetic accounts, grants and API methods; minimal layout shell. No live server, login, production or provider calls.', screenshots: [], observations: [], errors: [], passed: false }
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')).href)
const browser = await chromium.launch({ headless: true })
try {
  for (const mode of ['before', 'after']) {
    const root = resolve(mode === 'before' ? process.env.BASELINE_ROOT : 'frontend')
    const require = createRequire(join(root, 'package.json'))
    const { build, preview } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')).href)
    const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
    const theme = (await import(pathToFileURL(join(root, 'tailwind.config.js')).href)).default
    const suffix = '.ci-upstream-v0226'
    const paths = []
    const file = (name, body) => { const path = join(root, name); writeFileSync(path, body, { flag: 'wx' }); paths.push(path); return path }
    let server, page
    try {
      const html = file(suffix + '.html', `<html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="app"></div><script type="module" src="./${suffix}.js"></script></html>`)
      const layout = file(suffix + '-layout.vue', '<template><main class="p-5 min-h-screen bg-white dark:bg-dark-900"><slot /></main></template>')
      file(suffix + '.js', `
import { createApp, h } from 'vue'; import { createPinia } from 'pinia'; import { createI18n } from 'vue-i18n';
import { createRouter, createMemoryHistory } from 'vue-router';
import { useAuthStore } from '/src/stores/auth'; import { useAppStore } from '/src/stores/app';
import { adminAPI } from '/src/api/admin'; import { apiClient } from '/src/api/client';
import Stats from '/src/components/account/AccountTodayStatsCell.vue';
import Progress from '/src/components/account/UsageProgressBar.vue';
import ProxySelector from '/src/components/common/ProxySelector.vue';
import UsageTable from '/src/components/admin/usage/UsageTable.vue';
import Channels from '/src/views/admin/ChannelsView.vue';
${mode === 'after' ? "import MCP from '/src/views/user/MCPView.vue'; import {mcpAPI} from '/src/api/mcp';" : ''}
import zh from '/src/i18n/locales/zh/index'; import en from '/src/i18n/locales/en/index'; import '/src/style.css';
const query = new URLSearchParams(location.search), scenario = query.get('scenario') || 'overview', lang = query.get('lang') || 'zh';
window.fixtureErrors = [];
apiClient.defaults.adapter = async c => { window.fixtureErrors.push('unexpected API '+c.url); throw Error('Unexpected API '+c.url); };
adminAPI.channels.list = async () => ({items:[],total:0,pages:1,page:1,page_size:20});
adminAPI.groups.getAll = async () => [];
adminAPI.settings.getWebSearchEmulationConfig = async () => ({enabled:false});
${mode === 'after' ? `mcpAPI.getConnectionConfig = async () => ({resource:'https://gateway.example.invalid/api/v1/mcp'});
mcpAPI.listGrants = async () => [{id:'fixture-1',client_id:'fixture-client',client_name:'Example desktop assistant',scope:'user',read_only:true,created_at:'2026-11-01T10:00:00Z',expires_at:'2027-01-01T10:00:00Z',last_used_at:null,revoked_at:null,invalidated:false}];` : ''}
const pinia = createPinia(); useAuthStore(pinia).user = {id:1096,role:'admin',status:'active',username:'Fixture administrator',email:'fixture@example.invalid'};
useAppStore(pinia).cachedPublicSettings = {mcp_enabled:true};
const router = createRouter({history:createMemoryHistory(),routes:[{path:'/:pathMatch(.*)*',component:{render:()=>null}}]}); await router.push('/admin/channels'); await router.isReady();
const row = {id:1,request_id:'fixture-request',model:'gpt-6.2-sol',response_model:'gpt-6.2-astra',upstream_model:'gpt-6.2-sol',upstream_response_model:'gpt-6.2-astra',user_id:1,user:{id:1,email:'fixture@example.invalid',username:'Example user'},input_tokens:100,output_tokens:50,cache_creation_tokens:0,cache_read_tokens:0,input_cost:0.0002,output_cost:0.0005,total_cost:0.0007,actual_cost:0.0007,rate_multiplier:1,created_at:'2026-11-29T10:00:00Z',stream:true,duration_ms:2500,first_token_ms:450};
const section = (title,child) => h('section',{class:'rounded-xl border border-gray-200 p-5 space-y-3'},[h('h2',{class:'text-lg font-semibold'},title),child]);
const Overview = {render:()=>h('main',{class:'p-5 space-y-4 bg-white min-h-screen'},[
h('h1',{class:'text-xl font-semibold'},'v0.2.26 · ${mode} · '+(lang==='zh'?'虚构组件数据':'Synthetic component data')),
section(lang==='zh'?'账号统计':'Account statistics', h(Stats,{loading:false,stats:{requests:120,tokens:18000,cost:0.8,user_cost:0.9,lifetime_tokens:22000,lifetime_cost:1.2,upstream_errors:3}})),
section('Antigravity', h(Progress,{label:'Claude',utilization:0.021136,precisePercent:true})),
section(lang==='zh'?'代理账号数':'Proxy account count',h(ProxySelector,{modelValue:1,proxies:[{id:1,name:'Example proxy',protocol:'http',host:'proxy.example.invalid',port:8080,status:'active',account_count:7}]})),
section(lang==='zh'?'用户名与响应模型':'Username and response model',h(UsageTable,{data:[row],loading:false,isAdmin:false,columns:[{key:'username',label:'Username'},{key:'model',label:'Model'},{key:'cost',label:'Cost'}]}))
])};
const component = scenario==='channels'?Channels:${mode === 'after' ? "scenario==='mcp'?MCP:" : ''}Overview;
createApp(component).use(pinia).use(router).use(createI18n({legacy:false,locale:lang,fallbackLocale:'en',messages:{zh,en}})).mount('#app');
`)
      const outDir = join(output, mode + '-build')
      await build({ root, configFile:false, resolve:{alias:[{find:'@/components/layout/AppLayout.vue',replacement:layout},{find:'@',replacement:join(root,'src')}]}, plugins:[vue()], css:{postcss:{plugins:[require('tailwindcss')({...theme,content:[html,join(root,suffix+'.js'),join(root,'src/**/*.{vue,js,ts}')]}),require('autoprefixer')()]}}, build:{outDir,target:"esnext",emptyOutDir:true,minify:false,rollupOptions:{input:html}} })
      server = await preview({root,configFile:false,build:{outDir},preview:{host:'127.0.0.1',port:4197,strictPort:true}})
      page = await browser.newPage({viewport:{width:1200,height:950},locale:'zh-CN'})
      page.on('pageerror',e=>manifest.errors.push(e.message))
      await page.route('**/*',route=>new URL(route.request().url()).origin==='http://127.0.0.1:4197'?route.continue():route.abort())
      for (const lang of ['zh','en']) for (const scenario of ['overview','channels',...(mode==='after'?['mcp']:[])]) {
        await page.goto(`http://127.0.0.1:4197/${suffix}.html?scenario=${scenario}&lang=${lang}`)
        if (scenario==='channels') {
          await page.getByRole('button',{name:lang==='zh'?'创建渠道':'Create Channel',exact:true}).first().click()
          await page.locator('#channel-form').waitFor({state:'visible'})
          const control = page.getByTestId('channel-expose-response-model')
          assert.equal(await control.count(),mode==='after'?1:0)
          if(mode==='after'){assert.equal(await control.isChecked(),false);await control.check();assert.equal(await control.isChecked(),true)}
        } else if(scenario==='mcp') { await page.getByText('Example desktop assistant',{exact:true}).waitFor() }
        else { await page.locator('section').first().waitFor(); assert.equal(await page.getByTestId('today-upstream-errors').count(),mode==='after'?1:0) }
        await page.evaluate(async () => {
          await document.fonts.ready
          await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)))
          await Promise.all(document.getAnimations().filter(a => a.effect?.getComputedTiming().iterations !== Infinity).map(a => a.finished.catch(() => {})))
        })
        const filename=`${mode}-${scenario}-${lang}.png`
        await page.screenshot({path:join(output,filename),fullPage:true,animations:'disabled'})
        manifest.screenshots.push({filename,sha256:createHash('sha256').update(readFileSync(join(output,filename))).digest('hex')})
        assert.deepEqual(await page.evaluate(()=>window.fixtureErrors),[])
        manifest.observations.push({mode,lang,scenario,passed:true})
      }
    } finally { await page?.close();await server?.httpServer.close();for(const path of paths)rmSync(path,{force:true}) }
  }
  assert.deepEqual(manifest.errors,[]);manifest.passed=true
} finally {writeFileSync(join(output,'manifest.json'),JSON.stringify(manifest,null,2));await browser.close()}
