import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'

import * as accountApi from '@/api/admin/accounts'
import AccountsView from '../AccountsView.vue'
import UpstreamBillingRateCell from '@/components/account/UpstreamBillingRateCell.vue'
import AccountActionMenu from '@/components/admin/account/AccountActionMenu.vue'

const {
  listAccounts,
  listWithEtag,
  getById,
  getPerformance,
  getBatchTodayStats,
  getManagementCapabilities,
  getBatchUsage,
  getUpstreamBillingProbeSettings,
  getUpstreamBillingRatesWithEtag,
  probeUpstreamBilling,
  getAllProxies,
  getAllGroups,
  refreshCredentials,
  previewUpstreamGroup,
  updateAccount,
  showError,
  showWarning
} = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listWithEtag: vi.fn(),
  getById: vi.fn(),
  getPerformance: vi.fn(),
  getBatchTodayStats: vi.fn(),
  getManagementCapabilities: vi.fn(),
  getBatchUsage: vi.fn(),
  getUpstreamBillingProbeSettings: vi.fn(),
  getUpstreamBillingRatesWithEtag: vi.fn(),
  probeUpstreamBilling: vi.fn(),
  getAllProxies: vi.fn(),
  getAllGroups: vi.fn(),
  refreshCredentials: vi.fn(),
  previewUpstreamGroup: vi.fn(),
  updateAccount: vi.fn(),
  showError: vi.fn(),
  showWarning: vi.fn()
}))

const { routeState, routerReplace } = vi.hoisted(() => ({
  routeState: { query: {} as Record<string, unknown> },
  routerReplace: vi.fn()
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
  useRouter: () => ({ replace: routerReplace })
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      getManagementCapabilities,
      list: listAccounts,
      getById,
      getPerformance,
      listWithEtag,
      getBatchTodayStats,
      getBatchUsage,
      getUpstreamBillingProbeSettings,
      getUpstreamBillingRatesWithEtag,
      probeUpstreamBilling,
      delete: vi.fn(),
      batchClearError: vi.fn(),
      batchRefresh: vi.fn(),
      toggleSchedulable: vi.fn(),
      refreshCredentials,
      previewUpstreamGroup,
      update: updateAccount
    },
    proxies: { getAllWithCount: getAllProxies },
    groups: { getAll: getAllGroups }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showWarning, showSuccess: vi.fn(), showInfo: vi.fn() })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ token: 'test-token', isSimpleMode: false })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

const DataTableStub = defineComponent({
  props: { data: { type: Array, default: () => [] }, loading: Boolean, columns: { type: Array, default: () => [] } },
  emits: ['sort'],
  template: `
    <div>
      <template v-if="!loading"><div v-for="row in data" :key="row.id" :data-account-name="row.name">
        <slot name="cell-name" :row="row" :value="row.name" />
        <slot name="cell-groups" :row="row" />
        <slot name="cell-capacity" :row="row" />
        <slot name="cell-status" :row="row" />
        <slot name="cell-schedulable" :row="row" />
        <slot name="cell-performance" :row="row" />
        <slot name="cell-upstream_billing_rate" :row="row" />
        <slot name="cell-usage" :row="row" />
        <slot name="cell-actions" :row="row" />
      </div></template>
    </div>
  `
})

const AccountGroupsCellStub = defineComponent({
  props: { groups: { type: Array, default: () => [] } },
  template: '<span data-test="account-groups">{{ groups.map(group => group.name).join(",") }}</span>'
})

const EditAccountModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null }, proxies: Array },
  template: '<div data-test="edit-account">{{ show ? account?.name : "" }}</div>'
})

const AccountTestModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null } },
  template: '<div data-test="test-account">{{ show ? account?.name : "" }}</div>'
})

const AccountStatsModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null } },
  template: '<div data-test="stats-account">{{ show ? account?.name : "" }}</div>'
})

import { supplierAccounts } from '@/api/supplierAccounts'
function mountView(stubActionMenu = true, realUsageCell = false, supplier = false) {
  return mount(AccountsView, {
    props: { supplier },
    attachTo: document.body,
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
        DataTable: DataTableStub,
        AccountTableActions: { template: `<div><button data-test="manual-refresh" @click="$emit('refresh')">refresh</button><button data-test="open-create" @click="$emit('create')">create</button><slot name="after" /></div>` },
        AccountTableFilters: true,
        AccountBulkActionsBar: true,
        Pagination: true,
        ConfirmDialog: true,
        AccountActionMenu: stubActionMenu,
        ImportDataModal: true,
        ReAuthAccountModal: true,
        AccountTestModal: AccountTestModalStub,
        AccountStatsModal: AccountStatsModalStub,
        ScheduledTestsPanel: true,
        SyncFromCrsModal: true,
        TempUnschedStatusModal: true,
        ErrorPassthroughRulesModal: true,
        TLSFingerprintProfilesModal: true,
        CreateAccountModal: true,
        EditAccountModal: EditAccountModalStub,
        BulkEditAccountModal: true,
        PlatformTypeBadge: true,
        AccountCapacityCell: false,
        AccountPerformanceCell: true,
        AccountStatusIndicator: !realUsageCell,
        AccountTodayStatsCell: true,
        AccountGroupsCell: AccountGroupsCellStub,
        AccountUsageCell: !realUsageCell,
        UpstreamBillingRateCell: true,
        HelpTooltip: true,
        Icon: true,
        Teleport: stubActionMenu
      }
    }
  })
}

const listRow = {
  id: 42,
  name: 'compact row',
  platform: 'openai',
  type: 'oauth',
  status: 'active',
  schedulable: true,
  concurrency: 2,
  priority: 1,
  group_ids: [7],
  extra: { auto_config_concurrency: { concurrency: 2, successes: 1, required: 20, maximum: 100, step: 1 } },
  credentials: {}
}

const fullAccount = {
  ...listRow,
  groups: [{ id: 7, name: 'codex', platform: 'openai' }],
  account_groups: [{ account_id: 42, group_id: 7 }],
  credentials: { api_key: 'redacted' },
  extra: { detail_only: true }
}

describe('admin AccountsView lite account list', () => {
  beforeEach(() => {
    localStorage.clear()
    routeState.query = {}
    routerReplace.mockReset().mockResolvedValue(undefined)
    listAccounts.mockReset().mockResolvedValue({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })
    listWithEtag.mockReset().mockResolvedValue({ notModified: true, etag: 'compact-etag', data: null })
    getById.mockReset().mockResolvedValue(fullAccount)
    getPerformance.mockReset().mockResolvedValue({})
    getBatchTodayStats.mockReset().mockResolvedValue({ stats: {} })
    getManagementCapabilities.mockReset().mockResolvedValue({ concurrency_upgrade_enabled: false })
    getBatchUsage.mockReset().mockResolvedValue({ usage: { '42': { five_hour: { utilization: 21 }, seven_day: { utilization: 31 } } }, errors: {} })
    getUpstreamBillingProbeSettings.mockReset().mockResolvedValue({ enabled: true })
    getAllProxies.mockReset().mockResolvedValue([])
    getAllGroups.mockReset().mockResolvedValue([{ id: 7, name: 'codex', platform: 'openai' }])
    getUpstreamBillingRatesWithEtag.mockReset().mockResolvedValue({ notModified: true, data: null })
    probeUpstreamBilling.mockReset()
    previewUpstreamGroup.mockReset()
    updateAccount.mockReset()
    refreshCredentials.mockReset()
    showError.mockReset()
    showWarning.mockReset()
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('shows an inline list error and retries without losing the page shell', async () => {
    listAccounts
      .mockRejectedValueOnce(new Error('account service unavailable'))
      .mockResolvedValueOnce({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })

    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toContain('account service unavailable')
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()

    expect(listAccounts).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.find('[data-account-name="compact row"]').exists()).toBe(true)
  })

  it('hydrates list state from the URL and writes pagination changes back', async () => {
    routeState.query = {
      search: 'needle',
      platform: 'openai',
      status: 'active',
      type: 'oauth',
      privacy_mode: 'training_off',
      group: 'ungrouped',
      page: '2',
      page_size: '50',
      sort_by: 'capacity',
      sort_order: 'desc'
    }
    listAccounts.mockResolvedValue({ items: [listRow], total: 51, page: 2, page_size: 50, pages: 2 })

    const wrapper = mountView()
    await flushPromises()

    expect(listAccounts).toHaveBeenCalledWith(
      2,
      50,
      expect.objectContaining({
        search: 'needle', platform: 'openai', status: 'active', type: 'oauth',
        privacy_mode: 'training_off', group: 'ungrouped', sort_by: 'current_concurrency', sort_order: 'desc'
      }),
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )

    wrapper.getComponent({ name: 'Pagination' }).vm.$emit('update:pageSize', 20)
    await flushPromises()
    expect(routerReplace).toHaveBeenCalled()
    expect(routerReplace.mock.lastCall?.[0].query).toMatchObject({
      search: 'needle', platform: 'openai', status: 'active', type: 'oauth',
      privacy_mode: 'training_off', group: 'ungrouped', page_size: '20', sort_by: 'current_concurrency', sort_order: 'desc'
    })
    wrapper.unmount()
  })

  it.each([
    {},
    { rate_limit_reset_at: '2099-01-01T00:00:00Z' },
    { overload_until: '2099-01-01T00:00:00Z' },
    { temp_unschedulable_until: '2099-01-01T00:00:00Z' }
  ])('shows the error and disables scheduling immediately on count query revocation %j', async (previousState) => {
    vi.useFakeTimers()
    listAccounts.mockResolvedValue({ items: [{ ...listRow, ...previousState }], total: 1, page: 1, page_size: 20, pages: 1 })
    const message = 'Token revoked (401)'
    const refresh = vi.spyOn(accountApi, 'refreshOpenAIQuota').mockRejectedValue({
      status: 401, reason: 'OPENAI_QUOTA_UPSTREAM_ERROR', message, metadata: { account_error_id: '42' }
    })
    const wrapper = mountView(true, true)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(wrapper.find('button[title="admin.accounts.schedulableEnabled"]').exists()).toBe(true)
    await wrapper.get('button[title="admin.accounts.openaiQuotaReset.countTooltipLoad"]').trigger('click')
    await flushPromises()

    expect(refresh).toHaveBeenCalledTimes(1)
    expect(refresh).toHaveBeenCalledWith(42)
    expect(wrapper.findComponent({ name: 'AccountUsageCell' }).props('account')).toMatchObject({
      id: 42, status: 'error', schedulable: false, error_message: message
    })
    expect(wrapper.text()).toContain('admin.accounts.needsReauth')
    expect(wrapper.get('.badge-danger').text()).toBe('admin.accounts.status.error')
    expect(wrapper.find('button[title="admin.accounts.schedulableDisabled"]').exists()).toBe(true)
    expect(listAccounts).toHaveBeenCalledTimes(1)
    expect(getById).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('uses supplier offers, detail and confirmed delete without admin reads', async () => {
    const row = { ...listRow, schedulable: false, review_status: 'approved', pricing_status: 'awaiting_acceptance', rate_version: 4, supplier_rate_accepted: false }
    vi.spyOn(supplierAccounts, 'list').mockResolvedValue({ items: [row], total: 1, pages: 1, page: 1, page_size: 20 } as any)
    vi.spyOn(supplierAccounts, 'detail').mockResolvedValue(fullAccount as any)
    vi.spyOn(supplierAccounts, 'proxies').mockResolvedValue([])
    const accept = vi.spyOn(supplierAccounts, 'acceptRate').mockResolvedValue({} as any)
    const remove = vi.spyOn(supplierAccounts, 'remove').mockResolvedValue({} as any)
    const wrapper = mountView(true, false, true)
    await flushPromises()
    const click = async (key: string) => {
      await wrapper.findAll('button').find(button => button.text() === key)!.trigger('click')
      await flushPromises()
    }
    expect(wrapper.text()).toContain('supplierPortal.pendingHint')
    expect(wrapper.get('button[role="switch"]').attributes('disabled')).toBeDefined()
    await click('supplierPortal.acceptRate')
    expect(accept).toHaveBeenCalledWith(expect.objectContaining({ id: 42, rate_version: 4 }))
    await click('common.edit')
    expect(supplierAccounts.detail).toHaveBeenCalledWith(42)
    expect(supplierAccounts.proxies).toHaveBeenCalled()
    await click('common.delete')
    expect(remove).not.toHaveBeenCalled()
    wrapper.getComponent({ name: 'ConfirmDialog' }).vm.$emit('confirm')
    await flushPromises()
    expect(remove).toHaveBeenCalledWith(42)
    for (const read of [listAccounts, getById, getAllGroups, getAllProxies, getPerformance, getBatchTodayStats, getManagementCapabilities]) expect(read).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('refreshes the saved cost after probing even with unchanged snapshot and default sorting', async () => {
    const snapshot = { status: 'ok', data: { effective_rate_multiplier: 0.14 } }
    const row = { ...listRow, type: 'apikey', extra: { cost_multiplier: 0.1, upstream_billing_probe: snapshot } }
    listAccounts.mockResolvedValue({ items: [row], total: 1, page: 1, page_size: 20, pages: 1 })
    probeUpstreamBilling.mockResolvedValue({ account_id: row.id, snapshot })
    getUpstreamBillingRatesWithEtag.mockResolvedValue({ notModified: false, data: {
      items: [{ account_id: row.id, snapshot, cost_multiplier: 0.14 }], total: 1, page: 1, page_size: 20
    } })
    const wrapper = mountView()
    await flushPromises()
    wrapper.findComponent(UpstreamBillingRateCell).vm.$emit('probe')
    await flushPromises()
    expect(probeUpstreamBilling).toHaveBeenCalledWith(row.id)
    expect(getUpstreamBillingRatesWithEtag).toHaveBeenCalled()
    expect(wrapper.findComponent(UpstreamBillingRateCell).props('account').extra?.cost_multiplier).toBe(0.14)
    wrapper.unmount()
  })

  it('refreshes performance evidence every 30 seconds independently of unchanged list ETags', async () => {
    vi.useFakeTimers()
    const wrapper = mountView()
    await flushPromises()
    expect(getPerformance).toHaveBeenCalledWith([42], expect.any(AbortSignal))
    getPerformance.mockClear()
    await vi.advanceTimersByTimeAsync(30_000)
    await flushPromises()
    expect(getPerformance).toHaveBeenCalledTimes(1)
    expect(getPerformance).toHaveBeenCalledWith([42], expect.any(AbortSignal))
    wrapper.unmount()
  })

  it('loads proxies with account counts and passes them to create and edit modals', async () => {
    const proxies = [
      { id: 1, name: 'Unused proxy', account_count: 0 },
      { id: 2, name: 'Shared proxy', account_count: 7 }
    ]
    getAllProxies.mockResolvedValue(proxies)
    const wrapper = mountView()
    await flushPromises()

    expect(getAllProxies).toHaveBeenCalledTimes(1)
    expect(wrapper.findComponent({ name: 'CreateAccountModal' }).props('proxies')).toEqual(proxies)
    expect(wrapper.findComponent(EditAccountModalStub).props('proxies')).toEqual(proxies)
    wrapper.unmount()
  })

  it('reloads proxy account counts each time the create dialog opens and keeps them on failure', async () => {
    const initial = [{ id: 2, name: 'Shared proxy', account_count: 7 }]
    const refreshed = [{ id: 2, name: 'Shared proxy', account_count: 8 }]
    getAllProxies.mockResolvedValueOnce(initial).mockResolvedValueOnce(refreshed).mockRejectedValueOnce(new Error('offline'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountView()
    await flushPromises()
    const createModal = () => wrapper.findComponent({ name: 'CreateAccountModal' })
    expect(createModal().props('proxies')).toEqual(initial)

    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(2)
    expect(createModal().props('proxies')).toEqual(refreshed)

    createModal().vm.$emit('close')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(2)

    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(3)
    expect(createModal().props('proxies')).toEqual(refreshed)
    wrapper.unmount()
  })

  it('applies an older proxy response when a newer refresh fails, but never lets it overwrite a newer one', async () => {
    type ProxyList = Array<{ id: number; name: string; account_count: number }>
    const deferred = () => {
      let resolve!: (value: ProxyList) => void
      let reject!: (reason: Error) => void
      const promise = new Promise<ProxyList>((res, rej) => { resolve = res; reject = rej })
      return { promise, resolve, reject }
    }
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const createModal = (wrapper: ReturnType<typeof mountView>) => wrapper.findComponent({ name: 'CreateAccountModal' })

    // Mount request is slow; the dialog-open request fails first.
    const mountLoad = deferred()
    const openLoad = deferred()
    getAllProxies.mockReturnValueOnce(mountLoad.promise).mockReturnValueOnce(openLoad.promise)
    let wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    openLoad.reject(new Error('offline'))
    await flushPromises()
    mountLoad.resolve([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    await flushPromises()
    expect(createModal(wrapper).props('proxies')).toEqual([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    wrapper.unmount()

    // Mount request is slow; the dialog-open request succeeds first with newer counts.
    const slowMount = deferred()
    const fastOpen = deferred()
    getAllProxies.mockReset().mockReturnValueOnce(slowMount.promise).mockReturnValueOnce(fastOpen.promise)
    wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    fastOpen.resolve([{ id: 1, name: 'Shared proxy', account_count: 4 }])
    await flushPromises()
    slowMount.resolve([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    await flushPromises()
    expect(createModal(wrapper).props('proxies')).toEqual([{ id: 1, name: 'Shared proxy', account_count: 4 }])
    wrapper.unmount()
  })

  it('refreshes proxy account counts after accounts are created while the dialog stays open', async () => {
    const before = [{ id: 2, name: 'Shared proxy', account_count: 7 }]
    const after = [{ id: 2, name: 'Shared proxy', account_count: 9 }]
    getAllProxies.mockResolvedValueOnce(before).mockResolvedValueOnce(before).mockResolvedValueOnce(after)
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    const createModal = wrapper.findComponent({ name: 'CreateAccountModal' })
    expect(createModal.props('proxies')).toEqual(before)

    createModal.vm.$emit('created')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(3)
    expect(createModal.props('proxies')).toEqual(after)
    wrapper.unmount()
  })

  it('syncs the selected row without clearing notes missing from the upstream', async () => {
    const account = { ...listRow, type: 'apikey', notes: 'local notes' }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    const guard = { source: 'synthetic-source', name: account.name, notes: account.notes }
    previewUpstreamGroup.mockResolvedValueOnce({}).mockResolvedValueOnce({ name: 'New group', upstream_group_guard: guard })
    updateAccount.mockReset().mockResolvedValue({ ...account, name: 'New group' })
    const wrapper = mountView()
    await flushPromises()
    const sync = wrapper.get('button[aria-label="admin.accounts.upstreamBilling.saveGroup"]')
    await sync.trigger('click')
    await flushPromises()
    expect(updateAccount).not.toHaveBeenCalled()
    await sync.trigger('click')
    await flushPromises()
    expect(previewUpstreamGroup).toHaveBeenLastCalledWith({ account_id: account.id })
    expect(updateAccount).toHaveBeenCalledWith(account.id, { name: 'New group', upstream_group_guard: guard })
    expect(wrapper.find('[data-account-name="New group"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('clears a cached concurrency count on explicit null and retains it only for omitted edit fields', async () => {
    const account = { ...listRow, current_concurrency: 2 }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    const displayed = () => wrapper.findComponent(UpstreamBillingRateCell).props('account').current_concurrency
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', { ...account, current_concurrency: undefined })
    await flushPromises()
    expect(displayed()).toBe(2)
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', { ...account, current_concurrency: null })
    await flushPromises()
    expect(displayed()).toBeNull()
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', { ...account, current_concurrency: 0 })
    await flushPromises()
    expect(displayed()).toBe(0)
    wrapper.unmount()
  })

  it.each([
    { label: 'name', edit: { name: 'Manual name' }, expected: { notes: 'Remote notes' } },
    { label: 'notes', edit: { notes: 'Manual notes' }, expected: { name: 'Remote name' } },
    { label: 'both text fields', edit: { name: 'Manual name', notes: 'Manual notes' }, expected: null },
    { label: 'credentials', edit: { credentials: { api_key: 'synthetic-replacement' } }, expected: null },
    { label: 'URL', edit: { credentials: { base_url: 'https://different.example/v1' } }, expected: null },
    { label: 'protocol URL', edit: { credentials: { api_base_urls: { chat_completions: 'https://different.example/v1' } } }, expected: null },
    { label: 'proxy', edit: { proxy_id: 9 }, expected: null },
    { label: 'platform', edit: { platform: 'gemini' }, expected: null },
    { label: 'unrelated priority', edit: { priority: 8 }, expected: { name: 'Remote name', notes: 'Remote notes' } },
    { label: 'unchanged', edit: {}, expected: { name: 'Remote name', notes: 'Remote notes' } }
  ])('protects a completed $label edit from a delayed group preview', async ({ edit, expected }) => {
    const account = { ...listRow, type: 'apikey', notes: 'Local notes' }
    const guard = { source: 'synthetic-source', name: account.name, notes: account.notes }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    let resolvePreview!: (fields: Record<string, unknown>) => void
    previewUpstreamGroup.mockReturnValue(new Promise(resolve => { resolvePreview = resolve }))
    const current = { ...account, ...edit }
    updateAccount.mockImplementation(async (_id, fields) => ({ ...current, ...fields }))
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('button[aria-label="admin.accounts.upstreamBilling.saveGroup"]').trigger('click')
    // The real view's editor event replaces the list row, reproducing the stale reference.
    wrapper.findComponent(EditAccountModalStub).vm.$emit('updated', current)
    await flushPromises()
    resolvePreview({ name: 'Remote name', notes: 'Remote notes', upstream_group_guard: guard })
    await flushPromises()
    if (expected) {
      expect(updateAccount).toHaveBeenCalledTimes(1)
      expect(updateAccount).toHaveBeenCalledWith(account.id, { ...expected, upstream_group_guard: guard })
    } else {
      expect(updateAccount).not.toHaveBeenCalled()
    }
    const displayed = wrapper.findComponent(UpstreamBillingRateCell).props('account')
    expect(displayed.name).toBe(expected?.name ?? current.name)
    expect(displayed.notes).toBe(expected?.notes ?? current.notes)
    expect(displayed.priority).toBe(current.priority)
    wrapper.unmount()
  })

  it.each(['preview failure', 'patch conflict', 'missing guard', 'unmounted'])('keeps local text on %s', async (scenario) => {
    const account = { ...listRow, type: 'apikey', notes: 'Local notes' }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    let resolvePreview!: (fields: Record<string, unknown>) => void
    let rejectPreview!: (error: Error) => void
    previewUpstreamGroup.mockReturnValue(new Promise((resolve, reject) => { resolvePreview = resolve; rejectPreview = reject }))
    updateAccount.mockRejectedValue({ response: { status: 409, data: { message: 'Account changed' } } })
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('button[aria-label="admin.accounts.upstreamBilling.saveGroup"]').trigger('click')
    if (scenario === 'unmounted') wrapper.unmount()
    if (scenario === 'preview failure') rejectPreview(new Error('Preview failed'))
    else resolvePreview({ name: 'Remote name', ...(scenario === 'missing guard' ? {} : {
      upstream_group_guard: { source: 'synthetic-source', name: account.name, notes: account.notes }
    }) })
    await flushPromises()
    if (scenario === 'patch conflict') expect(updateAccount).toHaveBeenCalledTimes(1)
    else expect(updateAccount).not.toHaveBeenCalled()
    if (scenario !== 'unmounted') {
      expect(wrapper.findComponent(UpstreamBillingRateCell).props('account').name).toBe(account.name)
      expect(showError).toHaveBeenCalled()
      expect(wrapper.get('button[aria-label="admin.accounts.upstreamBilling.saveGroup"]').attributes('disabled')).toBeUndefined()
      wrapper.unmount()
    }
  })

  it.each([
    ['anthropic', 'oauth'], ['anthropic', 'setup-token'], ['gemini', 'oauth']
  ])('updates %s %s usage on auto-refresh without force or unrelated probes', async (platform, type) => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    vi.spyOn(window, 'matchMedia').mockImplementation(() => ({
      matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn()
    }) as unknown as MediaQueryList)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const account = { ...listRow, platform, type }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView(true, true)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(1)
    expect(getBatchUsage).toHaveBeenCalledWith([42], false)

    const next = { ...account, extra: { session_window_utilization: 0.44, passive_usage_7d_utilization: 0.54 }, last_used_at: platform === 'gemini' ? '2026-11-16T10:00:00Z' : null }
    getBatchUsage.mockResolvedValue({ usage: { '42': { five_hour: { utilization: 44 }, seven_day: { utilization: 54 } } }, errors: {} })
    listWithEtag.mockResolvedValue({ notModified: false, etag: 'new', data: { items: [next], total: 1, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    expect(getBatchUsage).toHaveBeenLastCalledWith([42], false)
    const cell = wrapper.findComponent({ name: 'AccountUsageCell' })
    expect(cell.props('account').last_used_at).toBe(next.last_used_at)
    expect(cell.props('batchedUsage').seven_day.utilization).toBe(54)
    cell.props('requestBatchedUsage')(cell.props('account'))
    await vi.advanceTimersByTimeAsync(1)
    expect(getBatchUsage).toHaveBeenCalledTimes(2)

    listWithEtag.mockResolvedValue({ notModified: false, etag: 'unrelated', data: { items: [{ ...next, updated_at: 'new', current_concurrency: 2, extra: { ...next.extra, unrelated: true } }], total: 1, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('refreshes OpenAI OAuth usage on auto-refresh without force and isolates forced batch calls', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    vi.spyOn(window, 'matchMedia').mockImplementation(() => ({
      matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn()
    }) as unknown as MediaQueryList)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))

    const acc1 = {
      ...listRow,
      id: 42,
      platform: 'openai',
      type: 'oauth',
      extra: { codex_usage_updated_at: '2026-12-24T00:00:00Z', codex_5h_used_percent: 10 }
    }
    const acc2 = {
      ...listRow,
      id: 43,
      name: 'second row',
      platform: 'openai',
      type: 'oauth',
      extra: { codex_usage_updated_at: '2026-12-24T00:00:00Z', codex_5h_used_percent: 20 }
    }
    listAccounts.mockResolvedValue({ items: [acc1, acc2], total: 2, page: 1, page_size: 20, pages: 1 })
    getBatchUsage.mockResolvedValue({
      usage: {
        '42': { five_hour: { utilization: 10 }, seven_day: { utilization: 15 } },
        '43': { five_hour: { utilization: 20 }, seven_day: { utilization: 25 } }
      },
      errors: {}
    })

    const wrapper = mountView(true, true)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(1)
    expect(getBatchUsage).toHaveBeenCalledWith([42, 43], false)

    // Auto-refresh sees codex_usage_updated_at change on acc1 -> must refetch with force=false, not force=true
    const nextAcc1 = {
      ...acc1,
      updated_at: '2026-12-24T00:05:00Z',
      extra: { codex_usage_updated_at: '2026-12-24T00:05:00Z', codex_5h_used_percent: 35 }
    }
    getBatchUsage.mockResolvedValue({
      usage: { '42': { five_hour: { utilization: 35 }, seven_day: { utilization: 40 } } },
      errors: {}
    })
    listWithEtag.mockResolvedValue({ notModified: false, etag: 'v2', data: { items: [nextAcc1, acc2], total: 2, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    expect(getBatchUsage).toHaveBeenLastCalledWith([42], false)

    // Mixing a normal and a forced request in the same tick must NOT promote the normal account to force=true
    getBatchUsage.mockClear()
    const cells = wrapper.findAllComponents({ name: 'AccountUsageCell' })
    const queueFn = cells[0].props('requestBatchedUsage') as (account: any, options?: { force?: boolean }) => void
    const changedAcc1 = { ...nextAcc1, last_used_at: '2026-12-24T00:06:00Z' }
    queueFn(changedAcc1)
    queueFn(acc2, { force: true })
    // Queueing acc2 again without force in the same tick keeps it deduplicated in the forced batch
    queueFn(acc2)
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()

    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    expect(getBatchUsage).toHaveBeenCalledWith([42], false)
    expect(getBatchUsage).toHaveBeenCalledWith([43], true)
    wrapper.unmount()
  })

  it('keeps lite=1 on the initial list request', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(listAccounts).toHaveBeenCalledWith(
      1,
      20,
      expect.objectContaining({ lite: '1' }),
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    wrapper.unmount()
  })

  it('sorts capacity by current concurrency and resets the page while retaining filters', async () => {
    localStorage.setItem('account-filter-values', JSON.stringify({ platform: 'openai', status: 'active' }))
    listAccounts.mockResolvedValue({ items: [listRow], total: 60, page: 1, page_size: 20, pages: 3 })
    const wrapper = mountView()
    await flushPromises()
    const table = wrapper.getComponent(DataTableStub)
    expect(table.props('columns')).toContainEqual(expect.objectContaining({ key: 'capacity', sortable: true }))

    wrapper.getComponent({ name: 'Pagination' }).vm.$emit('update:page', 2)
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[0]).toBe(2)
    table.vm.$emit('sort', 'capacity', 'desc')
    await flushPromises()
    expect(listAccounts).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({
      sort_by: 'current_concurrency', sort_order: 'desc', platform: 'openai', status: 'active', lite: '1'
    }), expect.objectContaining({ signal: expect.any(AbortSignal) }))
    table.vm.$emit('sort', 'capacity', 'asc')
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ sort_by: 'current_concurrency', sort_order: 'asc' })
    wrapper.unmount()
  })

  it('refreshes concurrency counts together with order after a billing probe', async () => {
    localStorage.setItem('account-table-sort', JSON.stringify({ key: 'capacity', order: 'desc' }))
    const leader = { ...listRow, id: 99, current_concurrency: 9, concurrency: 100 }
    const follower = { ...listRow, current_concurrency: 2 }
    listAccounts.mockResolvedValue({ items: [leader, follower], total: 2, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView()
    await flushPromises()
    const refreshed = [{ ...follower, current_concurrency: 10 }, { ...leader, current_concurrency: 1 }]
    listAccounts.mockResolvedValue({ items: refreshed, total: 2, page: 1, page_size: 20, pages: 1 })
    getUpstreamBillingRatesWithEtag.mockResolvedValue({ notModified: false, data: {
      items: [{ account_id: 42, snapshot: null }, { account_id: 99, snapshot: null }],
      total: 2, page: 1, page_size: 20
    } })
    probeUpstreamBilling.mockResolvedValue({ account_id: 42, snapshot: { status: 'ok', data: { effective_rate_multiplier: 0.14 } } })
    wrapper.findAllComponents(UpstreamBillingRateCell)[1].vm.$emit('probe')
    await flushPromises()
    expect(listAccounts).toHaveBeenCalledTimes(2)
    expect(wrapper.getComponent(DataTableStub).props('data')).toEqual(refreshed)
    wrapper.unmount()
  })

  it('restores capacity sorting and uses server order on automatic refresh across page boundaries', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    localStorage.setItem('account-table-sort', JSON.stringify({ key: 'capacity', order: 'desc' }))
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const refreshed = { ...listRow, id: 99, name: 'refreshed leader', current_concurrency: 9, concurrency: 100 }
    listWithEtag.mockResolvedValue({ notModified: false, etag: 'fresh-concurrency', data: {
      items: [refreshed], total: 1, page: 1, page_size: 20, pages: 1
    } })
    const wrapper = mountView()
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2]).toMatchObject({ sort_by: 'current_concurrency', sort_order: 'desc' })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(listWithEtag).toHaveBeenCalledWith(1, 20, expect.objectContaining({
      sort_by: 'current_concurrency', sort_order: 'desc', lite: '1'
    }), expect.objectContaining({ etag: null }))
    expect(wrapper.getComponent(DataTableStub).props('data')).toEqual([refreshed])
    wrapper.unmount()
  })

  it('ignores an older automatic refresh after capacity sort changes', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    let completeRefresh!: (value: unknown) => void
    listWithEtag.mockImplementation(() => new Promise(resolve => { completeRefresh = resolve }))
    const wrapper = mountView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(6000)
    const sortedRow = { ...listRow, id: 99, name: 'new sort leader' }
    listAccounts.mockResolvedValue({ items: [sortedRow], total: 1, page: 1, page_size: 20, pages: 1 })
    wrapper.getComponent(DataTableStub).vm.$emit('sort', 'capacity', 'desc')
    await flushPromises()
    completeRefresh({ notModified: false, etag: 'old-sort', data: {
      items: [listRow], total: 1, page: 1, page_size: 20, pages: 1
    } })
    await flushPromises()
    expect(wrapper.getComponent(DataTableStub).props('data')).toEqual([sortedRow])
    wrapper.unmount()
  })

  it('hides stored upgrade progress until the global switch is enabled', async () => {
    let resolveCapabilities!: (value: { concurrency_upgrade_enabled: boolean }) => void
    getManagementCapabilities.mockReturnValueOnce(new Promise(resolve => { resolveCapabilities = resolve }))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('progress').exists()).toBe(false)

    resolveCapabilities({ concurrency_upgrade_enabled: true })
    await flushPromises()
    expect(wrapper.get('progress').attributes()).toMatchObject({ value: '1', max: '20' })
    wrapper.unmount()
  })

  it.each([false, undefined])('hides historical progress when the upgrade flag is %s', async enabled => {
    getManagementCapabilities.mockResolvedValue({ concurrency_upgrade_enabled: enabled })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('progress').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('autoConfig.tier')
    expect(wrapper.text()).not.toContain('autoConfig.progress')
    wrapper.unmount()
  })

  it('hides upgrade progress after disabling even when the account ETag is unchanged', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    getManagementCapabilities.mockResolvedValue({ concurrency_upgrade_enabled: true })
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('progress').exists()).toBe(true)

    getManagementCapabilities.mockResolvedValue({ concurrency_upgrade_enabled: false })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(listWithEtag).toHaveBeenCalled()
    expect(wrapper.find('progress').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('autoConfig.tier')
    wrapper.unmount()
  })

  it('hides upgrade progress if the switch cannot be read', async () => {
    getManagementCapabilities.mockRejectedValue(new Error('settings unavailable'))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.find('[data-account-name]').exists()).toBe(true)
    expect(wrapper.find('progress').exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps existing rows mounted and busy while a manual list refresh is pending', async () => {
    const wrapper = mountView()
    await flushPromises()
    const row = wrapper.get('[data-account-name="compact row"]').element
    let finish: (value: unknown) => void = () => {}
    listAccounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.getComponent(DataTableStub).props('loading')).toBe(false)
    expect(wrapper.get('[data-account-name="compact row"]').element).toBe(row)
    expect(wrapper.find('[aria-busy="true"]').attributes()).toHaveProperty('inert')
    finish({ items: [{ ...listRow, name: 'updated row' }], total: 1, page: 1, page_size: 20, pages: 1 })
    await flushPromises()
    expect(wrapper.get('[data-account-name="updated row"]').element).toBe(row)
    expect(wrapper.find('[aria-busy="true"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('still shows initial loading when no rows are available', async () => {
    let finish: (value: unknown) => void = () => {}
    listAccounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.getComponent(DataTableStub).props('loading')).toBe(true)
    finish({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })
    await flushPromises()
    wrapper.unmount()
  })

  it('maps group_ids through the group catalog for the table cell', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-test="account-groups"]').text()).toBe('codex')
    wrapper.unmount()
  })

  it('keeps the action menu open during internal scrolling but closes it on table scrolling', async () => {
    const wrapper = mountView(false)
    await flushPromises()

    const trigger = wrapper.findAll('button').find(button => button.text() === 'common.more')!
    await trigger.trigger('click')
    const menu = new DOMWrapper(document.body.querySelector('.action-menu-content')!)
    menu.element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(true)

    menu.get('button').element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(true)

    wrapper.getComponent(DataTableStub).element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(false)
    wrapper.unmount()
  })

  it('keeps lite=1 on automatic ETag refreshes', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const wrapper = mountView()
    await flushPromises()

    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()

    expect(listWithEtag).toHaveBeenCalledWith(
      1,
      20,
      expect.objectContaining({ lite: '1' }),
      expect.objectContaining({ etag: null })
    )
    wrapper.unmount()
  })

  it('loads the full account by id before opening edit, test, and stats actions', async () => {
    const wrapper = mountView()
    await flushPromises()

    const editButton = wrapper.findAll('button').find(button => button.text().includes('common.edit'))
    expect(editButton).toBeTruthy()
    await editButton!.trigger('click')
    await flushPromises()
    expect(getById).toHaveBeenCalledWith(42)
    expect(wrapper.get('[data-test="edit-account"]').text()).toBe('compact row')

    const menu = wrapper.findComponent(AccountActionMenu)
    menu.vm.$emit('test', listRow)
    await flushPromises()
    expect(getById).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-test="test-account"]').text()).toBe('compact row')

    menu.vm.$emit('stats', listRow)
    await flushPromises()
    expect(getById).toHaveBeenCalledTimes(3)
    expect(wrapper.get('[data-test="stats-account"]').text()).toBe('compact row')
    wrapper.unmount()
  })

  it('shows the warning and patches the account after a partial Antigravity refresh', async () => {
    refreshCredentials.mockResolvedValue({
      account: { ...fullAccount, name: 'refreshed account' },
      message: 'Token refreshed, but project_id is temporarily unavailable',
      warning: 'missing_project_id_temporary'
    })
    const wrapper = mountView(false)
    await flushPromises()

    wrapper.findComponent(AccountActionMenu).vm.$emit('refresh-token', listRow)
    await flushPromises()

    expect(refreshCredentials).toHaveBeenCalledWith(42)
    expect(wrapper.get('[data-account-name]').attributes('data-account-name')).toBe('refreshed account')
    expect(showWarning).toHaveBeenCalledWith('Token refreshed, but project_id is temporarily unavailable')
    wrapper.unmount()
  })

  it('shows an error and keeps the modal closed when detail loading fails', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    getById.mockRejectedValueOnce(new Error('detail failed'))
    const wrapper = mountView()
    await flushPromises()

    const editButton = wrapper.findAll('button').find(button => button.text().includes('common.edit'))
    await editButton!.trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('detail failed')
    expect(wrapper.get('[data-test="edit-account"]').text()).toBe('')
    consoleError.mockRestore()
    wrapper.unmount()
  })
})
