// Render production Vue components with synthetic settings; no live API requests.
import { createRequire } from 'node:module'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs/promises'
import path from 'node:path'
const root = process.cwd(), frontend = path.join(root, 'frontend')
const requireFrontend = createRequire(path.join(frontend, 'package.json'))
const { createServer } = requireFrontend('vite')
const vue = requireFrontend('@vitejs/plugin-vue').default
const tailwind = requireFrontend('tailwindcss'), autoprefixer = requireFrontend('autoprefixer')
const { chromium } = createRequire(path.join(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright')
const output = process.env.ROUTING_SCREENSHOT_DIR
await fs.mkdir(output, { recursive: true })
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
if (head !== process.env.EXPECTED_HEAD) throw new Error('wrong head')
const html = `<!doctype html><meta charset="utf-8"><div id="app"></div><script type="module">
import {createApp,ref,h} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';
import Settings from '/src/components/admin/GroupQualityRoutingSettings.vue';import Badge from '/src/components/common/NewFeatureBadge.vue';
import {NEW_FEATURE_NOTICES} from '/src/constants/newFeatureNotices.ts';import '/src/style.css';
const enabled=ref(false),multi=ref(true);
createApp({render:()=>h('main',{class:'mx-auto max-w-4xl space-y-4 p-6'},[
h('h1',{class:'text-xl font-bold'},'功能开关 · 虚构设置组件验收'),
h(Settings,{modelValue:enabled.value,multiGroupEnabled:multi.value,userId:42,'onUpdate:modelValue':v=>enabled.value=v}),
h('output',{'data-testid':'value'},String(enabled.value)),
h('button',{'data-testid':'multi',onClick:()=>multi.value=!multi.value},'切换多分组主开关'),
h('div',{'data-testid':'same-notice'},[h(Badge,{noticeId:NEW_FEATURE_NOTICES.groupQualityRouting,userId:42})]),
h('div',{'data-testid':'old-notice'},[h(Badge,{noticeId:'fixture-old-feature',userId:42})]),
h('div',{'data-testid':'future-notice'},[h(Badge,{noticeId:'fixture-next-feature',userId:42})])
])}).use(createPinia()).use(createI18n({legacy:false,locale:'zh',messages:{zh:{common:{newFeature:'新功能',dismissNewFeature:'关闭新功能提示'}}}})).mount('#app');</script>`
process.chdir(frontend)
const server = await createServer({root:frontend,cacheDir:process.env.ROUTING_VITE_CACHE_DIR || path.join(frontend, 'node_modules/.vite-group-quality'),configFile:false,plugins:[vue(),{name:'offline-routing',configureServer(vite){vite.middlewares.use((req,res,next)=>{if(req.url==='/'){res.setHeader('Content-Type','text/html');void vite.transformIndexHtml('/',html).then(value=>res.end(value));return}next()})}}],resolve:{alias:{'@':path.join(frontend,'src')}},css:{postcss:{plugins:[tailwind({config:path.join(frontend,'tailwind.config.js')}),autoprefixer()]}},server:{host:'127.0.0.1',port:4179,strictPort:true}})
await server.listen()
const browser = await chromium.launch()
try {
 const page = await browser.newPage({viewport:{width:1280,height:1000}}), errors=[]
 page.on('pageerror',e=>errors.push(e.message))
 await page.goto('http://127.0.0.1:4179/',{waitUntil:'networkidle'})
 const settle = async () => page.evaluate(async () => {
   await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
   await Promise.all(document.getAnimations().map(animation => animation.finished.catch(() => {})))
 })
 const card=page.getByTestId('group-quality-routing-settings'),toggle=card.getByRole('switch')
 await card.waitFor()
 await page.getByTestId('old-notice').getByRole('button').click()
 await page.reload({waitUntil:'networkidle'})
 if(await page.getByTestId('old-notice').getByRole('button').count()!==0||await card.getByTestId('new-feature-badge').count()!==1)throw new Error('A dismissal must preserve new B')
 if(await toggle.getAttribute('aria-checked')!=='false')throw new Error('default not legacy')
 await settle();await card.screenshot({path:path.join(output,'legacy-default.png')})
 await toggle.focus();await page.keyboard.press('Space')
 if(await toggle.getAttribute('aria-checked')!=='true'||await page.getByTestId('value').textContent()!=='true')throw new Error('keyboard toggle failed')
 await settle();await card.screenshot({path:path.join(output,'quality-enabled.png')})
 await card.getByTestId('new-feature-badge').click()
 if(await page.getByTestId('same-notice').getByRole('button').count()!==0)throw new Error('notice not synchronized')
 await page.reload({waitUntil:'networkidle'})
 if(await card.getByTestId('new-feature-badge').count()!==0)throw new Error('notice did not persist')
 if(await page.getByTestId('future-notice').getByRole('button').count()!==1)throw new Error('future notice hidden')
 await page.getByTestId('multi').click()
 if(!await toggle.isDisabled())throw new Error('master off should disable')
 await page.setViewportSize({width:390,height:1100})
 await page.evaluate(()=>document.documentElement.classList.add('dark'))
 await settle();await card.screenshot({path:path.join(output,'disabled-mobile-dark.png')})
 if(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth))throw new Error('mobile overflow')
 if(errors.length)throw new Error(errors.join('\n'))
 await fs.writeFile(path.join(output,'verification.json'),JSON.stringify({head,environment:process.env.ROUTING_EVIDENCE_ENV || 'github-actions-ubuntu',component:'GroupQualityRoutingSettings.vue',synthetic:true,apiRequests:0,checks:['legacy-default','keyboard-enable','master-disable','notice-sync','notice-refresh','future-notice','390px-dark-no-overflow'],errors},null,2))
}finally{await browser.close();await server.close()}
