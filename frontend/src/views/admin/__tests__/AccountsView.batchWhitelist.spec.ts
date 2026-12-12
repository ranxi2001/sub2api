import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { DOMWrapper, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { AxiosHeaders, type AxiosAdapter } from 'axios'
import AccountsView from '../AccountsView.vue'
import BulkEditAccountModal from '@/components/account/BulkEditAccountModal.vue'
import AccountBulkActionsBar from '@/components/admin/account/AccountBulkActionsBar.vue'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { i18n, loadLocaleMessages } from '@/i18n'
import type { AccountListItem, User } from '@/types'

// The page, selection, modal, queue, status, stores and API client are real.
// Only transport and unrelated rendering are replaced; this is not DB evidence.
const originalAdapter = apiClient.defaults.adapter
const rows = [41, 42, 43, 82].map(id => ({
  id, name: `Fixture ${id}`, platform: 'anthropic', type: 'apikey', status: 'active',
  schedulable: true, concurrency: 2, priority: 1, rate_multiplier: 1,
  group_ids: [], credentials: {}, extra: {}, proxy_id: null,
  created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z'
} as AccountListItem))
let view: VueWrapper | undefined
let calls: number[]
let releases: Map<number, (result: object) => void>
let unexpected: string[]
const pageDOM = () => new DOMWrapper(document.body)
const status = () => pageDOM().get('[data-testid="batch-upstream-status"]')
const saved = (id: number) => ({ models: [`fixture-${id}`], applied: true, changed: true })

const backend: AxiosAdapter = async config => {
  let data: unknown
  const sync = /^\/admin\/accounts\/(\d+)\/models\/sync-upstream$/.exec(config.url ?? '')
  if (sync && config.method === 'post') {
    const id = Number(sync[1])
    expect(JSON.parse(config.data)).toEqual({ apply: true, whitelist_only: true })
    calls.push(id)
    data = await new Promise<object>(resolve => releases.set(id, resolve))
  } else {
    switch (config.url) {
      case '/admin/accounts': data = { items: rows, total: 4, page: 1, page_size: 20, pages: 1 }; break
      case '/admin/accounts/management-capabilities': data = { concurrency_upgrade_enabled: false }; break
      case '/admin/ops/settings/metric-thresholds': data = {}; break
      case '/admin/accounts/upstream-billing-probe/settings': data = { enabled: false }; break
      case '/admin/proxies/all':
      case '/admin/groups/all':
      case '/admin/tls-fingerprint-profiles': data = []; break
      case '/admin/accounts/today-stats/batch': data = { stats: {} }; break
      case '/admin/accounts/performance': data = {}; break
      case '/admin/accounts/upstream-billing-rates': data = { items: [], total: 0 }; break
      default: unexpected.push(`${config.method} ${config.url}`); throw Error('Unexpected fixture request')
    }
  }
  return { config, data: { code: 0, data }, status: 200, statusText: 'OK', headers: new AxiosHeaders() }
}

async function mountPage() {
  const pinia = createPinia()
  useAuthStore(pinia).user = { id: 17, role: 'admin' } as User
  view = mount(AccountsView, {
    attachTo: document.body,
    global: {
      plugins: [pinia, i18n],
      stubs: {
        AppLayout: { template: '<main><slot /></main>' },
        DataTable: {
          props: ['data'],
          template: '<div><div v-for="row in data" :key="row.id" :data-account-id="row.id"><slot name="cell-select" :row="row" /></div></div>'
        },
        AccountTableFilters: true, AccountTableActions: true, AccountActionMenu: true,
        CreateAccountModal: true, EditAccountModal: true, SyncFromCrsModal: true,
        TempUnschedStatusModal: true, ImportDataModal: true, ReAuthAccountModal: true,
        AccountTestModal: true, AccountStatsModal: true, IQTestModal: true,
        ScheduledTestsPanel: true, ErrorPassthroughRulesModal: true,
        TLSFingerprintProfilesModal: true, NewAPIUpstreamConfigDialog: true,
        BulkExport2FADialog: true, TotpStepUpDialog: true, transition: false
      }
    }
  })
  await flushPromises()
  for (const id of [41, 42, 43]) await view.get(`[data-account-id="${id}"] input`).setValue(true)
  const toolbar = view.getComponent(AccountBulkActionsBar)
  await toolbar.findAll('button').find(button => button.text() === i18n.global.t('admin.accounts.bulkActions.edit'))!.trigger('click')
  await pageDOM().get('[data-testid="batch-upstream-start"]').trigger('click')
  await flushPromises()
  expect(calls).toEqual([41, 42])
  await pageDOM().get('button[aria-label="Close modal"]').trigger('click')
  await flushPromises()
  expect(view.getComponent(BulkEditAccountModal).props('show')).toBe(false)
  for (const id of [41, 42, 43]) await view.get(`[data-account-id="${id}"] input`).setValue(false)
  await view.get('[data-account-id="82"] input').setValue(true)
  expect(toolbar.props('selectedIds')).toEqual([82])
  // The actual teleport destination is in the parent page, outside any dialog.
  expect(status().element.closest('main')).not.toBeNull()
  expect(status().element.closest('[role="dialog"]')).toBeNull()
  await status().get('summary').trigger('click')
  expect(status().get<HTMLDetailsElement>('details').element.open).toBe(true)
}

beforeEach(async () => {
  localStorage.clear()
  localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: false }))
  localStorage.setItem('account-hidden-columns', JSON.stringify(['usage', 'today_stats', 'proxy', 'notes', 'scheduler_score']))
  calls = []
  releases = new Map()
  unexpected = []
  apiClient.defaults.adapter = backend
  await loadLocaleMessages('en')
  i18n.global.locale.value = 'en'
})
afterEach(() => {
  view?.unmount()
  view = undefined
  apiClient.defaults.adapter = originalAdapter
  document.body.innerHTML = ''
  expect(unexpected).toEqual([])
})

describe('AccountsView closed batch status', () => {
  it('continues the frozen batch and exposes failures and failed-only retry after changing selection', async () => {
    await mountPage()
    expect(status().get('[role="status"]').text()).toContain('Waiting: 1')
    expect(status().find('[data-sync-account="82"]').exists()).toBe(false)
    releases.get(41)!(saved(41))
    await flushPromises()
    expect(calls).toEqual([41, 42, 43])
    releases.get(42)!({ models: [], skipped: 'empty' })
    releases.get(43)!(saved(43))
    await flushPromises()
    expect(status().get('[data-sync-account="42"]').text()).toContain('The upstream catalog was empty')
    expect(status().get('[role="status"]').text()).toContain('Failed: 1')
    await status().get('[data-testid="batch-upstream-status-retry"]').trigger('click')
    await flushPromises()
    expect(calls).toEqual([41, 42, 43, 42])
    releases.get(42)!(saved(42))
    await flushPromises()
    expect(status().get('[data-sync-account="42"]').text()).toContain('Saved')
    expect(status().find('[data-testid="batch-upstream-status-retry"]').exists()).toBe(false)
  })

  it('stops queued accounts explicitly from the closed-modal results', async () => {
    await mountPage()
    await status().get('[data-testid="batch-upstream-status-stop"]').trigger('click')
    expect(status().get('[data-sync-account="43"]').text()).toContain('Not started')
    releases.get(41)!(saved(41))
    releases.get(42)!(saved(42))
    await flushPromises()
    expect(calls).toEqual([41, 42])
    expect(status().get('[data-sync-account="41"]').text()).toContain('Saved')
  })

  it.each(['administrator', 'navigation'])('discards late results and queued work after %s changes', async change => {
    await mountPage()
    const app = useAppStore()
    if (change === 'administrator') useAuthStore().user = { id: 18, role: 'admin' } as User
    else { view!.unmount(); view = undefined }
    await flushPromises()
    expect(pageDOM().find('[data-testid="batch-upstream-status"]').exists()).toBe(false)
    releases.get(41)!(saved(41))
    releases.get(42)!(saved(42))
    await flushPromises()
    expect(calls).toEqual([41, 42])
    expect(app.toasts).toEqual([])
    expect(pageDOM().find('[data-testid="batch-upstream-status"]').exists()).toBe(false)
  })
})
