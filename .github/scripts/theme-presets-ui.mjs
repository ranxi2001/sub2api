// CI-only component rendering; synthetic data and a loopback server, no production API.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import { mkdirSync, writeFileSync, rmSync, symlinkSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
const root = resolve('frontend'), output = process.env.SCREENSHOT_DIR
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
const baseline = 'acc68be3e3aa885a09dcf200836ed88f04bf9c01'
assert(output && process.env.PLAYWRIGHT_ROOT && process.env.CANDIDATE_SHA === head)
mkdirSync(output, { recursive: true })
const require = createRequire(join(root, 'package.json'))
const { build, preview } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')))
const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')))).default
const tailwindcss = require('tailwindcss'), autoprefixer = require('autoprefixer')
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')))
const temporary = [], captures = [], errors = []
const create = (path, text) => { writeFileSync(path, text, { flag: 'wx' }); temporary.push(path); return path }
const beforeTree = join(output, 'baseline')
mkdirSync(beforeTree)
execFileSync('git', ['archive', '--format=tar', `--output=${beforeTree}/source.tar`, baseline])
execFileSync('tar', ['-xf', `${beforeTree}/source.tar`, '-C', beforeTree])
symlinkSync(join(root, 'node_modules'), join(beforeTree, 'frontend/node_modules'), 'dir')
let server, browser
try {
  for (const mode of ['before', 'after']) {
    const source = mode === 'before' ? join(beforeTree, 'frontend') : root
    const suffix = `.ci-theme-${process.pid}`
    const entry = `
import {createApp,h} from 'vue';import {createPinia} from 'pinia';
import {createRouter,createWebHistory} from 'vue-router';
import {i18n,initI18n} from '/src/i18n/index.ts';import {apiClient} from '/src/api/client.ts';
import {useAuthStore} from '/src/stores/auth.ts';import {useAppStore} from '/src/stores/app.ts';
import Header from '/src/components/layout/AppHeader.vue';import Trend from '/src/components/charts/TokenUsageTrend.vue';
${mode === 'after' ? "import Customizer from '/src/components/admin/theme/ThemeCustomizer.vue';import {applySiteTheme,DEFAULT_SITE_THEME,useSiteTheme} from '/src/composables/useSiteTheme.ts';" : ''}
import '/src/style.css';
const state=window.__themeEvidence={requests:[],writes:[],theme:JSON.parse(localStorage.getItem('fixture-theme')||'null')};
apiClient.defaults.adapter=async request=>{
 state.requests.push({url:request.url,method:request.method});let data=[];
 if(request.url==='/admin/settings/theme'){
   if(request.method==='put'){const patch=JSON.parse(request.data);state.writes.push(patch);state.theme={...state.theme,...patch};localStorage.setItem('fixture-theme',JSON.stringify(state.theme));}
   data=state.theme;
 }else if(request.method!=='get')throw Error('Unexpected write');
 return {data:{code:0,data},status:200,statusText:'OK',headers:{},config:request};
};
const pinia=createPinia(),router=createRouter({history:createWebHistory(),routes:[{path:'/:pathMatch(.*)*',component:{render:()=>null},meta:{title:'主题组件预览'}}]});
const app=createApp({setup(){return()=>h('div',[h(Header),h('main',{class:'mx-auto max-w-5xl space-y-6 p-4'},[
 h('p',{class:'text-sm text-gray-500'},'CI 组件预览 · 虚构数据'),
 h('section',{class:'card p-4 space-y-3'},[h('h2',{class:'font-semibold'},'用量与操作'),h('div',{class:'flex gap-3'},[h('button',{class:'btn btn-primary'},'主操作'),h('button',{class:'btn btn-primary',disabled:true},'不可用')]),h('input',{class:'input',placeholder:'保留中的筛选条件',value:'example-model'}),h('p',{class:'text-amber-700 dark:text-amber-300'},'⚠ 警告示例'),h('p',{class:'text-red-700 dark:text-red-300'},'错误示例')]),
 h(Trend,{animationDuration:0,trendData:[{date:'2026-12-01',input_tokens:100,output_tokens:45,cache_creation_tokens:12,cache_read_tokens:70},{date:'2026-12-02',input_tokens:160,output_tokens:60,cache_creation_tokens:25,cache_read_tokens:110}]}),
 ${mode === 'after' ? "location.search.includes('admin')?h(Customizer):null" : 'null'}
 ])])}});app.use(pinia);
useAuthStore(pinia).user={id:1,username:'preview',email:'preview@example.invalid',role:'user',balance:0,status:'active'};
${mode === 'after' ? "state.theme||=structuredClone(DEFAULT_SITE_THEME);applySiteTheme(state.theme,{colorMode:true});state.effective=()=>({...useSiteTheme().effectiveTheme.value});" : ''}
useAppStore(pinia).cachedPublicSettings={subscription_enabled:false,custom_menu_items:[]};
await initI18n();app.use(i18n).use(router);await router.isReady();app.mount('#app');
`
    const html = create(join(source, suffix+'.html'), `<html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><div id="app"></div><script type="module" src="./${suffix}.js"></script></html>`)
    create(join(source, suffix+'.js'), entry)
    const config = (await import(pathToFileURL(join(source, 'tailwind.config.js')))).default
    await build({ root:source, base:'./', configFile:false, plugins:[vue()], resolve:{alias:{'@':join(source,'src')}},
      css:{postcss:{plugins:[tailwindcss({...config,content:[html,join(source,suffix+'.js'),join(source,'src/**/*.{vue,ts,js}')]}),autoprefixer()]}},
      build:{target:'esnext',outDir:join(output,'build',mode),emptyOutDir:true,rollupOptions:{input:html}} })
  }
  server = await preview({root,configFile:false,build:{outDir:join(output,'build')},preview:{host:'127.0.0.1',port:4197,strictPort:true}})
  browser = await chromium.launch()
  for (const width of [1280,390]) {
    const context = await browser.newContext({viewport:{width,height:1000},locale:'zh-CN',colorScheme:'light',reducedMotion:'reduce'})
    await context.addInitScript(()=>localStorage.setItem('sub2api_locale','zh'))
    await context.route('**/*', route => new URL(route.request().url()).origin === 'http://127.0.0.1:4197' ? route.continue() : route.abort())
    const page = await context.newPage()
    page.on('pageerror',e=>errors.push(e.message))
    const url = mode => `http://127.0.0.1:4197/${mode}/.ci-theme-${process.pid}.html`
    const shot = async name => {
      // Capture the settled mode, not the middle of a CSS color transition.
      // Reset scrolling after Playwright brings an offscreen admin save into view.
      await page.evaluate(async () => {
        scrollTo({ top: 0, left: 0, behavior: 'instant' })
        await document.fonts.ready
        await new Promise(requestAnimationFrame)
        await new Promise(requestAnimationFrame)
        await Promise.all(document.getAnimations().filter(animation => animation.effect?.getTiming().iterations !== Infinity).map(animation => animation.finished.catch(() => {})))
      })
      await page.screenshot({path:join(output,name+'.png'),fullPage:true})
      captures.push(name+'.png')
    }
    await page.goto(url('before'));await page.locator('canvas').waitFor();await shot(`before-${width}`)
    await page.goto(url('after'));await page.locator('canvas').waitFor()
    const initialRequests = await page.evaluate(()=>window.__themeEvidence.requests.length)
    for (const preset of ['orange','teal','blue','violet','graphite']) {
      await page.getByRole('button',{name:'外观与主题'}).click()
      const panel = await page.locator('#customer-theme-picker').boundingBox()
      assert(panel && panel.x >= 0 && panel.x + panel.width <= width, 'Theme panel outside viewport')
      await page.locator(`input[value="${preset}"]`).check()
      for (const mode of ['浅色','深色']) {
        await page.getByLabel(mode,{exact:true}).check()
        assert.equal(await page.evaluate(()=>document.documentElement.classList.contains('dark')),mode==='深色')
        assert.equal(await page.locator('input[placeholder]').inputValue(),'example-model')
        assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),'Horizontal overflow')
        await shot(`${preset}-${mode==='深色'?'dark':'light'}-${width}`)
      }
      await page.keyboard.press('Escape')
      assert.equal(await page.getByRole('button',{name:'外观与主题'}).getAttribute('aria-expanded'),'false')
    }
    assert.equal(await page.evaluate(()=>window.__themeEvidence.requests.length),initialRequests,'Theme changes made API requests')
    await page.reload();await page.locator('canvas').waitFor()
    assert.equal(await page.evaluate(()=>window.__themeEvidence.effective().theme_primary),'black')
    assert(await page.evaluate(()=>document.documentElement.classList.contains('dark')))
    await page.getByRole('button',{name:'外观与主题'}).click()
    await page.getByLabel('跟随站点主题',{exact:true}).check()
    await page.getByLabel('系统',{exact:true}).check()
    await page.emulateMedia({colorScheme:'light'});await page.waitForFunction(()=>!document.documentElement.classList.contains('dark'))
    await page.emulateMedia({colorScheme:'dark'});await page.waitForFunction(()=>document.documentElement.classList.contains('dark'))
    await page.keyboard.press('Escape')
    await page.goto(url('after')+'?admin')
    await page.getByRole('button',{name:'暖橙',exact:true}).click()
    await page.getByTestId('site-theme-save').click()
    await page.waitForFunction(()=>window.__themeEvidence.writes.length===1)
    assert.deepEqual(await page.evaluate(()=>window.__themeEvidence.writes[0]),{theme_primary:'orange',theme_neutral:'stone'})
    await shot(`admin-saved-${width}`)
    await page.reload();await page.getByTestId('site-theme-save').waitFor()
    assert.equal(await page.evaluate(()=>window.__themeEvidence.effective().theme_primary),'orange')
    await context.close()
  }
  assert.deepEqual(errors,[])
  writeFileSync(join(output,'manifest.json'),JSON.stringify({head,baseline,captures,assertions:['five palettes / light and dark','390px and 1280px','reload persistence','system media changes','no theme-triggered API calls','filter preserved','partial admin save and reload'],errors},null,2))
} finally {
  await browser?.close();await server?.httpServer.close()
  for(const path of temporary)rmSync(path,{force:true})
  rmSync(beforeTree,{recursive:true,force:true});rmSync(join(output,'build'),{recursive:true,force:true})
}
