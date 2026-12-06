// Offline regression evidence from the actual UsersView, DataTable and balance dialog.
import assert from 'node:assert/strict'
import fs from 'node:fs/promises'
import { execFileSync } from 'node:child_process'
import { createRequire } from 'node:module'
import os from 'node:os'
import path from 'node:path'
import { pathToFileURL } from 'node:url'

assert.equal(process.env.CI, 'true', 'Run this evidence capture in CI')
const headRoot = process.cwd()
const head = execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim()
const base = process.env.ADMIN_USERS_ASYNC_BASE
assert.match(base || '', /^[a-f0-9]{40}$/)
const output = path.join(process.env.USER_LIVE_LOAD_EVIDENCE, 'async-users')
await fs.mkdir(output, { recursive: true })
const deps = path.join(headRoot, 'frontend')
const requireDeps = createRequire(path.join(deps, 'package.json'))
const { createServer } = requireDeps('vite')
const vueModule = requireDeps('@vitejs/plugin-vue')
const vue = vueModule.default || vueModule
const tailwind = requireDeps('tailwindcss')
const autoprefixer = requireDeps('autoprefixer')
const requireBrowser = createRequire(path.join(process.env.PLAYWRIGHT_ROOT, 'package.json'))
const { chromium } = requireBrowser('playwright')
const browser = await chromium.launch({ headless: true })
const beforeRoot = await fs.mkdtemp(path.join(os.tmpdir(), 'users-async-before-'))
execFileSync('git', ['worktree', 'add', '--detach', beforeRoot, base])
const evidence = { base, head, synthetic: true, realPayments: 0, externalRequests: [], checks: [] }

async function capture(root, label) {
  const frontend = path.join(root, 'frontend')
  if (root !== headRoot) await fs.symlink(path.join(deps, 'node_modules'), path.join(frontend, 'node_modules'), 'dir')
  const cacheDir = await fs.mkdtemp(path.join(os.tmpdir(), 'users-async-vite-'))
  const { default: theme } = await import(pathToFileURL(path.join(frontend, 'tailwind.config.js')))
  const prefix = 'virtual:users-async/'
  const modules = {
    api: `
      const row = { id: 101, username: 'Demo user', email: 'demo@example.test', role: 'user', status: 'active', balance: 5,
        concurrency: 10, rpm_limit: 60, current_rpm: null, concurrency_available: false, allowed_groups: [],
        created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', notes: '',
        live_usage: { concurrency: { value: null, sampled_at: null, stale: false }, rpm: { value: null, sampled_at: null, stale: false }, refreshing: true } };
      const state = window.usersAsync = { listCalls: 0, metricsCalls: 0, payments: [], pending: [] };
      const page = value => ({items:[{...row, balance:value}], total:1, pages:1, page:1, page_size:20});
      export const adminAPI = {
        users: {
          list: async () => { state.listCalls++; if(state.listCalls === 1) {
            if(new URLSearchParams(location.search).has('error')) throw new Error('Mock list unavailable');
            return page(row.balance);
          } return new Promise((resolve,reject) => state.pending.push({ resolve: value => resolve(page(value)), reject })); },
          getLiveUsage: () => { state.metricsCalls++; return new Promise(() => {}); },
          updateBalance: async (id, amount, operation, notes) => { state.payments.push({id,amount,operation,notes}); row.balance = 12.75; return {...row}; }
        },
        groups: { getAll: async () => [], getAllIncludingInactive: async () => [] },
        dashboard: { getBatchUsersUsage: async () => ({stats:{}}) },
        userAttributes: { listEnabledDefinitions: () => new Promise(() => {}), getBatchUserAttributes: async () => ({attributes:{}}) }
      };`,
    auth: `export const useAuthStore = () => ({ user: { id: 41, role: 'admin' }, isAdmin: true });`,
    app: `export const useAppStore = () => ({ showError: () => {}, showSuccess: () => {} });`,
    layout: `import { h } from 'vue'; export default { setup(_, { slots }) { return () => h('main', { class: 'min-h-screen bg-gray-50 p-4 text-gray-900 dark:bg-dark-950 dark:text-gray-100' }, slots.default?.()); } };`,
    dialog: `export default { render: () => null };`,
    entry: `import {createApp,h} from 'vue'; import {createPinia} from 'pinia'; import {createI18n} from 'vue-i18n';
      import Users from '/src/views/admin/UsersView.vue'; import zh from '/src/i18n/locales/zh/index.ts'; import '/src/style.css';
      createApp({render:()=>h(Users)}).use(createPinia()).use(createI18n({legacy:false,locale:'zh',messages:{zh}})).mount('#app');`
  }
  const virtual = { name: 'users-async-fixture', enforce: 'pre',
    resolveId: id => id.startsWith(prefix) ? `\0${id}` : null,
    load: id => id.startsWith(`\0${prefix}`) ? modules[id.slice(prefix.length + 1)] : null,
    configureServer(vite) { vite.middlewares.use(async(req,res,next) => {
      if(new URL(req.url, 'http://127.0.0.1').pathname !== '/') return next()
      res.setHeader('Content-Type','text/html')
      res.end(await vite.transformIndexHtml(req.url, `<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"></head><body><div id="app"></div><script type="module">import '${prefix}entry'</script></body></html>`))
    }) }
  }
  const alias = (find,name) => ({find,replacement:`${prefix}${name}`})
  const server = await createServer({root:frontend,configFile:false,cacheDir,plugins:[virtual,vue()],
    define:{__INTLIFY_JIT_COMPILATION__:true},
    resolve:{dedupe:['vue','pinia','vue-i18n'],alias:[alias(/^@\/api\/admin$/,'api'),alias('@/stores/auth','auth'),alias('@/stores/app','app'),
      alias('@/components/layout/AppLayout.vue','layout'),
      alias(/^@\/components\/(admin\/user\/(?!UserBalanceModal\.vue$).*Modal|user\/UserAttributesConfigModal)\.vue$/,'dialog'),
      {find:'@',replacement:path.join(frontend,'src')}]},
    css:{postcss:{plugins:[tailwind({...theme,content:[path.join(frontend,'src/**/*.{vue,ts}'),{raw:modules.layout,extension:'js'}]}),autoprefixer()]}},
    server:{host:'127.0.0.1',port:4199,strictPort:true,fs:{allow:[root,headRoot,cacheDir]}}
  })
  let context
  try {
    await server.listen()
    context = await browser.newContext({viewport:{width:1440,height:1000}})
    await context.addInitScript(() => {
      localStorage.setItem('user-column-settings-version','3')
      localStorage.setItem('user-hidden-columns',JSON.stringify(['notes','groups','subscriptions','usage','concurrency','balance_platform_quota',
        'usage_anthropic','usage_openai','usage_gemini','usage_antigravity','last_active_at','last_used_at','created_at']))
    })
    const page = await context.newPage()
    const errors = []
    page.on('pageerror',error=>errors.push(error.message))
    await page.route('**/*',route => {
      const url = new URL(route.request().url())
      if(url.hostname !== '127.0.0.1' || url.pathname.startsWith('/api/')) {
        evidence.externalRequests.push(url.origin+url.pathname); return route.abort()
      }
      return route.continue()
    })
    const snap = async name => page.screenshot({path:path.join(output,`${label}-${name}.png`),fullPage:true,animations:'disabled'})
    await page.goto('http://127.0.0.1:4199/',{waitUntil:'networkidle'})
    if(label === 'before') {
      await page.getByText('暂无用户',{exact:true}).waitFor()
      assert.equal(await page.evaluate(()=>window.usersAsync.listCalls),0)
      await snap('attribute-pending')
      evidence.checks.push('base: pending attributes prevent the first user request')
    } else {
      await page.getByText('demo@example.test',{exact:true}).waitFor()
      assert.equal(await page.evaluate(()=>window.usersAsync.listCalls),1)
      assert.equal(await page.evaluate(()=>window.usersAsync.metricsCalls),1)
      await snap('attribute-and-metrics-pending')
      await page.locator('button[title="刷新"]').click()
      await page.locator('[role="status"]').waitFor()
      await snap('refresh-retains-rows')
      await page.locator('button[title="充值"]').click()
      await page.locator('#balance-form').waitFor()
      await snap('deposit-available')
      await page.locator('#balance-form input[type="number"]').fill('8')
      await page.locator('button[form="balance-form"]').click()
      await page.waitForFunction(()=>window.usersAsync.pending.length===2)
      await page.locator('#balance-form').waitFor({state:'detached'})
      await page.getByText('$12.75',{exact:true}).waitFor()
      await page.evaluate(()=>window.usersAsync.pending[0].resolve(5))
      await page.waitForTimeout(100)
      assert.equal(await page.getByText('$12.75',{exact:true}).count(),1)
      assert.equal(await page.evaluate(()=>window.usersAsync.payments.length),1)
      await snap('committed-balance')
      await page.evaluate(()=>window.usersAsync.pending[1].reject(new Error('Mock refresh unavailable')))
      await page.locator('[role="alert"]').waitFor()
      await snap('refresh-error-retains-balance')
      await page.setViewportSize({width:390,height:1000})
      await page.evaluate(()=>document.documentElement.classList.add('dark'))
      await page.getByText('$12.75',{exact:true}).waitFor()
      await snap('mobile-dark')
      evidence.checks.push('head: attributes and metrics do not block rows', 'head: refresh retains rows and deposit dialog',
        'head: server balance survives late pre-deposit response', 'head: refresh errors retain balance', 'head: mobile dark layout')
      await page.goto('http://127.0.0.1:4199/?error',{waitUntil:'networkidle'})
      await page.locator('[role="alert"]').waitFor()
      assert.equal(await page.getByText('暂无用户',{exact:true}).count(),0)
      assert.equal(await page.getByText('暂无数据',{exact:true}).count(),0)
      await snap('initial-error')
      await page.locator('[role="alert"] button').click()
      await page.waitForFunction(()=>window.usersAsync.pending.length===1)
      await page.evaluate(()=>window.usersAsync.pending[0].resolve(5))
      await page.getByText('demo@example.test',{exact:true}).waitFor()
      assert.equal(await page.locator('[role="alert"]').count(),0)
      evidence.checks.push('head: initial failure distinguishes empty state and supports retry')
    }
    assert.deepEqual(errors,[])
  } finally {
    await context?.close(); await server.close()
    await fs.rm(cacheDir,{recursive:true,force:true})
  }
}
try {
  await capture(beforeRoot,'before')
  await capture(headRoot,'after')
  assert.deepEqual(evidence.externalRequests,[])
  await fs.writeFile(path.join(output,'verification.json'),JSON.stringify(evidence,null,2))
} finally {
  await browser.close()
  execFileSync('git',['worktree','remove','--force',beforeRoot])
}
