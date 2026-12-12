// Render the actual SettingsView card with synthetic state and the repository's CSS.
// The SettingsView interaction tests cover navigation, validation and save/reload.
import assert from 'node:assert/strict'
import { mkdir, readFile, writeFile } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'

const root = process.cwd()
const out = join(process.env.RUNNER_TEMP, 'balance-merge-settings')
await mkdir(out, { recursive: true })
const require = createRequire(join(root, 'package.json'))
const { chromium } = createRequire(join(process.env.RUNNER_TEMP, 'browser/package.json'))('playwright')
const { createServer } = await import(pathToFileURL(join(root, 'node_modules/vite/dist/node/index.js')))
const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')))).default
const source = await readFile('src/views/admin/SettingsView.vue', 'utf8')
const marker = '<!-- Balance Merge Settlement Settings -->'
const start = source.indexOf(marker)
const end = source.indexOf('<!-- Claude Code Settings -->', start)
assert(start >= 0 && end > start)
await writeFile('BalanceMergePreview.vue', `<script setup>
import {ref,reactive} from 'vue'
import {useI18n} from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import {NEW_FEATURE_NOTICES} from '@/constants/newFeatureNotices'
const {t}=useI18n(), authStore={user:{id:41}}
const form=reactive({balance_merge_settlement_enabled:false}), balanceMergeUserIDsText=ref('')
</script><template>${source.slice(start+marker.length,end)}</template>`, {flag:'wx'})
await writeFile('balance-preview.mjs', `
import {createApp} from 'vue'
import {createPinia} from 'pinia'
import {createI18n} from 'vue-i18n'
import zh from './src/i18n/locales/zh/admin/settings'
import common from './src/i18n/locales/zh/common'
import View from './BalanceMergePreview.vue'
import './src/style.css'
createApp(View).use(createPinia()).use(createI18n({legacy:false,locale:'zh',messages:{zh:{...common,admin:zh}}})).mount('#app')
`, {flag:'wx'})
await writeFile('balance-preview.html','<!doctype html><html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><main id="app" class="mx-auto max-w-4xl p-4"></main><script type="module" src="./balance-preview.mjs"></script></html>',{flag:'wx'})
const server = await createServer({root,configFile:false,plugins:[vue()],resolve:{alias:{'@':resolve('src')}},server:{host:'127.0.0.1',port:4198,strictPort:true}})
await server.listen()
const browser = await chromium.launch()
try {
  const page = await browser.newPage({viewport:{width:1024,height:600}})
  const origin='http://127.0.0.1:4198'
  await page.route('**/*', route => new URL(route.request().url()).origin===origin ? route.continue() : route.abort())
  await page.goto(origin+'/balance-preview.html')
  const toggle=page.getByRole('switch',{name:'启用合并结算'})
  await toggle.waitFor()
  await page.evaluate(()=>document.fonts.ready)
  assert.equal(await toggle.getAttribute('aria-checked'),'false')
  await page.locator('#app').screenshot({animations:'disabled',path:join(out,'disabled.png')})
  await page.locator('#balance-merge-settlement-user-ids').fill('41, 42')
  await toggle.click()
  assert.equal(await toggle.getAttribute('aria-checked'),'true')
  await page.locator('#app').screenshot({animations:'disabled',path:join(out,'enabled.png')})
  await page.setViewportSize({width:390,height:700})
  await page.locator('#app').screenshot({animations:'disabled',path:join(out,'mobile.png')})
  await writeFile(join(out,'source.txt'),process.env.CANDIDATE_SHA+'\n')
} finally {
  await browser.close()
  await server.close()
}
