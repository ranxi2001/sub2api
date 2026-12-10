// GitHub Actions only: actual SettingsView template section, components, translations and CSS.
// The fixture replaces setup state only. Navigation, saving, backend recovery and production are outside this preview.
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { mkdirSync, readFileSync, readdirSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, join, resolve, sep } from 'node:path'
import { pathToFileURL } from 'node:url'

const repo = process.cwd(), frontend = join(repo, 'frontend')
const baseline = '96d73b97ee0647671474f917d51aa090531d0528'
const git = (...args) => execFileSync('git', args, { cwd: repo, encoding: 'utf8' }).trim()
const candidate = git('rev-parse', 'HEAD')
assert.equal(process.env.GITHUB_ACTIONS, 'true', 'Run this render gate remotely in GitHub Actions')
assert.equal(process.env.CANDIDATE_SHA, candidate, 'Checkout must match the exact candidate SHA')
assert(process.env.EVIDENCE_DIR && process.env.RUNNER_TEMP && process.env.PLAYWRIGHT_ROOT, 'Missing CI paths')
const output = resolve(process.env.EVIDENCE_DIR)
assert(output.startsWith(resolve(process.env.RUNNER_TEMP) + sep), 'Evidence must stay under RUNNER_TEMP')
assert.equal(git('status', '--porcelain'), '', 'Source checkout must be clean')
git('merge-base', '--is-ancestor', baseline, candidate)
mkdirSync(output, { recursive: true })
const scratch = join(output, 'scratch'), builds = join(scratch, 'build')
const sha256 = value => createHash('sha256').update(value).digest('hex')
const require = createRequire(join(frontend, 'package.json'))
const { build, preview } = await import(pathToFileURL(join(dirname(require.resolve('vite/package.json')), 'dist/node/index.js')).href)
const vue = (await import(pathToFileURL(require.resolve('@vitejs/plugin-vue')).href)).default
const { chromium } = await import(pathToFileURL(join(process.env.PLAYWRIGHT_ROOT, 'index.mjs')).href)
const origin = 'http://127.0.0.1:4198'
const boundary = 'Unmodified upstream billing probe card extracted from each full-tree SettingsView.vue revision. Real Toggle, NewFeatureBadge, notice store/IDs, Chinese/English translations and repository CSS/Tailwind theme/plugins. Fictional admin 41, enabled=true, interval=30, loading/saving=false. Surrounding layout is a padded preview container. No original SettingsView setup, navigation, save chain, backend, upstream or production acceptance; save deliberately throws. Browser permits only GETs to the loopback preview origin.'
const manifest = {
  status: 'running', baseline_sha: baseline, candidate_sha: candidate, boundary,
  github: { run_id: process.env.GITHUB_RUN_ID, run_attempt: process.env.GITHUB_RUN_ATTEMPT, job: process.env.GITHUB_JOB },
  sources: {}, tests: {}, captures: [], errors: [],
}
const identityPaths = [
  'package.json', 'pnpm-lock.yaml', 'tailwind.config.js', 'postcss.config.js', 'src/style.css',
  'src/views/admin/SettingsView.vue', 'src/components/common/Toggle.vue', 'src/components/common/NewFeatureBadge.vue',
  'src/constants/newFeatureNotices.ts', 'src/stores/newFeatureNotices.ts',
  ...['zh', 'en'].flatMap(locale => [`src/i18n/locales/${locale}/common.ts`, `src/i18n/locales/${locale}/admin/settings.ts`]),
]
// Only this real template fragment is extracted; no replacement card markup or styles.
function extractSection(source) {
  const marker = '<div class="card" data-testid="upstream-billing-probe-settings">'
  const start = source.indexOf(marker), end = source.indexOf('<!-- Ollama Cloud Usage Settings -->', start)
  assert(start >= 0 && end > start && source.indexOf(marker, start + marker.length) === -1, 'Settings section boundary changed')
  const template = source.slice(start, end).trim()
  assert(template.endsWith('</div>'), 'Incomplete actual template section')
  return { template, start_line: source.slice(0, start).split('\n').length, sha256: sha256(template) }
}
const setup = `
import {reactive,ref} from 'vue';import {useI18n} from 'vue-i18n';
import Toggle from '@/components/common/Toggle.vue';
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue';
import {NEW_FEATURE_NOTICES} from '@/constants/newFeatureNotices';
const {t}=useI18n();const authStore={user:{id:41}};
const upstreamBillingProbeLoading=ref(false),upstreamBillingProbeSaving=ref(false);
const upstreamBillingProbeForm=reactive({enabled:true,interval_minutes:30});
function saveUpstreamBillingProbeSettings(){throw Error('Save is outside the component-preview boundary')}
`
const entry = `
import {createApp} from 'vue';import {createPinia} from 'pinia';import {createI18n} from 'vue-i18n';
import View from './section.vue';import './src/style.css';
import zhCommon from './src/i18n/locales/zh/common';import enCommon from './src/i18n/locales/en/common';
import zhSettings from './src/i18n/locales/zh/admin/settings';import enSettings from './src/i18n/locales/en/admin/settings';
import {NEW_FEATURE_NOTICES} from './src/constants/newFeatureNotices';
import {useNewFeatureNoticeStore} from './src/stores/newFeatureNotices';
const locale=new URL(location.href).searchParams.get('locale');
if(!['zh','en'].includes(locale))throw Error('Unknown fixture locale');
document.documentElement.lang=locale;
const pinia=createPinia(),notices=useNewFeatureNoticeStore(pinia);
notices.dismiss(41,NEW_FEATURE_NOTICES.vipAutoCredit);
const i18n=createI18n({legacy:false,locale,fallbackLocale:false,messages:{zh:{...zhCommon,admin:zhSettings},en:{...enCommon,admin:enSettings}},missing:(_locale,key)=>{throw Error('Missing real translation: '+key)}});
const t=i18n.global.t;
window.__balancePreview={
 locale,notice_id:NEW_FEATURE_NOTICES.upstreamBalanceRecovery??null,
 expected:{title:t('admin.settings.upstreamBillingProbe.title'),enabled:t('admin.settings.upstreamBillingProbe.enabled'),badge:t('common.newFeature')},
 dismissal:()=>({A:notices.isDismissed(41,NEW_FEATURE_NOTICES.vipAutoCredit),B:notices.isDismissed(41,NEW_FEATURE_NOTICES.upstreamBalanceRecovery),C:notices.isDismissed(41,'future-feature-C')}),
};
createApp(View).use(pinia).use(i18n).mount('#app');
`
let browser, server
try {
  for (const [file, requiredTitle] of [
    ['badge-tests.json', 'keeps upstream balance recovery dismissal shared and persistent across feature announcements'],
    ['settings-tests.json', 'loads and saves upstream billing probe settings from the gateway tab'],
  ]) {
    const report = JSON.parse(readFileSync(join(output, file), 'utf8'))
    const assertions = report.testResults.flatMap(suite => suite.assertionResults)
    assert(report.success && report.numFailedTests === 0, 'Failed existing regressions: ' + file)
    assert(assertions.some(test => test.title === requiredTitle && test.status === 'passed'), 'Required test did not pass: ' + requiredTitle)
    manifest.tests[file] = { sha256: sha256(readFileSync(join(output, file))), passed: report.numPassedTests, skipped: report.numPendingTests,
      assertions: assertions.filter(test => test.status === 'passed').map(test => ({ name: test.fullName, status: test.status })) }
  }
  manifest.chinese_font = execFileSync('fc-match', ['-f', '%{family}\n', 'sans:lang=zh-cn'], { encoding: 'utf8' }).trim()
  assert(manifest.chinese_font.includes('Noto Sans CJK'), 'Chinese screenshot font unavailable')
  for (const [mode, revision] of [['before', baseline], ['after', candidate]]) {
    const tree = join(scratch, mode), root = join(tree, 'frontend')
    mkdirSync(tree, { recursive: true })
    const archive = join(tree, 'source.tar')
    execFileSync('git', ['archive', '--format=tar', `--output=${archive}`, revision], { cwd: repo })
    execFileSync('tar', ['-xf', archive, '-C', tree])
    const sameDependencies = ['package.json', 'pnpm-lock.yaml'].every(file => readFileSync(join(root, file)).equals(readFileSync(join(frontend, file))))
    if (sameDependencies) symlinkSync(join(frontend, 'node_modules'), join(root, 'node_modules'), 'dir')
    else execFileSync('pnpm', ['--dir', root, 'install', '--frozen-lockfile', '--ignore-scripts'], { stdio: 'inherit' })
    const files = {}
    for (const file of identityPaths) {
      const content = readFileSync(join(root, file))
      assert(content.equals(execFileSync('git', ['show', `${revision}:frontend/${file}`], { cwd: repo })), 'Source identity mismatch: ' + file)
      files[file] = { blob: git('rev-parse', `${revision}:frontend/${file}`), sha256: sha256(content) }
    }
    const section = extractSection(readFileSync(join(root, 'src/views/admin/SettingsView.vue'), 'utf8'))
    assert.equal(section.template.includes('upstream-balance-recovery-hint'), mode === 'after', 'Unexpected before/after hint')
    assert.equal(section.template.includes('NEW_FEATURE_NOTICES.upstreamBalanceRecovery'), mode === 'after', 'Unexpected before/after badge')
    const component = `<template>\n${section.template}\n</template>\n<script setup>\n${setup}\n</script>\n`
    writeFileSync(join(root, 'section.vue'), component, { flag: 'wx' })
    writeFileSync(join(root, 'entry.js'), entry, { flag: 'wx' })
    writeFileSync(join(root, 'index-preview.html'), '<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><link rel="icon" href="data:,"><title>Settings section preview</title></head><body><main class="mx-auto max-w-5xl p-4 sm:p-6"><div id="app"></div></main><script type="module" src="./entry.js"></script></body></html>', { flag: 'wx' })
    const sourceArtifact = join(output, 'preview-source', mode)
    mkdirSync(sourceArtifact, { recursive: true })
    writeFileSync(join(sourceArtifact, 'section.vue'), component)
    writeFileSync(join(sourceArtifact, 'entry.js'), entry)
    const sourceRequire = createRequire(join(root, 'package.json'))
    const tailwindConfig = (await import(pathToFileURL(join(root, 'tailwind.config.js')).href)).default
    await build({
      root, base: './', configFile: false, cacheDir: join(scratch, 'cache', mode), plugins: [vue()],
      resolve: { alias: { '@': join(root, 'src') } },
      // Preserve the real theme and every configured plugin; only make content paths absolute.
      css: { postcss: { plugins: [sourceRequire('tailwindcss')({ ...tailwindConfig, content: [join(root, '*.html'), join(root, '*.vue'), join(root, 'src/**/*.{vue,js,ts,jsx,tsx}')] }), sourceRequire('autoprefixer')()] } },
      build: { target: 'esnext', outDir: join(builds, mode), emptyOutDir: true, rollupOptions: { input: join(root, 'index-preview.html') } },
    })
    const css = readdirSync(join(builds, mode, 'assets')).filter(file => file.endsWith('.css')).map(file => {
      const content = readFileSync(join(builds, mode, 'assets', file))
      writeFileSync(join(sourceArtifact, file), content)
      return { artifact: `preview-source/${mode}/${file}`, sha256: sha256(content) }
    })
    assert(css.length > 0, 'No real CSS compiled')
    manifest.sources[mode] = { revision, files, extraction: { start_line: section.start_line, sha256: section.sha256 },
      generated_component_sha256: sha256(component), generated_entry_sha256: sha256(entry), css }
  }
  server = await preview({ root: frontend, configFile: false, build: { outDir: builds }, preview: { host: '127.0.0.1', port: 4198, strictPort: true } })
  browser = await chromium.launch({ headless: true })
  manifest.browser_version = browser.version()
  for (const [mode, locale, device, viewport] of [
    ['before', 'zh', 'desktop', { width: 1280, height: 960 }],
    ['after', 'zh', 'desktop', { width: 1280, height: 960 }],
    ['after', 'zh', 'mobile', { width: 390, height: 844 }],
    ['after', 'en', 'desktop', { width: 1280, height: 960 }],
  ]) {
    const context = await browser.newContext({ viewport, locale: locale === 'zh' ? 'zh-CN' : 'en-US', timezoneId: 'UTC', reducedMotion: 'reduce', serviceWorkers: 'block' })
    try {
      await context.route('**/*', route => {
        const request = route.request()
        if (new URL(request.url()).origin === origin && request.method() === 'GET') return route.continue()
        manifest.errors.push('Blocked browser request: ' + request.method() + ' ' + request.url())
        return route.abort()
      })
      const page = await context.newPage()
      page.on('pageerror', error => manifest.errors.push(error.message))
      page.on('console', message => { if (message.type() === 'error') manifest.errors.push(message.text()) })
      page.on('response', response => { if (response.status() >= 400) manifest.errors.push(`HTTP ${response.status()} ${response.url()}`) })
      await page.goto(`${origin}/${mode}/index-preview.html?locale=${locale}`, { waitUntil: 'networkidle' })
      const card = page.getByTestId('upstream-billing-probe-settings'), toggle = card.getByRole('switch')
      await card.waitFor({ state: 'visible' })
      await page.evaluate(() => document.fonts.ready)
      const expected = await page.evaluate(() => window.__balancePreview.expected)
      assert.equal((await card.locator('h2').innerText()).includes(expected.title), true)
      assert.equal(await toggle.getAttribute('aria-label'), expected.enabled)
      assert.equal(await toggle.getAttribute('aria-checked'), 'true')
      assert.equal(await card.getByTestId('upstream-billing-probe-interval').inputValue(), '30')
      const badge = card.getByTestId('new-feature-badge'), hint = card.getByTestId('upstream-balance-recovery-hint')
      assert.equal(await badge.count(), mode === 'after' ? 1 : 0)
      assert.equal(await hint.count(), mode === 'after' ? 1 : 0)
      if (mode === 'after') {
        assert(await badge.isVisible() && await hint.isVisible(), 'Hint and feature badge must be visible')
        assert.equal(await badge.innerText(), expected.badge)
        const text = await hint.innerText()
        assert(text.includes('403') && (locale === 'zh' ? text.includes('人工关闭调度') : text.includes('Manual scheduling pauses')), 'Missing recovery boundary copy')
      }
      const layout = await card.evaluate(element => {
        const box = el => { const r = el.getBoundingClientRect(); return { x: r.x, y: r.y, width: r.width, height: r.height } }
        const style = el => { const s = getComputedStyle(el); return { fontSize: s.fontSize, display: s.display, visibility: s.visibility, opacity: s.opacity, color: s.color, backgroundColor: s.backgroundColor } }
        return { card: box(element), viewport_width: innerWidth, document_width: document.documentElement.scrollWidth,
          elements: [...element.querySelectorAll('h2,p,label,input,button')].map(el => ({ tag: el.tagName, text: el.textContent.trim(), testid: el.getAttribute('data-testid'), role: el.getAttribute('role'), box: box(el), style: style(el) })) }
      })
      assert(layout.card.width > 300 && layout.document_width <= viewport.width, 'Card overflows viewport')
      for (const element of layout.elements) {
        const { box, style } = element
        assert(box.width > 0 && box.height > 0 && box.x >= 0 && box.x + box.width <= viewport.width + 1, 'Clipped/hidden element: ' + element.tag)
        assert(style.display !== 'none' && style.visibility === 'visible' && style.opacity === '1', 'Hidden actual UI')
        assert(parseFloat(style.fontSize) >= 12, 'Unreadable actual UI text')
      }
      const switchBox = layout.elements.find(element => element.role === 'switch').box
      assert(switchBox.width >= 40 && switchBox.height >= 20, 'Missing actual Tailwind switch layout')
      const file = `${locale}-${device}-${mode}.png`
      await card.screenshot({ path: join(output, file), animations: 'disabled' })
      const png = readFileSync(join(output, file))
      assert.equal(png.subarray(0, 8).toString('hex'), '89504e470d0a1a0a', 'Missing native PNG')
      const checks = { hint_visible: mode === 'after', badge_visible: mode === 'after', layout, toggle: {} }
      await toggle.click()
      await card.getByTestId('upstream-billing-probe-interval').waitFor({ state: 'detached' })
      assert.equal(await toggle.getAttribute('aria-checked'), 'false')
      await toggle.click()
      await card.getByTestId('upstream-billing-probe-interval').waitFor({ state: 'visible' })
      assert.equal(await toggle.getAttribute('aria-checked'), 'true')
      checks.toggle = { off_hides_interval: true, on_restores_interval: true }
      if (mode === 'after') {
        const state = () => page.evaluate(() => window.__balancePreview.dismissal())
        checks.dismissal = { initial: await state() }
        assert.deepEqual(checks.dismissal.initial, { A: true, B: false, C: false })
        await badge.click()
        await badge.waitFor({ state: 'detached' })
        checks.dismissal.clicked = await state()
        assert.deepEqual(checks.dismissal.clicked, { A: true, B: true, C: false })
        await page.reload({ waitUntil: 'networkidle' })
        await card.waitFor({ state: 'visible' })
        assert.equal(await badge.count(), 0, 'Dismissal lost after reload')
        checks.dismissal.reloaded = await state()
        assert.deepEqual(checks.dismissal.reloaded, { A: true, B: true, C: false })
      }
      manifest.captures.push({ file, mode, locale, device, viewport, source_sha: mode === 'before' ? baseline : candidate,
        sha256: sha256(png), png_width: png.readUInt32BE(16), png_height: png.readUInt32BE(20), checks })
    } finally { await context.close() }
  }
  assert.deepEqual(manifest.errors, [], 'Browser/render/network errors')
  assert.equal(manifest.captures.length, 4, 'Missing required screenshots')
  assert.equal(git('status', '--porcelain'), '', 'Render changed source checkout')
  manifest.status = 'passed'
} catch (error) {
  manifest.status = 'failed'
  manifest.errors.push(String(error.stack || error))
  throw error
} finally {
  writeFileSync(join(output, 'manifest.json'), JSON.stringify(manifest, null, 2) + '\n')
  if (browser) await browser.close()
  if (server) await new Promise((resolveClose, reject) => server.httpServer.close(error => error ? reject(error) : resolveClose()))
  rmSync(scratch, { recursive: true, force: true })
}
