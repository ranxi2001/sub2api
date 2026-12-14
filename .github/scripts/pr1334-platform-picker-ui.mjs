// GitHub Actions only. Render the real create-account modal from each pinned tree.
import assert from 'node:assert/strict'
import { createHash } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { lstatSync, mkdirSync, readFileSync, realpathSync, symlinkSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, join, resolve, sep } from 'node:path'
import { pathToFileURL } from 'node:url'

const [mode, evidenceArg, expectedSHA] = process.argv.slice(2)
const baselineSHA = '56dd6b9bcb5826f09abe36bed1ef561bb41ca20e'
assert.ok(['before', 'after'].includes(mode) && evidenceArg && /^[a-f0-9]{40}$/.test(expectedSHA), 'Usage: node pr1334-platform-picker-ui.mjs <before|after> <RUNNER_TEMP evidence dir> <source SHA>')
assert.equal(process.env.GITHUB_ACTIONS, 'true', 'This harness runs only in remote CI')
if (mode === 'before') assert.equal(expectedSHA, baselineSHA, 'Baseline must remain pinned to production 56dd6b9')
else assert.equal(expectedSHA, process.env.CANDIDATE_SHA, 'Candidate must be the exact PR head')

const frontend = process.cwd()
const sourceRoot = resolve(frontend, '..')
const out = resolve(evidenceArg)
const runnerTemp = resolve(process.env.RUNNER_TEMP)
assert.ok(out.startsWith(runnerTemp + sep), 'Evidence must stay under RUNNER_TEMP')
assert.ok(frontend.endsWith(`${sep}frontend`), 'Run from the pinned tree frontend directory')
const git = (...args) => execFileSync('git', args, { cwd: sourceRoot, encoding: 'utf8' }).trim()
assert.equal(git('rev-parse', 'HEAD'), expectedSHA, 'Source identity mismatch')
execFileSync('git', ['diff', '--quiet', 'HEAD', '--'], { cwd: sourceRoot })
execFileSync('git', ['diff', '--cached', '--quiet'], { cwd: sourceRoot })
const statusLines = git('status', '--porcelain', '--untracked-files=all').split('\n').filter(Boolean)
if (mode === 'before' && statusLines.length === 1 && statusLines[0] === '?? frontend/node_modules') {
  const baselineNodeModules = join(frontend, 'node_modules')
  const candidateNodeModules = join(process.env.GITHUB_WORKSPACE, 'frontend', 'node_modules')
  assert.ok(lstatSync(baselineNodeModules).isSymbolicLink(), 'Only the baseline dependency symlink may be untracked')
  assert.equal(realpathSync(baselineNodeModules), realpathSync(candidateNodeModules), 'Baseline dependency symlink must resolve to the installed candidate dependencies')
} else {
  assert.deepEqual(statusLines, [], 'Pinned source tree must be clean except for the exact verified baseline dependency symlink')
}

mkdirSync(out, { recursive: true })
const fixture = join(runnerTemp, `pr1334-${mode}-fixture`)
mkdirSync(fixture, { recursive: false })
symlinkSync(join(frontend, 'src'), join(fixture, 'src'), 'dir')
symlinkSync(join(frontend, 'node_modules'), join(fixture, 'node_modules'), 'dir')
writeFileSync(join(fixture, 'package.json'), '{"type":"module"}\n', { flag: 'wx' })
writeFileSync(join(fixture, 'index.html'), '<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="app"></div><script type="module" src="./entry.js"></script></body></html>\n', { flag: 'wx' })
writeFileSync(join(fixture, 'entry.js'), `
import { createApp, h, ref } from 'vue'
import { createPinia } from 'pinia'
import { createRouter, createMemoryHistory } from 'vue-router'
import { i18n, loadLocaleMessages } from './src/i18n/index.ts'
import CreateAccountModal from './src/components/account/CreateAccountModal.vue'
import { useAuthStore } from './src/stores/auth'
import { useAppStore } from './src/stores/app'
import { apiClient } from './src/api/client.ts'
import './src/style.css'

const pinia = createPinia()
const auth = useAuthStore(pinia)
auth.user = { id: 1334, role: 'admin', email: 'pr1334@example.invalid' }
useAppStore(pinia).cachedPublicSettings = {}
apiClient.defaults.adapter = async config => {
  const url = config.url || ''
  let data
  if (config.method === 'get' && url === '/admin/accounts/management-capabilities') data = { web_search_enabled: false, account_quota_notify_enabled: false }
  else if (config.method === 'get' && url === '/admin/tls-fingerprint-profiles') data = []
  else throw new Error('Unexpected PR1334 fixture API request: ' + config.method + ' ' + url)
  return { data: { code: 0, message: 'success', data }, status: 200, statusText: 'OK', headers: {}, config }
}
const requestedLocale = new URLSearchParams(location.search).get('locale') || 'en'
const locale = requestedLocale === 'zh' ? 'zh' : 'en'
await loadLocaleMessages(locale)
i18n.global.locale.value = locale
document.documentElement.lang = locale
localStorage.setItem('sub2api_locale', locale)
const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }] })
await router.push('/admin/accounts')
await router.isReady()
createApp({ setup() {
  const show = ref(false)
  window.openCreateAccount = () => { show.value = true }
  return () => h('main', { class: 'mx-auto max-w-5xl p-4' }, [
    h('h1', { class: 'mb-3 text-lg font-semibold' }, 'PR1334 UI fixture · synthetic administrator'),
    h('button', { type: 'button', class: 'btn btn-primary', 'data-testid': 'open-create-account', onClick: () => { show.value = true } }, 'Open create account'),
    h(CreateAccountModal, { show: show.value, groups: [], proxies: [], proxiesLoading: false, onClose: () => { show.value = false } })
  ])
}}).use(pinia).use(i18n).use(router).mount('#app')
`, { flag: 'wx' })

const requireFrontend = createRequire(join(frontend, 'package.json'))
const { createServer } = await import(pathToFileURL(join(dirname(requireFrontend.resolve('vite/package.json')), 'dist/node/index.js')).href)
const vueModule = await import(pathToFileURL(requireFrontend.resolve('@vitejs/plugin-vue')).href)
const vue = vueModule.default || vueModule
const { chromium } = createRequire(resolve(process.env.PLAYWRIGHT_ROOT, 'package.json'))('playwright')
const loadConfig = requireFrontend('tailwindcss/loadConfig')
const loadedTailwind = loadConfig(join(frontend, 'tailwind.config.js'))
const tailwindContent = Array.isArray(loadedTailwind.content) ? { files: loadedTailwind.content } : loadedTailwind.content
const tailwindConfig = {
  ...loadedTailwind,
  content: {
    ...tailwindContent,
    files: [
      ...tailwindContent.files.map(file => typeof file === 'string' ? resolve(frontend, file) : file),
      join(fixture, 'index.html'),
      join(fixture, 'entry.js')
    ]
  }
}
const fileHashes = Object.fromEntries([
  'frontend/src/components/account/CreateAccountModal.vue',
  'frontend/src/components/common/BaseDialog.vue',
  'frontend/src/components/common/PlatformIcon.vue',
  'frontend/tailwind.config.js',
  'frontend/src/style.css',
  'frontend/src/styles/customer-mobile.css'
].map(relative => {
  const path = join(resolve(frontend, '..'), relative)
  return [relative, createHash('sha256').update(readFileSync(path)).digest('hex')]
}))

const manifest = {
  mode,
  commit: expectedSHA,
  baseline: baselineSHA,
  componentSourceSHA256: fileHashes,
  scope: 'Actual CreateAccountModal.vue and BaseDialog.vue, project Tailwind theme, style.css, mobile dialog CSS and platform icons. Synthetic short fixture, admin Pinia state, en/zh locale catalogs and local-only API responses. No backend or production acceptance.',
  profile: { browser: 'Chromium via Playwright 1.56.1', cases: [
    ...[320, 360, 390].map(width => ({ width, height: 844, pointer: 'coarse', hasTouch: true })),
    { width: 1440, height: 960, pointer: 'fine', hasTouch: false },
    { width: 1440, height: 960, pointer: 'coarse', hasTouch: true }
  ], locales: ['en', 'zh'] },
  screenshots: [],
  observations: [],
  behavioralFailures: [],
  runtimeErrors: [],
  caseFailures: [],
  outcome: 'running'
}
const saveManifest = () => writeFileSync(join(out, `${mode}-manifest.json`), JSON.stringify(manifest, null, 2) + '\n')
const scrub = value => String(value)
  .replace(/(bearer\s+)[^\s"']+/gi, '$1[REDACTED]')
  .replace(/([?&](?:token|key|code|state|secret|password)=)[^&\s"']*/gi, '$1[REDACTED]')
  .replace(/[\w.+-]+@[\w.-]+\.[A-Za-z]{2,}/g, '[EMAIL]')
  .slice(0, 1000)
saveManifest()

const server = await createServer({
  root: fixture,
  publicDir: false,
  configFile: false,
  plugins: [vue()],
  resolve: { alias: { '@': join(frontend, 'src') }, dedupe: ['vue', 'pinia'] },
  define: { __INTLIFY_JIT_COMPILATION__: true },
  css: { postcss: { plugins: [requireFrontend('tailwindcss')(tailwindConfig), requireFrontend('autoprefixer')()] } },
  cacheDir: join(out, `vite-cache-${mode}`),
  server: { host: '127.0.0.1', port: 0, fs: { allow: [frontend, fixture, realpathSync(join(frontend, 'node_modules'))] } },
  optimizeDeps: { entries: [join(fixture, 'index.html')], include: ['vue', 'vue-i18n', 'pinia', 'vue-router', 'axios'] }
})
let browser
try {
  await server.listen()
  const address = server.httpServer.address()
  browser = await chromium.launch({ headless: true })
  manifest.browserVersion = browser.version()
  const baseURL = `http://127.0.0.1:${address.port}/`

  const cases = [
    ...[320, 360, 390].map(width => ({ width, height: 844, pointer: 'coarse', hasTouch: true })),
    { width: 1440, height: 960, pointer: 'fine', hasTouch: false },
    { width: 1440, height: 960, pointer: 'coarse', hasTouch: true }
  ]
  for (const locale of ['en', 'zh']) {
    for (const { width, height, pointer, hasTouch } of cases) {
      const context = await browser.newContext({ viewport: { width, height }, locale: locale === 'zh' ? 'zh-CN' : 'en', isMobile: pointer === 'coarse', hasTouch, reducedMotion: 'no-preference', serviceWorkers: 'block' })
      await context.tracing.start({ screenshots: true, snapshots: true, sources: false })
      const page = await context.newPage()
      page.setDefaultTimeout(15000)
      const runtimeErrors = []
      const recordRuntimeError = (kind, detail) => {
        const record = { locale, width, pointer, kind, detail: scrub(detail) }
        runtimeErrors.push(record)
        manifest.runtimeErrors.push(record)
        saveManifest()
        process.stderr.write(`PR1334 runtime ${JSON.stringify(record)}\n`)
      }
      page.on('pageerror', error => recordRuntimeError('pageerror', error.stack || error.message))
      page.on('console', message => {
        if (message.type() === 'error') recordRuntimeError('console-error', message.text())
      })
      page.on('requestfailed', request => {
        const url = new URL(request.url())
        recordRuntimeError('request-failed', `${request.method()} ${url.origin}${url.pathname}: ${request.failure()?.errorText || 'unknown'}`)
      })
      page.on('request', request => {
        const url = new URL(request.url())
        if (url.origin !== baseURL.slice(0, -1)) recordRuntimeError('unexpected-external-request', `${request.method()} ${url.origin}${url.pathname}`)
      })
      await page.route('**/*', async route => {
        const url = new URL(route.request().url())
        if (url.origin !== baseURL.slice(0, -1)) return route.abort()
        if (/^\/api(?:\/|$)/.test(url.pathname)) {
          const data = /settings|config/.test(url.pathname) ? {} : []
          return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ code: 0, data }) })
        }
        return route.continue()
      })
      let dialog
      try {
      await page.goto(`${baseURL}?locale=${encodeURIComponent(locale)}`, { waitUntil: 'networkidle' })
      dialog = page.getByRole('dialog')
      assert.equal(await dialog.count(), 0, 'The fixture must begin with the modal closed')
      await page.getByTestId('open-create-account').click()
      await dialog.waitFor({ state: 'visible' })
      await page.evaluate(async () => {
        await document.fonts.ready
        await Promise.all(document.getAnimations().filter(animation => animation.effect?.getTiming().iterations !== Infinity).map(animation => animation.finished.catch(() => {})))
      })
      await page.locator('[data-testid="platform-row-cn"]').waitFor({ state: 'visible' })

      const observation = await dialog.evaluate((dialogElement, pointerMode) => {
        const failures = []
        const coarsePointer = window.matchMedia('(pointer: coarse)').matches
        if ((pointerMode === 'coarse') !== coarsePointer) failures.push(`Pointer emulation mismatch: expected ${pointerMode}, media query is ${coarsePointer ? 'coarse' : 'fine'}`)
        const mainRow = dialogElement.querySelector('[data-tour="account-form-platform"]')
        const platformRoot = mainRow?.parentElement
        const rows = [mainRow, dialogElement.querySelector('[data-testid="platform-row-cn"]'), dialogElement.querySelector('[data-testid="platform-row-aggregators"]')].filter(Boolean)
        if (!mainRow || !platformRoot || rows.length !== 3) throw new Error('Real platform picker rows did not mount')

        const rect = element => {
          const box = element.getBoundingClientRect()
          return { left: box.left, top: box.top, right: box.right, bottom: box.bottom, width: box.width, height: box.height }
        }
        const overlaps = (a, b) => Math.min(a.right, b.right) - Math.max(a.left, b.left) > 0.5 && Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 0.5
        const labelsFor = button => {
          const walker = document.createTreeWalker(button, NodeFilter.SHOW_TEXT)
          const labelRects = []
          while (walker.nextNode()) {
            const node = walker.currentNode
            if (!node.textContent.trim()) continue
            const range = document.createRange()
            range.selectNodeContents(node)
            for (const box of range.getClientRects()) if (box.width && box.height) labelRects.push({ left: box.left, top: box.top, right: box.right, bottom: box.bottom, width: box.width, height: box.height })
          }
          return labelRects
        }
        const buttons = [...platformRoot.querySelectorAll('button:not([data-testid="new-feature-badge"])')]
        if (buttons.length < 10) failures.push(`Expected platform labels in all picker rows; found ${buttons.length} buttons`)
        const buttonFacts = buttons.map(button => {
          const buttonBox = rect(button)
          const labels = labelsFor(button)
          const icons = [...button.querySelectorAll('svg')].map(rect)
          const text = button.innerText.replace(/\s+/g, ' ').trim()
          const style = getComputedStyle(button)
          if (!text || labels.length !== 1) failures.push(`${text || '(empty label)'} is not rendered as one text line (${labels.length} text fragments)`)
          if (style.whiteSpace !== 'nowrap') failures.push(`${text} computed white-space is ${style.whiteSpace}, expected nowrap`)
          const minimumWidth = button.closest('[data-tour="account-form-platform"]') ? 120 : 112
          const computedMinWidth = Number.parseFloat(style.minWidth)
          if (!Number.isFinite(computedMinWidth) || computedMinWidth < minimumWidth) failures.push(`${text} computed min-width is ${style.minWidth}, expected at least ${minimumWidth}px (${pointerMode} pointer)`)
          if (coarsePointer && buttonBox.height < 44) failures.push(`${text} touch target height is ${buttonBox.height}px, expected at least 44px`)
          if (button.scrollWidth > button.clientWidth + 1) failures.push(`${text} overflows its button (${button.scrollWidth}/${button.clientWidth})`)
          if (labels.some(label => label.left < buttonBox.left - 0.5 || label.right > buttonBox.right + 0.5 || label.top < buttonBox.top - 0.5 || label.bottom > buttonBox.bottom + 0.5)) failures.push(`${text} label falls outside its button bounds`)
          if (icons.some(icon => labels.some(label => overlaps(icon, label)))) failures.push(`${text} icon overlaps or displaces its label`)
          return { text, bounds: buttonBox, labels, icons, scrollWidth: button.scrollWidth, clientWidth: button.clientWidth, whiteSpace: style.whiteSpace, minWidth: style.minWidth }
        })
        for (let left = 0; left < buttonFacts.length; left++) for (let right = left + 1; right < buttonFacts.length; right++) {
          if (overlaps(buttonFacts[left].bounds, buttonFacts[right].bounds)) failures.push(`Platform buttons overlap: ${buttonFacts[left].text} / ${buttonFacts[right].text}`)
        }
        const rowFacts = rows.map(row => {
          const style = getComputedStyle(row)
          const fact = { testId: row.dataset.testid || 'primary-platform-row', bounds: rect(row), flexWrap: style.flexWrap, minWidth: style.minWidth, scrollWidth: row.scrollWidth, clientWidth: row.clientWidth }
          if (style.display !== 'flex' || style.flexWrap !== 'wrap') failures.push(`${fact.testId} lacks the real wrapping flex layout (${style.display}/${style.flexWrap})`)
          if (row.scrollWidth > row.clientWidth + 1) failures.push(`${fact.testId} overflows horizontally (${row.scrollWidth}/${row.clientWidth})`)
          return fact
        })
        const overlay = dialogElement
        const panel = dialogElement.querySelector('.modal-content')
        const body = dialogElement.querySelector('.modal-body')
        const overlayCSS = getComputedStyle(overlay), panelCSS = getComputedStyle(panel), bodyCSS = getComputedStyle(body)
        if (overlayCSS.position !== 'fixed' || overlayCSS.display !== 'flex' || panelCSS.display !== 'flex' || panelCSS.flexDirection !== 'column' || bodyCSS.overflowY !== 'auto') failures.push('Project BaseDialog CSS utilities did not resolve to expected computed styles')
        const panelBounds = rect(panel)
        if (panelBounds.left < -0.5 || panelBounds.right > window.innerWidth + 0.5) failures.push(`Dialog panel exceeds viewport bounds (${panelBounds.left}..${panelBounds.right}/${window.innerWidth})`)
        if (body.scrollWidth > body.clientWidth + 1) failures.push(`Dialog body overflows horizontally (${body.scrollWidth}/${body.clientWidth})`)
        if (platformRoot.scrollWidth > platformRoot.clientWidth + 1) failures.push(`Platform picker overflows horizontally (${platformRoot.scrollWidth}/${platformRoot.clientWidth})`)
        if (rows.some(row => {
          const bounds = rect(row)
          return bounds.left < panelBounds.left - 0.5 || bounds.right > panelBounds.right + 0.5
        })) failures.push('A platform row exceeds the dialog panel bounds')
        return { failures, pointer: pointerMode, coarsePointer, dialog: { overlay: { position: overlayCSS.position, display: overlayCSS.display }, panel: { bounds: panelBounds, display: panelCSS.display, flexDirection: panelCSS.flexDirection, width: panelCSS.width, maxHeight: panelCSS.maxHeight }, body: { overflowY: bodyCSS.overflowY, clientWidth: body.clientWidth, scrollWidth: body.scrollWidth } }, platformPicker: { clientWidth: platformRoot.clientWidth, scrollWidth: platformRoot.scrollWidth }, rows: rowFacts, buttons: buttonFacts }
      }, pointer)
      for (const failure of observation.failures) manifest.behavioralFailures.push({ locale, width, failure })
      delete observation.failures

      observation.pointer = pointer
      const picker = dialog.locator('[data-tour="account-form-platform"]').locator('xpath=..')
      const pickerButtons = picker.locator('button:not([data-testid="new-feature-badge"])')
      const selectionFacts = []
      const count = await pickerButtons.count()
      for (let index = 0; index < count; index++) {
        const target = pickerButtons.nth(index)
        const label = (await target.innerText()).replace(/\s+/g, ' ').trim()
        const isFirst = index === 0
        const fallback = pickerButtons.nth(isFirst ? 1 : 0)
        await fallback.click()
        const beforeClasses = await target.getAttribute('class') || ''
        await target.click()
        const afterClasses = await target.getAttribute('class') || ''
        const pressed = await target.getAttribute('aria-pressed')
        const selected = afterClasses.split(/\s+/).includes('shadow-sm') || pressed === 'true'
        if (!selected) manifest.behavioralFailures.push({ locale, width, pointer, failure: `Clicking platform ${label} did not change its selected state` })
        selectionFacts.push({ label, selected, classesChangedFromReset: beforeClasses !== afterClasses, className: afterClasses, ariaPressed: pressed })
      }
      observation.selections = selectionFacts
      manifest.observations.push({ locale, width, height, ...observation })

      if ((locale === 'zh' && width === 390 && pointer === 'coarse') || (locale === 'en' && width === 1440 && pointer === 'fine')) {
        await pickerButtons.first().click()
        await page.evaluate(async () => {
          await Promise.all(document.getAnimations().filter(animation => animation.effect?.getTiming().iterations !== Infinity).map(animation => animation.finished.catch(() => {})))
        })
        const primaryRow = picker.locator('[data-tour="account-form-platform"]')
        await primaryRow.scrollIntoViewIfNeeded()
        const pickerVisible = await picker.evaluate(element => {
          const body = element.closest('.modal-body')
          if (!body) return false
          const bodyBounds = body.getBoundingClientRect()
          return [...element.querySelectorAll('[data-tour="account-form-platform"], [data-testid="platform-row-cn"]')].every(row => {
            const bounds = row.getBoundingClientRect()
            return bounds.top >= bodyBounds.top && bounds.bottom <= bodyBounds.bottom
          })
        })
        if (!pickerVisible) throw new Error('Primary platform rows are not in view for the evidence screenshot')
        const file = `${mode}-${locale}-${width}.png`
        const path = join(out, file)
        await page.screenshot({ path, fullPage: false, animations: 'disabled' })
        manifest.screenshots.push({ file, locale, viewport: { width, height }, pointer, sha256: createHash('sha256').update(readFileSync(path)).digest('hex') })
      }
      if (runtimeErrors.length) saveManifest()
      await context.tracing.stop()
      await context.close()
      } catch (error) {
        recordRuntimeError('fixture-case-failure', error.stack || error.message)
        let domText = ''
        try {
          domText = scrub(await page.locator('body').innerText({ timeout: 1000 })).slice(0, 4000)
        } catch (domError) {
          domText = `DOM capture failed: ${scrub(domError.message)}`
        }
        const failure = { locale, width, height, pointer, error: scrub(error.stack || error), bodyText: domText }
        const diagnostic = join(out, `${mode}-startup-${locale}-${width}-${pointer}.png`)
        try {
          await page.screenshot({ path: diagnostic, animations: 'disabled', timeout: 5000 })
          failure.screenshot = diagnostic.split(sep).pop()
          failure.screenshotSHA256 = createHash('sha256').update(readFileSync(diagnostic)).digest('hex')
        } catch (screenshotError) {
          failure.screenshotError = scrub(screenshotError.message)
        }
        const trace = join(out, `${mode}-startup-${locale}-${width}-${pointer}-trace.zip`)
        try {
          await context.tracing.stop({ path: trace })
          failure.trace = trace.split(sep).pop()
        } catch (traceError) {
          failure.traceError = scrub(traceError.message)
        }
        manifest.caseFailures.push(failure)
        saveManifest()
        await context.close()
        throw error
      }
    }
  }

  // Chromium error observed in baseline run 49293927623, artifact 16754566448.
  const knownBaselineSVGMessage = `Error: <path> attribute d: Expected arc flag ('0' or '1'), "…43-1.563A6 6 0 1721.75 8.25z".`
  const expectedCases = new Set(['en', 'zh'].flatMap(locale => cases.map(({ width, pointer }) => `${locale}-${width}-${pointer}`)))
  const completedCases = new Set(manifest.observations.map(({ locale, width, pointer }) => `${locale}-${width}-${pointer}`))
  const completeBaselineCapture = manifest.observations.length === 10 && completedCases.size === 10 &&
    [...expectedCases].every(key => completedCases.has(key)) && manifest.caseFailures.length === 0 &&
    manifest.screenshots.length === 2 && ['before-zh-390.png', 'before-en-1440.png'].every(file => manifest.screenshots.some(screenshot => screenshot.file === file))
  const onlyKnownBaselineSVGError = mode === 'before' && completeBaselineCapture && manifest.runtimeErrors.length > 0 &&
    manifest.runtimeErrors.every(record => record.kind === 'console-error' && record.detail === knownBaselineSVGMessage)
  if (onlyKnownBaselineSVGError) {
    manifest.knownBaselineRuntimeIssue = {
      commit: baselineSHA,
      source: 'frontend/src/components/account/CreateAccountModal.vue',
      symbol: 'A6 6 0 1721.75 8.25z',
      observedRun: '49293927623',
      observedArtifact: '16754566448',
      matchingRecords: manifest.runtimeErrors.length
    }
  }
  manifest.outcome = onlyKnownBaselineSVGError
    ? 'captured-with-known-baseline-svg-error'
    : manifest.runtimeErrors.length
      ? (mode === 'before' ? 'captured-with-runtime-errors' : 'failed')
    : manifest.behavioralFailures.length === 0
      ? 'green'
      : (mode === 'before' ? 'captured-with-behavioral-failures' : 'failed')
  saveManifest()
  if (manifest.runtimeErrors.length && !onlyKnownBaselineSVGError) throw new Error(`Fixture/runtime failures: ${JSON.stringify(manifest.runtimeErrors)}`)
  if (mode === 'after' && manifest.behavioralFailures.length) throw new Error(`Candidate UI acceptance failed: ${JSON.stringify(manifest.behavioralFailures)}`)
} catch (error) {
  manifest.outcome = manifest.outcome === 'running' ? 'setup-or-runtime-failure' : manifest.outcome
  manifest.error = error.stack || String(error)
  saveManifest()
  throw error
} finally {
  if (browser) await browser.close()
  await server.close()
}
