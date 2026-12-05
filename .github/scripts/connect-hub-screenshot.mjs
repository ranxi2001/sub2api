// CI or an explicitly authorized local run renders the actual hub, native UseKeyModal and styles. Only the app shell,
// identity and API are fixtures. No model, external origin or production request.
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { mkdirSync, rmSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const root = resolve('frontend')
const output = process.env.SCREENSHOT_DIR
if (!output || !process.env.PLAYWRIGHT_ROOT) throw Error('Missing isolated screenshot paths')
mkdirSync(output, { recursive: true })
const require = createRequire(join(root, 'package.json'))
const { build, preview } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')).href)
const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
const tailwindcss = require('tailwindcss')
const autoprefixer = require('autoprefixer')
const tailwindConfig = (await import(pathToFileURL(join(root, 'tailwind.config.js')).href)).default
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')).href)
const suffix = `.ci-connect-${process.pid}`
const files = []
const fixture = (name, content) => {
  const path = join(root, suffix + name)
  writeFileSync(path, content, { flag: 'wx' }); files.push(path); return path
}
const sourceCommit = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
const executionEnvironment = process.env.CI ? 'GitHub Actions' : 'authorized local preview'
const sourceDirty = execFileSync('git', ['status', '--porcelain', '--untracked-files=no'], { encoding: 'utf8' }).trim() !== ''
const errors = [], screenshots = [], interactions = []
let browser, server
try {
  const api = fixture('-api.js', `
    const keys=[
      {id:1,name:'演示团队 · Claude 工作环境',key:'fixture-only-never-issued-claude',user_id:41,status:'active',group_id:1,group:{id:1,name:'演示 Anthropic 分组',platform:'anthropic',status:'active'},quota:0,quota_used:0,expires_at:null},
      {id:2,name:'演示团队 · Codex 开发环境',key:'fixture-only-never-issued-codex',user_id:41,status:'active',group_id:2,group:{id:2,name:'演示 OpenAI 分组',platform:'openai',status:'active'},quota:0,quota_used:0,expires_at:null},
      {id:3,name:'演示团队 · Gemini 开发环境',key:'fixture-only-never-issued-gemini',user_id:41,status:'active',group_id:3,group:{id:3,name:'演示 Gemini 分组',platform:'gemini',status:'active'},quota:0,quota_used:0,expires_at:null}
    ];
    window.__fixture={fail:false,empty:false,hide:false,opens:[]};
    window.open=(url)=>{window.__fixture.opens.push(url);return null};
    export const keysAPI={list:async()=>{if(window.__fixture.fail)throw Error('fixture error');return {items:window.__fixture.empty?[]:keys,total:window.__fixture.empty?0:keys.length}},getById:async(id)=>keys.find(key=>key.id===id)};
    export const getPublicSettings=async()=>({site_name:'Fictional Gateway',api_base_url:'https://gateway.example.invalid',hide_ccs_import_button:window.__fixture.hide});
    export const authAPI={getPublicSettings};
  `)
  const auth = fixture('-auth.js', `import {reactive} from 'vue';const state=reactive({isAdmin:true,user:{id:41}});export const useAuthStore=()=>state;`)
  const layout = fixture('-layout.vue', `<template><main class="min-h-screen bg-gray-50 p-4 text-gray-900 dark:bg-dark-900 dark:text-gray-100 sm:p-8"><slot /></main></template>`)
  const locale = fixture('-i18n.js', `import {createI18n} from 'vue-i18n';import zh from '/src/i18n/locales/zh/index.ts';import en from '/src/i18n/locales/en/index.ts';export const i18n=createI18n({legacy:false,locale:'zh',messages:{zh,en}});export const getLocale=()=>i18n.global.locale.value;`)
  fixture('.js', `
    import {createApp,h} from 'vue';import {createPinia} from 'pinia';import {createRouter,createWebHashHistory} from 'vue-router';
    import {i18n} from '@fixture-i18n';import Hub from '/src/views/user/ConnectHubView.vue';import '/src/style.css';
    const router=createRouter({history:createWebHashHistory(),routes:[{path:'/connect',component:Hub},{path:'/keys',component:{template:'<div>Existing Key management route</div>'}}]});
    router.push('/connect').then(()=>router.isReady()).then(()=>{
      createApp({render:()=>h(Hub)}).use(createPinia()).use(i18n).use(router).mount('#app');
    });
  `)
  const html = fixture('.html', `<html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="app"></div><script type="module" src="./${suffix}.js"></script></html>`)
  const previewDir = join(output, 'preview-build')
  await build({root,configFile:false,cacheDir:join(output,'vite-cache'),
    resolve:{alias:[{find:'@/api/keys',replacement:api},{find:'@/api/auth',replacement:api},{find:'@/stores/auth',replacement:auth},{find:'@/components/layout/AppLayout.vue',replacement:layout},{find:/^@\/i18n$/,replacement:locale},{find:'@fixture-i18n',replacement:locale},{find:'@',replacement:join(root,'src')}]},
    plugins:[vue()],css:{postcss:{plugins:[tailwindcss({...tailwindConfig,content:[html,layout,join(root,'src/**/*.{vue,js,ts,jsx,tsx}')]}),autoprefixer()]}},
    build:{outDir:previewDir,emptyOutDir:true,minify:false,rollupOptions:{input:html}}
  })
  server=await preview({root,configFile:false,build:{outDir:previewDir},preview:{host:'127.0.0.1',port:4197,strictPort:true}})
  browser=await chromium.launch({headless:true})
  const page=await browser.newPage({viewport:{width:1280,height:1100},reducedMotion:'reduce'})
  await page.route('**/*',route=>new URL(route.request().url()).origin==='http://127.0.0.1:4197'?route.continue():route.abort())
  page.on('pageerror',error=>errors.push(error.message))
  page.on('response',response=>{if(response.status()>=400)errors.push(`HTTP ${response.status()} ${new URL(response.url()).pathname}`)})
  async function capture(name) {
    if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth))throw Error(name+': horizontal overflow')
    await page.screenshot({path:join(output,name+'.png'),fullPage:true,animations:'disabled'})
    screenshots.push(name+'.png')
  }
  await page.goto(`http://127.0.0.1:4197/${suffix}.html`)
  await page.locator('#connect-key').waitFor()
  await capture('desktop-entry')
  await page.getByTestId('connect-agent-card-codex').focus()
  await page.keyboard.press('Enter')
  if(await page.getByTestId('connect-agent-card-codex').getAttribute('aria-pressed')!=='true')throw Error('Keyboard selection failed')
  await page.locator('#connect-key').selectOption('2')
  await capture('desktop-codex-selected')
  await page.getByTestId('connect-manual').click()
  await page.locator('[data-testid="codex-auth-mode-api-key"]').waitFor()
  if(!await page.locator('pre').filter({hasText:'wire_api'}).count())throw Error('Native Codex config missing')
  await capture('desktop-manual-dialog')
  await page.keyboard.press('Escape')
  await page.getByTestId('connect-agent-card-ccswitch').click()
  await page.getByTestId('connect-import').click()
  if(!await page.evaluate(()=>window.__fixture.opens.length===1 && window.__fixture.opens[0].startsWith('ccswitch://')))throw Error('Import missing')
  await capture('desktop-import-help')
  interactions.push('Keyboard client selection; native Codex manual dialog; Escape closes dialog; explicit local CC Switch import and persistent help')
  await page.setViewportSize({width:390,height:844})
  await page.evaluate(()=>document.documentElement.classList.add('dark'))
  await page.getByTestId('connect-agent-card-gemini').click()
  await page.locator('#connect-key').selectOption('3')
  await capture('mobile-dark-gemini')
  await page.getByTestId('connect-manual').click()
  await page.getByText('macOS / Linux',{exact:true}).waitFor()
  await capture('mobile-dark-manual')
  await page.keyboard.press('Escape')
  await page.evaluate(()=>{window.__fixture.fail=true})
  await page.locator('form button').click()
  await page.getByRole('alert').waitFor()
  await capture('mobile-error')
  await page.evaluate(()=>{window.__fixture.fail=false;window.__fixture.empty=true})
  await page.getByRole('alert').getByRole('button').click()
  await page.getByTestId('connect-empty').waitFor()
  await capture('mobile-empty')
  interactions.push('390px dark and reduced motion; no page overflow; retry moves error to empty fixture; no external request or model probe')
  const badge=page.getByTestId('new-feature-badge')
  await badge.click()
  await page.reload()
  await page.locator('#connect-key').waitFor()
  if(await badge.count())throw Error('Notice dismissal not persisted')
  interactions.push('Administrator badge dismissal persists after reload')
  if(errors.length)throw Error(errors.join('\n'))
} finally {
  writeFileSync(join(output,'evidence.json'),JSON.stringify({sourceCommit,sourceDirty,executionEnvironment,platform:process.platform,boundary:'Actual ConnectHubView/ConnectAgentGrid/UseKeyModal with fictional identity/API and shell; no real backend or installed client acceptance',screenshots,interactions,errors},null,2)+'\n')
  await browser?.close();await server?.httpServer.close()
  files.forEach(file=>rmSync(file,{force:true}))
  rmSync(join(output,'preview-build'),{recursive:true,force:true});rmSync(join(output,'vite-cache'),{recursive:true,force:true})
}
