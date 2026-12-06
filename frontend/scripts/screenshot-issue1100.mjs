// Actual Vue components, synthetic inputs and a failed local API; no production.
import {createHash} from 'node:crypto'
import {createRequire} from 'node:module'
import {pathToFileURL} from 'node:url'
import {join,resolve} from 'node:path'
import {mkdtempSync,readFileSync,writeFileSync,mkdirSync,existsSync,symlinkSync,unlinkSync,rmSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {execFileSync} from 'node:child_process'
const [repo,deps,playwright,output]=process.argv.slice(2)
if(!output)throw Error('Usage: node screenshot-issue1100.mjs REPO FRONTEND_DEPS PLAYWRIGHT_MODULE OUTPUT')
const root=resolve(repo,'frontend'),out=resolve(output),req=createRequire(join(deps,'package.json'))
const {createServer}=await import(pathToFileURL(join(deps,'node_modules/vite/dist/node/index.js')).href)
const vue=(await import(pathToFileURL(req.resolve('@vitejs/plugin-vue')).href)).default
const {chromium}=await import(pathToFileURL(playwright).href)
const entry=join(root,'.issue1100-preview.js'),cache=mkdtempSync(join(tmpdir(),'issue1100-vite-'))
const originalCwd=process.cwd();process.chdir(root)
let server,browser,linked=false
mkdirSync(out,{recursive:true})
try{
if(!existsSync(join(root,'node_modules'))){symlinkSync(join(deps,'node_modules'),join(root,'node_modules'));linked=true}
writeFileSync(entry,`
import {createApp,h,ref} from 'vue';import {createPinia} from 'pinia';import {i18n,loadLocaleMessages} from '/src/i18n';
import Usage from '/src/components/account/AccountUsageCell.vue';import Modal from '/src/components/admin/account/AccountStatsModal.vue';import '/src/style.css';
await loadLocaleMessages('zh');i18n.global.locale.value='zh';
const account={id:41,name:'示例 OpenAI Key',platform:'openai',type:'apikey',status:'active',extra:{},credentials:{},group_ids:[]};
const stats={requests:12,tokens:5600,cost:1.2,user_cost:2,standard_cost:2,updated_at:'2026-11-29T07:00:00Z'};
const show=ref(false);
createApp({render:()=>h('main',{class:'min-h-screen bg-gray-50 p-8 text-gray-900'},[
h('h1',{class:'text-xl font-semibold mb-2'},'账号用量 · 读取失败'),h('p',{class:'text-sm text-gray-500 mb-8'},'实际组件本地预览 / 虚构账号 / 模拟接口失败'),
h('div',{class:'rounded-xl bg-white p-6 shadow-sm space-y-6'},[
h('h2',{class:'font-semibold'},'首次读取失败'),h(Usage,{account,todayStats:null,todayStatsLoading:false,todayStatsError:'用量加载失败，请重试'}),
h('h2',{class:'font-semibold'},'已有数据，后续刷新失败'),h(Usage,{account:{...account,id:42},todayStats:stats,todayStatsLoading:false,todayStatsError:'用量加载失败，请重试'}),
h('button',{class:'btn btn-primary',onClick:()=>show.value=true},'打开使用统计')]),
h(Modal,{account,show:show.value,onClose:()=>show.value=false})])}).use(createPinia()).use(i18n).mount('#app');
`)
server=await createServer({root,configFile:false,cacheDir:cache,plugins:[vue(),{name:'fixture',configureServer(s){s.middlewares.use((r,res,next)=>{if(r.url==='/'){res.setHeader('Content-Type','text/html');res.end('<html lang="zh"><meta charset="utf-8"><div id="app"></div><script type="module" src="/.issue1100-preview.js"></script></html>')}else next()})}}],resolve:{alias:{'@':join(root,'src'),'vue-i18n':'vue-i18n/dist/vue-i18n.runtime.esm-bundler.js'}},define:{__INTLIFY_JIT_COMPILATION__:true},server:{host:'127.0.0.1',port:4198,strictPort:true,fs:{allow:[root,deps]}},optimizeDeps:{entries:[],include:['vue','vue-i18n','pinia']}})
await server.listen();browser=await chromium.launch({headless:true});const page=await browser.newPage({viewport:{width:1280,height:900},locale:'zh-CN',timezoneId:'Asia/Shanghai'})
const errors=[];page.on('pageerror',e=>errors.push(e.message))
await page.route('**/*',route=>{const u=new URL(route.request().url());if(u.origin!=='http://127.0.0.1:4198')return route.abort();if(u.pathname.startsWith('/api/'))return route.fulfill({status:500,contentType:'application/json',body:JSON.stringify({code:500,message:'Synthetic stats read failure'})});return route.continue()})
await page.goto('http://127.0.0.1:4198');await page.getByRole('button',{name:'打开使用统计',exact:true}).waitFor({timeout:20000});await page.screenshot({path:join(out,'usage.png')})
await page.getByRole('button',{name:'打开使用统计',exact:true}).click();await page.waitForTimeout(800);await page.screenshot({path:join(out,'modal.png')})
if(errors.length)throw Error(errors.join('\n'))
writeFileSync(join(out,'manifest.json'),JSON.stringify({source:execFileSync('git',['rev-parse','HEAD'],{cwd:repo,encoding:'utf8'}).trim(),source_files:Object.fromEntries(['src/components/account/AccountUsageCell.vue','src/components/admin/account/AccountStatsModal.vue','src/style.css'].map(p=>[p,createHash('sha256').update(readFileSync(join(root,p))).digest('hex')])),mode:'actual components with synthetic data, not full-page or production acceptance',components:['AccountUsageCell','AccountStatsModal'],errors},null,2)+'\n')
console.log(out)
}finally{await browser?.close();await server?.close();if(existsSync(entry))unlinkSync(entry);if(linked)unlinkSync(join(root,'node_modules'));rmSync(cache,{recursive:true,force:true});process.chdir(originalCwd)}
