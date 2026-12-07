// Render actual account dialogs with fixture data and a local-only mock API.
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
const root = resolve('frontend'), output = resolve(process.env.SCREENSHOT_DIR || 'docs/screenshots/native-cn-platforms')
const require = createRequire(join(root, 'package.json'))
const { createServer } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')).href)
const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')).href)
const tailwind = (await import(pathToFileURL(join(root, 'tailwind.config.js')).href)).default
const prefix = `.native-cn-${process.pid}`, files = []
const create = (name, text) => { const path = join(root, name); writeFileSync(path, text, { flag: 'wx' }); files.push(path); return path }
const base = process.env.SOURCE_BASE || 'c41cd77a2baff98cf0cf4a4037e55e8e6e756266'
let server, browser
try {
 mkdirSync(output, { recursive: true })
 create(`src/components/account/${prefix}-Before.vue`, execFileSync('git', ['show', `${base}:frontend/src/components/account/CreateAccountModal.vue`]))
 create(prefix + '.html', `<html lang="zh"><meta charset="utf-8"><div id="app"></div><script type="module" src="./${prefix}.js"></script></html>`)
 create(prefix + '.js', `
import {createApp,h} from 'vue'; import {createPinia} from 'pinia'; import {createI18n} from 'vue-i18n';
import {createRouter,createMemoryHistory} from 'vue-router';
import {useAuthStore} from '/src/stores/auth.ts'; import Create from '/src/components/account/CreateAccountModal.vue';
import Before from '/src/components/account/${prefix}-Before.vue';
import {BUILTIN_PLATFORM_CATALOG,setPlatformCatalog} from '/src/constants/platformCatalog.ts';
import {useNewFeatureNoticeStore} from '/src/stores/newFeatureNotices.ts';
import {NEW_FEATURE_NOTICES} from '/src/constants/newFeatureNotices.ts';
import Notice from '/src/components/common/NativeCNPlatformsNotice.vue';
import zh from '/src/i18n/locales/zh/index.ts'; import '/src/style.css';
const mode=new URLSearchParams(location.search).get('mode');
if(mode==='before')setPlatformCatalog({...BUILTIN_PLATFORM_CATALOG,platforms:BUILTIN_PLATFORM_CATALOG.platforms.filter(x=>!['mimo','doubao','hunyuan'].includes(x.id))});
const app=createApp({render:()=>mode==='notices'?h('main',{class:'p-8'},[h(Notice,{userId:41}),h(Notice,{userId:41})]):h(mode==='before'?Before:Create,{show:true,groups:[],proxies:[]})});
const pinia=createPinia();app.use(pinia);useAuthStore().user={id:41,role:'admin',email:'admin@example.invalid'};
if(mode==='notices')useNewFeatureNoticeStore().dismiss(41,NEW_FEATURE_NOTICES.qwenPlatform);
app.use(createI18n({legacy:false,locale:'zh-CN',fallbackLocale:'zh-CN',messages:{'zh-CN':zh}}));
app.use(createRouter({history:createMemoryHistory(),routes:[{path:'/:pathMatch(.*)*',component:{render:()=>null}}]}));app.mount('#app');
`)
 server = await createServer({ root, configFile:false, resolve:{alias:{'@':join(root,'src')}}, plugins:[vue()], css:{postcss:{plugins:[require('tailwindcss')({...tailwind,content:[join(root,'src/**/*.{vue,js,ts}')] }),require('autoprefixer')()]}}, server:{host:'127.0.0.1',port:4199,strictPort:true}, cacheDir:join(root, prefix+'-cache') })
 await server.listen()
 browser=await chromium.launch({headless:true})
 const page=await browser.newPage({viewport:{width:1440,height:1100}}), errors=[]
 page.on('pageerror',e=>errors.push(e.message))
 await page.route('**/*', route=>{
  const u=new URL(route.request().url())
  if(u.origin!=='http://127.0.0.1:4199') return route.abort()
  if(u.pathname.startsWith('/api/')) {
   let data = u.pathname.includes('settings') ? {} : []
   return route.fulfill({contentType:'application/json',body:JSON.stringify({code:0,data})})
  }
  return route.continue()
 })
 const url=`http://127.0.0.1:4199/${prefix}.html`
 await page.goto(url+'?mode=before'); await page.locator('[data-testid="platform-button-qwen"]').waitFor()
 await page.screenshot({path:join(output,'before.png')})
 await page.goto(url); await page.locator('[data-testid="platform-button-mimo"]').waitFor()
 for(const id of ['mimo','doubao','hunyuan']) {
  await page.locator('[data-testid="platform-button-'+id+'"]').click()
  await page.screenshot({path:join(output,id+'.png')})
  await page.locator('input[type=password]').first().scrollIntoViewIfNeeded()
  await page.screenshot({path:join(output,id+'-credentials.png')})
  await page.locator('[data-testid="platform-button-'+id+'"]').scrollIntoViewIfNeeded()
 }
 await page.goto(url+'?mode=notices'); await page.locator('[data-testid="native-cn-platforms-notice"]').first().waitFor()
 const badges=page.locator('[data-testid="new-feature-badge"]')
 if(await badges.count()!==2)throw Error('Native notice B missing after dismissing A')
 await badges.first().click()
 if(await badges.count()!==0)throw Error('Native notice dismissal did not sync')
 await page.reload();await page.locator('[data-testid="native-cn-platforms-notice"]').first().waitFor()
 if(await badges.count()!==0)throw Error('Native dismissal did not persist')
 if(errors.length)throw Error(errors.join('\n'))
 writeFileSync(join(output,'manifest.json'),JSON.stringify({commit:execFileSync('git',['rev-parse','HEAD'],{encoding:'utf8'}).trim(),base,scope:'Real CreateAccountModal and NativeCNPlatformsNotice; fixture admin/local mock API. No backend or production acceptance.',screenshots:['before.png','mimo.png','doubao.png','hunyuan.png','mimo-credentials.png','doubao-credentials.png','hunyuan-credentials.png'],noticeSyncAndReload:true,errors},null,2)+'\n')
} finally {
 if(browser)await browser.close()
 if(server)await server.close()
 for(const file of files)rmSync(file,{force:true})
 rmSync(join(root,prefix+'-cache'),{recursive:true,force:true})
}
