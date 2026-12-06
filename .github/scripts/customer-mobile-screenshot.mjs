// CI loopback preview: actual AppLayout, SearchInput, DataTable and BaseDialog.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { createRequire } from 'node:module'
import { mkdirSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const root = resolve('frontend')
let output = process.env.SCREENSHOT_DIR
const baseline = 'acc68be3e3aa885a09dcf200836ed88f04bf9c01'
const environment = process.env.LOCAL_EVIDENCE === '1' ? 'local-macOS' : 'GitHub-Actions'
const candidate = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
assert(output && process.env.PLAYWRIGHT_ROOT && candidate === process.env.CANDIDATE_SHA)
mkdirSync(output, { recursive: true })
output = realpathSync(output)
const require = createRequire(join(root, 'package.json'))
const { createServer } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')).href)
const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
const tailwind = require('tailwindcss')
const autoprefixer = require('autoprefixer')
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')).href)
const beforeTree = join(output, 'baseline')
mkdirSync(beforeTree)
execFileSync('git', ['archive', '--format=tar', `--output=${join(beforeTree, 'source.tar')}`, baseline])
execFileSync('tar', ['-xf', join(beforeTree, 'source.tar'), '-C', beforeTree])
symlinkSync(join(root, 'node_modules'), join(beforeTree, 'frontend/node_modules'), 'dir')
const captures = [], checks = [], errors = []
const browser = await chromium.launch({ headless: true })
const entry = `
import {createApp,ref} from 'vue';import {createPinia} from 'pinia';
import {createRouter,createWebHistory} from 'vue-router';
import {i18n,initI18n} from '/src/i18n/index.ts';
import {apiClient} from '/src/api/client.ts';import {useAuthStore} from '/src/stores/auth.ts';
import {useAppStore} from '/src/stores/app.ts';
import AppLayout from '/src/components/layout/AppLayout.vue';
import SearchInput from '/src/components/common/SearchInput.vue';
import DataTable from '/src/components/common/DataTable.vue';
import Select from '/src/components/common/Select.vue';
import BaseDialog from '/src/components/common/BaseDialog.vue';import '/src/style.css';
const requests=[];window.__mobileEvidence={requests,searches:[]};
apiClient.defaults.adapter=async request=>{
 requests.push({url:request.url,method:request.method});
 if(request.method!=='get')throw Error('Unexpected write');
 let data=[];
 if(request.url.includes('settings/public'))data={site_name:'Component preview',subscription_enabled:false,model_plaza_enabled:false,custom_menu_items:[]};
 else if(request.url.includes('announcements'))data=[];
 return {data:{code:0,data},status:200,statusText:'OK',headers:{},config:request};
};
localStorage.setItem('user_guide_41_user_v4_interactive','true');
const pinia=createPinia();const router=createRouter({history:createWebHistory(),routes:[{path:'/:pathMatch(.*)*',component:{template:'<div />'},meta:{title:'Mobile preview'}}]});
const app=createApp({components:{AppLayout,SearchInput,DataTable,BaseDialog,Select},setup(){
 const query=ref(''),show=ref(false),hiddenTab=ref(false),lower=ref(false),upper=ref(false),selected=ref('one');const rows=[{id:1,model:'claude-opus-long-model-name-with-unbroken-identifier-0123456789012345678901234567890',cost:'$0.012',request:'fixture-request-0001'}];
 return{query,show,hiddenTab,lower,upper,selected,rows,columns:[{key:'model',label:'模型 Model'},{key:'cost',label:'费用 Cost'},{key:'request',label:'请求 ID'}],search:v=>window.__mobileEvidence.searches.push(v)};
},template:'<AppLayout><div class="space-y-4"><h1 class="text-xl font-semibold text-gray-900 dark:text-white">移动端组件预览 · 虚构数据</h1><SearchInput v-model="query" placeholder="搜索模型 / Search models" @search="search"/><button id="open-dialog" class="btn btn-primary" @click="show=true">打开操作弹层</button><DataTable :columns="columns" :data="rows"/><BaseDialog :show="show" :z-index="80" title="操作确认 / Long model configuration" @close="show=false"><div v-show="hiddenTab"><button>Hidden tab button</button></div><label for="dialog-query">搜索</label><SearchInput id="dialog-query" v-model="query" placeholder="弹层搜索" @search="search"/><Select id="dialog-select" v-model="selected" :searchable="true" :options="[{value:&quot;one&quot;,label:&quot;One&quot;},{value:&quot;two&quot;,label:&quot;Two&quot;}]"/><button id="open-lower" class="btn btn-secondary" @click="lower=true">较低层弹层</button><button id="open-upper" class="btn btn-secondary" @click="lower=false;upper=true">较高层弹层</button><p v-for="n in 12" :key="n" class="py-2">可滚动说明 · 这是虚构模型的操作预览，未调用支付或模型接口。</p><template #footer><button id="cancel" class="btn btn-secondary" @click="show=false">返回 / Cancel</button><button id="confirm" class="btn btn-primary" @click="show=false">完成 / Confirm</button><button v-show="hiddenTab" id="hidden-footer">Hidden footer</button></template></BaseDialog><BaseDialog :show="lower" :z-index="60" title="Lower" @close="lower=false"><button id="lower-control" @click="lower=false">Close lower</button></BaseDialog><BaseDialog :show="upper" :z-index="100" title="Upper" @close="upper=false"><button id="upper-control" @click="upper=false">Close upper</button></BaseDialog></div></AppLayout>'});
app.use(pinia);useAuthStore(pinia).user={id:41,username:'fixture-user',email:'preview@example.invalid',role:'user',status:'active',balance:0};
await initI18n();await useAppStore(pinia).fetchPublicSettings();app.use(router).use(i18n);await router.isReady();app.mount('#app');
`
try {
  for (const mode of ['before', 'after']) {
    const sourceRoot = mode === 'before' ? join(beforeTree, 'frontend') : root
    const html = join(sourceRoot, 'ci-mobile.html')
    const script = join(sourceRoot, 'ci-mobile.js')
    writeFileSync(html, '<html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Mobile component preview</title><div id="app"></div><script type="module" src="/ci-mobile.js"></script></html>')
    writeFileSync(script, entry)
    const tailwindConfig = (await import(pathToFileURL(join(sourceRoot, 'tailwind.config.js')).href)).default
    const server = await createServer({
      root: sourceRoot, configFile: false, cacheDir: join(output, 'cache', mode),
      plugins: [vue()], resolve: { alias: { '@': join(sourceRoot, 'src'), vue: require.resolve('vue/dist/vue.esm-bundler.js') } },
      define: { __INTLIFY_JIT_COMPILATION__: true },
      css: { postcss: { plugins: [tailwind({ ...tailwindConfig, content: [html, script, join(sourceRoot, 'src/**/*.{vue,js,ts}')] }), autoprefixer()] } },
      server: { host: '127.0.0.1', port: 4197, strictPort: true, fs: { allow: [root, sourceRoot, realpathSync(join(root, 'node_modules'))] } },
    })
    try {
      await server.listen()
      const page = await browser.newPage({ viewport: { width: 390, height: 844 }, reducedMotion: 'reduce' })
      page.on('console', message => { if (message.type() === 'error') console.error(mode, message.text()) })
      page.on('pageerror', error => errors.push({ mode, error: error.message }))
      await page.route('**/*', route => new URL(route.request().url()).hostname === '127.0.0.1' ? route.continue() : route.abort())
      await page.goto('http://127.0.0.1:4197/ci-mobile.html')
      await page.locator('#open-dialog').waitFor()
      await page.evaluate(() => document.fonts.ready)
      const capture = async name => {
        const file = `${mode}-${name}.png`
        await page.screenshot({ path: join(output, file), fullPage: true, animations: 'disabled' })
        captures.push({ mode, file, sha256: createHash('sha256').update(readFileSync(join(output, file))).digest('hex') })
      }
      const overflow = await page.evaluate(() => ({ width: innerWidth, content: document.documentElement.scrollWidth }))
      checks.push({ mode, scenario: '390px', overflow })
      if (mode === 'after') {
        assert(overflow.content <= overflow.width, JSON.stringify(overflow))
        const touch = await page.locator('#open-dialog').boundingBox()
        assert(touch.height >= 44 && touch.width >= 44, 'touch target')
        assert.equal(await page.locator('.customer-search input').evaluate(el => getComputedStyle(el).fontSize), '16px')
        const motion = await page.locator('.app-content').evaluate(el => getComputedStyle(el).transitionDuration)
        assert(parseFloat(motion) < 0.001, 'reduced motion')
        checks.push({ mode, touchTarget: touch, inputFontSize: 16, reducedMotion: motion })
      }
      await capture('390-light')
      await page.evaluate(() => document.documentElement.classList.add('dark'))
      await page.waitForFunction(() => getComputedStyle(document.querySelector('h1')).color === 'rgb(255, 255, 255)')
      await capture('390-dark')
      await page.locator('#open-dialog').click()
      await page.locator('.modal-content').waitFor()
      await capture('dialog-dark')
      if (mode === 'after') {
        const close = page.locator('.modal-close')
        assert(await close.evaluate(el => el === document.activeElement), 'initial focus')
        await page.keyboard.press('Shift+Tab')
        assert(await page.locator('#confirm').evaluate(el => el === document.activeElement), 'reverse focus wrap')
        await page.keyboard.press('Tab')
        assert(await close.evaluate(el => el === document.activeElement), 'forward focus wrap')
        const input = page.locator('.modal-body input')
        await input.fill('pending')
        await input.press('Escape')
        assert.equal(await input.inputValue(), '')
        assert.equal(await page.locator('.modal-content').count(), 1)
        await page.waitForTimeout(400)
        assert.deepEqual(await page.evaluate(() => window.__mobileEvidence.searches), [''])
        await input.fill('confirmed')
        await input.press('Enter')
        await page.waitForTimeout(400)
        assert.deepEqual(await page.evaluate(() => window.__mobileEvidence.searches), ['', 'confirmed'])
        await page.locator('#dialog-select').click()
        await page.locator('.select-search-input').fill('Two')
        await page.keyboard.press('Enter')
        assert.match(await page.locator('#dialog-select').innerText(), /Two/)
        await page.locator('#dialog-select').click()
        await page.keyboard.press('Tab')
        assert(await page.locator('#open-lower').evaluate(el => el === document.activeElement), 'portal Tab continues from trigger')
        await page.locator('#dialog-select').click()
        await page.keyboard.press('Escape')
        assert.equal(await page.locator('.modal-content').count(), 1, 'Select Escape must not dismiss dialog')
        await page.locator('#open-lower').click()
        assert(await page.locator('#open-lower').evaluate(el => el === document.activeElement), 'lower zIndex does not steal focus')
        await page.locator('#open-upper').click()
        const upperDialog = page.getByRole('dialog', { name: 'Upper', exact: true })
        await upperDialog.locator('.modal-close').waitFor()
        await page.keyboard.press('Escape')
        await upperDialog.waitFor({ state: 'hidden' })
        assert(await page.locator('#open-upper').evaluate(el => el === document.activeElement), 'nested focus return')
        checks.push({ mode, hiddenAncestorSkipped: true, selectPortalTab: true, selectPortalEscape: true, zIndexOrdering: true })
        await page.locator('#cancel').focus()
        await capture('keyboard-focus')
        await page.setViewportSize({ width: 390, height: 420 })
        await page.waitForFunction(() => Array.from(document.querySelectorAll('.modal-content')).every(el => el.getBoundingClientRect().height <= innerHeight + 1))
        const bounds = await page.getByRole('dialog', { name: '操作确认 / Long model configuration', exact: true }).locator('.modal-content').boundingBox()
        assert(bounds.y >= 0 && bounds.y + bounds.height <= 421, JSON.stringify(bounds))
        assert(await page.locator('#confirm').isVisible())
        await capture('short-viewport')
        await page.keyboard.press('Escape')
        await page.getByRole('dialog', { name: '操作确认 / Long model configuration', exact: true }).waitFor({ state: 'hidden' })
        assert(await page.locator('#open-dialog').evaluate(el => el === document.activeElement), 'return focus')
        await page.keyboard.press('Escape')
        checks.push({ mode, focusLoop: true, escapeClear: true, enterOnce: true, returnFocus: true, shortViewport: bounds })
      } else {
        await page.keyboard.press('Escape')
      }
      await page.setViewportSize({ width: 1280, height: 900 })
      await page.evaluate(() => document.documentElement.classList.remove('dark'))
      await capture('desktop-light')
      await page.close()
    } finally {
      await server.close()
      rmSync(html); rmSync(script)
    }
  }
  assert.deepEqual(errors, [], 'browser errors')
} finally {
  await browser.close()
  writeFileSync(join(output, 'manifest.json'), JSON.stringify({ environment, baseline, candidate, scope: 'Real shared components, synthetic records; not complete customer page or real payment acceptance', captures, checks, errors }, null, 2))
  rmSync(beforeTree, { recursive: true, force: true })
  rmSync(join(output, 'cache'), { recursive: true, force: true })
}
