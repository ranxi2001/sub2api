import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'

import type { AdminUser, UserAttributeDefinition } from '@/types'
import UsersView from '../UsersView.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'

enableAutoUnmount(afterEach)

const {
  listUsers,
  getLiveUsage,
  updateBalance,
  toggleStatus,
  deleteUser,
  showError,
  showSuccess,
  getAllGroups,
  getBatchUsersUsage,
  listEnabledDefinitions,
  getBatchUserAttributes
} = vi.hoisted(() => ({
  listUsers: vi.fn(),
  getLiveUsage: vi.fn(),
  updateBalance: vi.fn(),
  toggleStatus: vi.fn(),
  deleteUser: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
  getAllGroups: vi.fn(),
  getBatchUsersUsage: vi.fn(),
  listEnabledDefinitions: vi.fn(),
  getBatchUserAttributes: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    users: {
      list: listUsers,
      getLiveUsage,
      updateBalance,
      toggleStatus,
      delete: deleteUser
    },
    groups: {
      getAll: getAllGroups
    },
    dashboard: {
      getBatchUsersUsage
    },
    userAttributes: {
      listEnabledDefinitions,
      getBatchUserAttributes
    }
  }
}))

const reviewSettings = vi.hoisted(() => ({ isAdmin: true, teams_enabled: true }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAdmin: reviewSettings.isAdmin, user: { id: 1 } }) }))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    cachedPublicSettings: reviewSettings,
    showError,
    showSuccess
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: { count?: number }) =>
        params?.count === undefined ? key : `${key}:${params.count}`
    })
  }
})

const createAdminUser = (overrides: Partial<AdminUser> = {}): AdminUser => ({
  id: 42,
  username: 'scoped-user',
  email: 'scoped@example.com',
  role: 'user',
  balance: 0,
  concurrency: 1,
  status: 'active',
  allowed_groups: [],
  balance_notify_enabled: false,
  balance_notify_threshold: null,
  balance_notify_extra_emails: [],
  created_at: '2026-04-17T00:00:00Z',
  updated_at: '2026-04-17T00:00:00Z',
  notes: '',
  last_active_at: '2026-04-16T02:00:00Z',
  last_used_at: '2026-04-17T02:00:00Z',
  current_concurrency: 0,
  ...overrides
})

const DataTableStub = {
  props: ['columns', 'data', 'selectedKeys', 'loading'],
  emits: ['sort', 'update:selectedKeys'],
  template: `
    <div>
      <div data-test="loading">{{ loading }}</div>
      <div data-test="columns">{{ columns.map(col => col.key).join(',') }}</div>
      <div data-test="row-order">{{ data.map(row => row.email).join(',') }}</div>
      <div data-test="row-state">{{ data.map(row => [row.id, row.status, row.current_concurrency].join(':')).join(',') }}</div>
      <div data-test="selected-keys">{{ (selectedKeys || []).join(',') }}</div>
      <button data-test="sort-last-used" @click="$emit('sort', 'last_used_at', 'desc')">sort</button>
      <button
        v-for="row in data"
        :key="'select-' + row.id"
        :data-test="'select-' + row.id"
        @click="$emit('update:selectedKeys', Array.from(new Set([...(selectedKeys || []), row.id])))"
      >
        select
      </button>
      <template v-for="col in columns" :key="col.key">
        <slot :name="'header-' + col.key" :column="col" />
      </template>
      <div v-for="row in data" :key="row.id">
        <slot name="cell-last_used_at" :value="row.last_used_at" :row="row" />
        <div :data-test="'actions-' + row.id"><slot name="cell-actions" :row="row" /></div>
        <div :data-test="'live-' + row.id"><slot name="cell-live_usage" :row="row" /></div>
        <div :data-test="'concurrency-' + row.id"><slot name="cell-concurrency" :row="row" /></div>
        <div :data-test="'balance-' + row.id"><slot name="cell-balance" :row="row" :value="row.balance" /></div>
      </div>
    </div>
  `
}

const PaginationStub = {
  emits: ['update:page'],
  template: '<button data-test="next-page" @click="$emit(\'update:page\', 2)">next</button>'
}

const BulkEditUserModalStub = {
  props: ['show', 'selectedIds'],
  emits: ['close', 'success'],
  template: `
    <div v-if="show" data-test="bulk-modal">
      <span data-test="bulk-modal-ids">{{ selectedIds.join(',') }}</span>
      <button data-test="bulk-success" @click="$emit('success', selectedIds.length)">success</button>
    </div>
  `
}

const mountBulkDeleteView = (realLiveTable = false, realBalanceModal = false) => mount(UsersView, {
  global: {
    stubs: {
      AppLayout: { template: '<div><slot /></div>' },
      TablePageLayout: {
        template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
      },
      DataTable: realLiveTable ? false : DataTableStub,
      Pagination: PaginationStub,
      ConfirmDialog: {
        props: ['show', 'message'],
        emits: ['confirm', 'cancel'],
        template: `<div v-if="show" data-test="delete-dialog">
          <span>{{ message }}</span>
          <button data-test="confirm-delete" @click="$emit('confirm')">confirm</button>
          <button data-test="cancel-delete" @click="$emit('cancel')">cancel</button>
        </div>`
      },
      EmptyState: { props: ['title'], template: '<div data-test="empty-state">{{ title }}</div>' },
      GroupBadge: true,
      Select: true,
      UserAttributesConfigModal: true,
      UserConcurrencyCell: false,
      UserCreateModal: true,
      UserEditModal: true,
      BulkEditUserModal: true,
      UserPlatformQuotaModal: true,
      UserApiKeysModal: true,
      UserAllowedGroupsModal: true,
      UserAutoCreditModal: { props: ['show', 'user'], template: '<div v-if="show" data-test="credit-dialog">{{ user.id }}</div>' },
      NewFeatureBadge: realLiveTable ? false : { props: ['noticeId'], template: '<span :data-notice="noticeId" />' },
      UserBalanceModal: !realBalanceModal,
      BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
      UserBalanceHistoryModal: true,
      TeamDepositReviewModal: { props: ['user'], template: '<div data-test="review-dialog">{{ user.id }}</div>' },
      GroupReplaceModal: true,
      Icon: true,
      Teleport: true
    }
  }
})

const getToggleStatusButton = (wrapper: ReturnType<typeof mountBulkDeleteView>, id: number) => {
  const button = wrapper
    .get(`[data-test="actions-${id}"]`)
    .findAll('button')
    .find((candidate) => /admin\.users\.(disable|enable)$/.test(candidate.text()))
  if (!button) throw new Error(`toggle status button not found for user ${id}`)
  return button
}

describe('admin UsersView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    reviewSettings.isAdmin = true
    reviewSettings.teams_enabled = true
    vi.useRealTimers()
    localStorage.clear()

    listUsers.mockReset()
    getLiveUsage.mockReset().mockResolvedValue({ snapshots: {} })
    updateBalance.mockReset()
    toggleStatus.mockReset()
    deleteUser.mockReset()
    showError.mockReset()
    showSuccess.mockReset()
    getAllGroups.mockReset()
    getBatchUsersUsage.mockReset()
    listEnabledDefinitions.mockReset()
    getBatchUserAttributes.mockReset()

    listUsers.mockResolvedValue({
      items: [createAdminUser()],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1
    })
    getAllGroups.mockResolvedValue([])
    getBatchUsersUsage.mockResolvedValue({ stats: {} })
    listEnabledDefinitions.mockResolvedValue([])
    getBatchUserAttributes.mockResolvedValue({ attributes: {} })
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it.each([[true, true], [true, false], [false, true]])('limits wallet review to an admin with teams enabled (admin=%s, teams=%s)', async (admin, enabled) => {
    reviewSettings.isAdmin = admin
    reviewSettings.teams_enabled = enabled
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    const trigger = wrapper.find('[data-test="actions-42"] .action-menu-trigger')
    if (admin) expect(trigger.exists()).toBe(true)
    if (trigger.exists()) await trigger.trigger('click')
    const review = wrapper.findAll('.action-menu-content button').find(b => b.text().includes('teams.billing.holdReview.title'))
    expect(!!review).toBe(admin && enabled)
    if (review) {
      await review.trigger('click')
      expect(wrapper.get('[data-test="review-dialog"]').text()).toBe('42')
      expect(wrapper.find('.action-menu-content').exists()).toBe(false)
    }
  })

  it('dismisses the deposit review notice for the signed-in admin without opening the wallet', async () => {
    const notices = useNewFeatureNoticeStore()
    notices.dismiss(1, NEW_FEATURE_NOTICES.userLiveLoad)
    const openMenu = async () => {
      const wrapper = mountBulkDeleteView(true)
      await flushPromises()
      await wrapper.get('.action-menu-trigger').trigger('click')
      return wrapper
    }
    const wrapper = await openMenu()
    const badge = '.action-menu-content [data-testid="new-feature-badge"]'
    await wrapper.get(badge).trigger('click')
    expect(wrapper.find(badge).exists()).toBe(false)
    expect(wrapper.find('[data-test="review-dialog"]').exists()).toBe(false)
    expect(wrapper.get('.action-menu-content').text()).toContain('teams.billing.holdReview.title')
    expect(notices.isDismissed(1, NEW_FEATURE_NOTICES.teamDepositReview)).toBe(true)
    expect(notices.isDismissed(42, NEW_FEATURE_NOTICES.teamDepositReview)).toBe(false)
    wrapper.unmount()
    setActivePinia(createPinia())
    const reloaded = await openMenu()
    expect(reloaded.find(badge).exists()).toBe(false)
    expect(reloaded.get('.action-menu-content').text()).toContain('teams.billing.holdReview.title')
  })

  it.each([true, false])('uses the real DataTable and shared notice on desktop=%s', async (desktop) => {
    const media = window.matchMedia('(min-width: 768px)')
    vi.spyOn(window, 'matchMedia').mockReturnValue({ ...media, matches: desktop })
    listUsers.mockResolvedValue({ items: [createAdminUser(), createAdminUser({ id: 43 })], total: 2, pages: 1 })
    const notices = useNewFeatureNoticeStore()
    notices.dismiss(1, NEW_FEATURE_NOTICES.vipAutoCredit)
    const wrapper = mountBulkDeleteView(true)
    await flushPromises()
    const badges = wrapper.findAllComponents({ name: 'NewFeatureBadge' })
      .filter(badge => badge.props('noticeId') === NEW_FEATURE_NOTICES.userLiveLoad)
    expect(badges.length).toBe(desktop ? 3 : 2) // desktop also mounts CSS-hidden cell badges
    expect(wrapper.find('thead').exists()).toBe(desktop)
    expect(badges[0].find('button').exists()).toBe(true)
    await badges[0].get('button').trigger('click')
    expect(badges.every(badge => !badge.find('button').exists())).toBe(true)
    wrapper.unmount()
    setActivePinia(createPinia())
    expect(useNewFeatureNoticeStore().isDismissed(1, NEW_FEATURE_NOTICES.userLiveLoad)).toBe(true)
    const reloaded = mountBulkDeleteView(true)
    await flushPromises()
    expect(reloaded.findAllComponents({ name: 'NewFeatureBadge' })
      .filter(badge => badge.props('noticeId') === NEW_FEATURE_NOTICES.userLiveLoad)
      .every(badge => !badge.find('button').exists())).toBe(true)
  })

  // The focused remote workflow supplies actual Go handler JSON. Ordinary unit
  // runs retain the existing synthetic fixtures; they do not claim this seam.
  const contractDir = process.env.USER_LIVE_LOAD_CONTRACT_DIR
  if (contractDir) {
    const contracts = readdirSync(contractDir).filter(name => name.endsWith('.json'))
    it.each(contracts)('renders actual handler serialization: %s', async (name) => {
      const payload = JSON.parse(readFileSync(join(contractDir, name), 'utf8'))
      const sampledAt = payload.data.items[0]?.live_usage?.concurrency?.sampled_at
      if (sampledAt) { vi.useFakeTimers(); vi.setSystemTime(new Date(sampledAt)) }
      listUsers.mockResolvedValue(payload.data)
      const wrapper = mountBulkDeleteView(true)
      await flushPromises()
      const cell = wrapper.getComponent({ name: 'UserLiveUsageCell' })
      const available = name === 'real-zero.json' || name === 'active.json'
      expect(cell.findComponent({ name: 'UserConcurrencyCell' }).exists()).toBe(available)
      if (!available) expect(cell.text()).toContain('—')
      else expect(cell.text()).toMatch(name === 'active.json' ? /3\s*\/\s*∞/ : /0\s*\/\s*∞/)
    })
  }

  it('shows the limiter column by default and distinguishes missing RPM from zero', async () => {
    listUsers.mockResolvedValueOnce({ items: [createAdminUser({ current_rpm: 0, rpm_limit: 60 })], total: 1, pages: 1 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(wrapper.get('[data-test="columns"]').text()).toContain('live_usage')
    expect(wrapper.get('[data-test="live-42"]').text()).toContain('0 / 60')
    expect(wrapper.find('[data-notice="user-live-load-initial-announcement"]').exists()).toBe(true)
  })

  it.each([
    { current_concurrency: 0, concurrency_available: false, current_rpm: null },
    { current_concurrency: undefined, concurrency_available: undefined, current_rpm: undefined }
  ])('shows unavailable metrics without keeping the table loading: %j', async (metrics) => {
    listUsers.mockResolvedValueOnce({ items: [createAdminUser(metrics)], total: 1, pages: 1 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('scoped@example.com')
    expect(wrapper.get('[data-test="loading"]').text()).toBe('false')
    expect(wrapper.get('[data-test="concurrency-42"]').text()).toBe('—')
    expect(wrapper.get('[data-test="live-42"]').text()).toContain('— / ∞')
    expect(wrapper.get('[data-test="live-42"]').findComponent({ name: 'UserConcurrencyCell' }).exists()).toBe(false)
    expect(showError).not.toHaveBeenCalled()
  })

  it('recovers from unavailable metrics and preserves measured zero and legacy responses', async () => {
    listUsers.mockResolvedValueOnce({
      items: [createAdminUser({ concurrency_available: false, current_rpm: null })], total: 1, pages: 1
    })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(wrapper.get('[data-test="concurrency-42"]').text()).toBe('—')
    for (const availability of [true, undefined]) {
      listUsers.mockResolvedValueOnce({
        items: [createAdminUser({ concurrency_available: availability, current_rpm: 0, rpm_limit: 60 })], total: 1, pages: 1
      })
      await wrapper.get('[data-test="sort-last-used"]').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-test="concurrency-42"]').findComponent({ name: 'UserConcurrencyCell' }).props('current')).toBe(0)
      expect(wrapper.get('[data-test="live-42"]').text()).toContain('0 / 60')
      expect(wrapper.get('[data-test="loading"]').text()).toBe('false')
    }
  })

  it('ends loading and shows list failures, then permits recovery', async () => {
    let rejectList!: (reason: Error) => void
    listUsers.mockImplementationOnce(() => new Promise((_, reject) => { rejectList = reject }))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(wrapper.get('[data-test="loading"]').text()).toBe('true')
    rejectList(new Error('list unavailable'))
    await flushPromises()
    expect(wrapper.get('[data-test="loading"]').text()).toBe('false')
    expect(showError).toHaveBeenCalledWith('list unavailable')
    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('scoped@example.com')
    expect(wrapper.get('[data-test="loading"]').text()).toBe('false')
  })

  it('loads users and preserves saved filters while attribute definitions are pending', async () => {
    listEnabledDefinitions.mockReturnValue(new Promise(() => {}))
    getLiveUsage.mockReturnValue(new Promise(() => {}))
    localStorage.setItem('user-filter-values', JSON.stringify({ role: 'user', attributes: { 7: 'finance' } }))
    const wrapper = mountBulkDeleteView(true, true)
    await flushPromises()
    expect(listUsers).toHaveBeenCalledWith(1, expect.any(Number), expect.objectContaining({
      role: 'user', attributes: { 7: 'finance' }
    }), expect.any(Object))
    expect(wrapper.text()).toContain('scoped@example.com')
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(false)
    await wrapper.get('button[title="admin.users.deposit"]').trigger('click')
    expect(wrapper.find('form#balance-form').exists()).toBe(true)
  })

  it('loads late attribute values for the current page without reloading users', async () => {
    let finish!: (definitions: UserAttributeDefinition[]) => void
    listEnabledDefinitions.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    listUsers.mockResolvedValueOnce({ items: [createAdminUser({ id: 99 })], total: 1, pages: 1 })
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    finish([{ id: 7, name: 'Department', type: 'text', enabled: true } as UserAttributeDefinition])
    await flushPromises()
    expect(getBatchUserAttributes).toHaveBeenCalledTimes(1)
    expect(getBatchUserAttributes).toHaveBeenCalledWith([99])
    expect(listUsers).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-test="columns"]').text()).toContain('attr_7')
  })

  it('does not restart work when attribute definitions finish after unmount', async () => {
    let finish!: (definitions: UserAttributeDefinition[]) => void
    listEnabledDefinitions.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    wrapper.unmount()
    finish([{ id: 7, name: 'Department', type: 'text', enabled: true } as UserAttributeDefinition])
    await flushPromises()
    expect(getBatchUserAttributes).not.toHaveBeenCalled()
    expect(listUsers).toHaveBeenCalledTimes(1)
  })

  it('shows a persistent retry state instead of claiming there are no users', async () => {
    listUsers.mockRejectedValueOnce(new Error('list unavailable'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountBulkDeleteView(true)
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('list unavailable')
    expect(wrapper.find('[data-test="empty-state"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('empty.noData')
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('scoped@example.com')
  })

  it('keeps real rows and deposit actions available during a slow or failed refresh', async () => {
    const wrapper = mountBulkDeleteView(true, true)
    await flushPromises()
    let reject!: (error: Error) => void
    listUsers.mockReturnValueOnce(new Promise((_, fail) => { reject = fail }))
    await wrapper.get('button[title="common.refresh"]').trigger('click')
    expect(wrapper.get('[role="status"]').text()).toContain('admin.users.refreshingList')
    expect(wrapper.text()).toContain('scoped@example.com')
    expect(wrapper.find('.animate-pulse').exists()).toBe(false)
    await wrapper.get('button[title="admin.users.deposit"]').trigger('click')
    expect(wrapper.find('form#balance-form').exists()).toBe(true)
    vi.spyOn(console, 'error').mockImplementation(() => {})
    reject(new Error('refresh unavailable'))
    await flushPromises()
    expect(wrapper.text()).toContain('scoped@example.com')
    expect(wrapper.get('[role="alert"]').text()).toContain('refresh unavailable')
  })

  it('applies the committed balance while metrics hang and discards a pre-deposit list response', async () => {
    getLiveUsage.mockReturnValue(new Promise(() => {}))
    const wrapper = mountBulkDeleteView(true, true)
    await flushPromises()
    let finishOld!: (response: unknown) => void
    listUsers.mockReturnValueOnce(new Promise(resolve => { finishOld = resolve }))
    await wrapper.get('button[title="common.refresh"]').trigger('click')
    const oldSignal = listUsers.mock.calls[1][3].signal as AbortSignal
    await wrapper.get('button[title="admin.users.deposit"]').trigger('click')
    await wrapper.get('input[type="number"]').setValue('10')
    // Authoritative balance may include another in-flight charge; do not add locally.
    updateBalance.mockResolvedValueOnce(createAdminUser({ balance: 9.75 }))
    listUsers.mockReturnValueOnce(new Promise(() => {}))
    await wrapper.get('form#balance-form').trigger('submit')
    await flushPromises()
    expect(updateBalance).toHaveBeenCalledOnce()
    expect(updateBalance).toHaveBeenCalledWith(42, 10, 'add', '')
    expect(oldSignal.aborted).toBe(true)
    expect(wrapper.findAll('button').some(button => button.text() === '$9.75')).toBe(true)
    finishOld({ items: [createAdminUser({ balance: 0 })], total: 1, pages: 1 })
    await flushPromises()
    expect(wrapper.findAll('button').some(button => button.text() === '$9.75')).toBe(true)
    expect(wrapper.find('form#balance-form').exists()).toBe(false)
    expect(wrapper.find('.animate-pulse').exists()).toBe(false)
  })

  it('renders the base list while secondary usage data is still pending', async () => {
    vi.useFakeTimers()
    // Usage is opt-in; keep the other default-hidden columns hidden.
    localStorage.setItem('user-column-settings-version', '3')
    localStorage.setItem('user-hidden-columns', JSON.stringify([
      'notes', 'groups', 'subscriptions', 'concurrency',
      'usage_anthropic', 'usage_openai', 'usage_gemini', 'usage_antigravity',
      'balance_platform_quota'
    ]))
    getBatchUsersUsage.mockImplementationOnce(() => new Promise(() => {}))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(wrapper.get('[data-test="columns"]').text().split(',')).toContain('usage')
    await vi.advanceTimersByTimeAsync(50)
    expect(getBatchUsersUsage).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="loading"]').text()).toBe('false')
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('scoped@example.com')
    expect(showError).not.toHaveBeenCalled()
  })

  it.each(['success', 'failure'])('ignores a superseded list %s while keeping the current request loading', async (outcome) => {
    let finishOld!: (data: unknown) => void
    let failOld!: (reason: Error) => void
    let finishNew!: (data: unknown) => void
    listUsers.mockImplementationOnce(() => new Promise((resolve, reject) => {
      finishOld = resolve
      failOld = reject
    }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    const oldSignal = listUsers.mock.calls[0][3].signal as AbortSignal
    listUsers.mockImplementationOnce(() => new Promise(resolve => { finishNew = resolve }))
    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    expect(oldSignal.aborted).toBe(true)
    if (outcome === 'success') finishOld({ items: [createAdminUser({ email: 'stale@example.test' })], total: 1, pages: 1 })
    else failOld(new Error('late failure from cancelled request'))
    await flushPromises()
    expect(wrapper.get('[data-test="loading"]').text()).toBe('true')
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('')
    expect(showError).not.toHaveBeenCalled()
    finishNew({ items: [createAdminUser()], total: 1, pages: 1 })
    await flushPromises()
    expect(wrapper.get('[data-test="loading"]').text()).toBe('false')
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('scoped@example.com')
    const currentSignal = listUsers.mock.calls[1][3].signal as AbortSignal
    wrapper.unmount()
    expect(currentSignal.aborted).toBe(true)
  })

  it('refreshes only metrics and pauses for hidden pages or columns', async () => {
    vi.useFakeTimers()
    const hiddenSpy = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(getLiveUsage).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(5_000)
    expect(getLiveUsage).toHaveBeenCalledTimes(2)
    expect(listUsers).toHaveBeenCalledTimes(1)
    hiddenSpy.mockReturnValue(true)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getLiveUsage).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    hiddenSpy.mockReturnValue(false)
    localStorage.setItem('user-hidden-columns', JSON.stringify(['live_usage', 'concurrency']))
    const hidden = mountBulkDeleteView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getLiveUsage).toHaveBeenCalledTimes(2)
    hidden.unmount()
  })

  it.each(['live_usage', 'concurrency'])('keeps polling when only %s is hidden', async (column) => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    localStorage.setItem('user-column-settings-version', '3')
    localStorage.setItem('user-hidden-columns', JSON.stringify([column]))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(getLiveUsage).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(5_000)
    expect(getLiveUsage).toHaveBeenCalledTimes(2)
    expect(listUsers).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('keeps the real table visible while metrics hang and avoids overlapping polls', async () => {
    vi.useFakeTimers()
    getLiveUsage.mockReturnValue(new Promise(() => {}))
    const wrapper = mountBulkDeleteView(true)
    await flushPromises()
    expect(wrapper.text()).toContain('scoped@example.com')
    expect(wrapper.find('.animate-pulse').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(getLiveUsage).toHaveBeenCalledTimes(1)
    expect(listUsers).toHaveBeenCalledTimes(1)
    const signal = getLiveUsage.mock.calls[0][1] as AbortSignal
    wrapper.unmount()
    expect(signal.aborted).toBe(true)
  })

  it('ignores an old metrics response after the list reloads', async () => {
    let finish!: (value: unknown) => void
    getLiveUsage.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    listUsers.mockResolvedValueOnce({ items: [createAdminUser({ id: 99, email: 'new@example.test' })], total: 1, pages: 1 })
    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()
    finish({ snapshots: { 42: { concurrency: { value: 777 }, rpm: { value: 777 } } } })
    await flushPromises()
    expect(wrapper.get('[data-test="row-order"]').text()).toContain('new@example.test')
    expect(wrapper.get('[data-test="row-state"]').text()).not.toContain('777')
  })

  it('keeps user management available when metrics fail', async () => {
    getLiveUsage.mockRejectedValue(new Error('timeout'))
    const wrapper = mountBulkDeleteView(true)
    await flushPromises()
    expect(wrapper.text()).toContain('scoped@example.com')
    expect(wrapper.find('.animate-pulse').exists()).toBe(false)
    expect(showError).not.toHaveBeenCalled()
  })

  it('cancels bulk deletion without deleting or clearing selected users', async () => {
    const wrapper = mountBulkDeleteView()
    await flushPromises()

    expect(wrapper.find('[data-test="bulk-delete-users"]').exists()).toBe(false)
    await wrapper.get('[data-test="select-42"]').trigger('click')
    await wrapper.get('[data-test="bulk-delete-users"]').trigger('click')
    expect(wrapper.get('[data-test="delete-dialog"]').text()).toContain('admin.users.bulkDelete.confirm:1')
    expect(deleteUser).not.toHaveBeenCalled()

    await wrapper.get('[data-test="cancel-delete"]').trigger('click')
    expect(wrapper.find('[data-test="delete-dialog"]').exists()).toBe(false)
    expect(deleteUser).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('42')
    wrapper.unmount()
  })

  it.each([
    { failedIds: [], remaining: '', deleted: 2 },
    { failedIds: [43], remaining: '43', deleted: 1 },
    { failedIds: [42, 43], remaining: '42,43', deleted: 0 }
  ])('deletes across pages and retains failures: $remaining', async ({ failedIds, remaining, deleted }) => {
    listUsers.mockImplementation(async (page: number) => ({
      items: [createAdminUser({ id: page === 2 ? 43 : 42 })],
      total: 2, page, page_size: 20, pages: 2
    }))
    deleteUser.mockImplementation(async (id: number) => {
      if (failedIds.includes(id)) throw new Error('Cannot delete user')
    })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await wrapper.get('[data-test="select-42"]').trigger('click')
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="select-43"]').trigger('click')
    await wrapper.get('[data-test="bulk-delete-users"]').trigger('click')
    expect(deleteUser).not.toHaveBeenCalled()

    await wrapper.get('[data-test="confirm-delete"]').trigger('click')
    await flushPromises()

    expect(deleteUser.mock.calls).toEqual([[42], [43]])
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe(remaining)
    expect(wrapper.find('[data-test="delete-dialog"]').exists()).toBe(false)
    if (deleted) {
      expect(showSuccess).toHaveBeenCalledWith(`admin.users.bulkDelete.success:${deleted}`)
      expect(listUsers.mock.lastCall?.[0]).toBe(1)
    } else {
      expect(showSuccess).not.toHaveBeenCalled()
    }
    if (failedIds.length) expect(showError).toHaveBeenCalledWith(`admin.users.bulkDelete.failed:${failedIds.length}`)
    else expect(showError).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('deletes the confirmed selection while preserving users selected during deletion', async () => {
    listUsers.mockResolvedValue({
      items: [createAdminUser({ id: 42 }), createAdminUser({ id: 43 })],
      total: 2, page: 1, page_size: 20, pages: 1
    })
    let finishDelete!: () => void
    deleteUser.mockImplementation(() => new Promise<void>(resolve => { finishDelete = resolve }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await wrapper.get('[data-test="select-42"]').trigger('click')
    await wrapper.get('[data-test="bulk-delete-users"]').trigger('click')
    await wrapper.get('[data-test="confirm-delete"]').trigger('click')
    expect(wrapper.get('[data-test="bulk-delete-users"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-test="select-43"]').trigger('click')
    finishDelete()
    await flushPromises()

    expect(deleteUser.mock.calls).toEqual([[42]])
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('43')
    wrapper.unmount()
  })

  it('updates only the toggled row in place without reloading the list', async () => {
    listUsers.mockResolvedValue({
      items: [createAdminUser({ id: 42, current_concurrency: 3 }), createAdminUser({ id: 43 })],
      total: 2, page: 1, page_size: 20, pages: 1
    })
    toggleStatus.mockResolvedValue(
      createAdminUser({ id: 42, status: 'disabled', current_concurrency: undefined })
    )
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(wrapper.get('[data-test="row-state"]').text()).toBe('42:active:3,43:active:0')

    await getToggleStatusButton(wrapper, 42).trigger('click')
    await flushPromises()

    expect(toggleStatus.mock.calls).toEqual([[42, 'disabled']])
    expect(listUsers).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="row-state"]').text()).toBe('42:disabled:3,43:active:0')
    expect(getToggleStatusButton(wrapper, 42).text()).toBe('admin.users.enable')
    expect(showSuccess).toHaveBeenCalledWith('admin.users.userDisabled')
    wrapper.unmount()
  })

  it('keeps the row untouched when toggling status fails', async () => {
    toggleStatus.mockRejectedValue(new Error('boom'))
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountBulkDeleteView()
    await flushPromises()

    await getToggleStatusButton(wrapper, 42).trigger('click')
    await flushPromises()

    expect(listUsers).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="row-state"]').text()).toBe('42:active:0')
    expect(showError).toHaveBeenCalledWith('admin.users.failedToToggle')
    expect(showSuccess).not.toHaveBeenCalled()
    errorSpy.mockRestore()
    wrapper.unmount()
  })

  it('reloads the list when a list request is in flight as the toggle resolves', async () => {
    let finishToggle!: (user: AdminUser) => void
    toggleStatus.mockImplementation(() => new Promise<AdminUser>(resolve => { finishToggle = resolve }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()

    await getToggleStatusButton(wrapper, 42).trigger('click')
    listUsers.mockImplementationOnce(() => new Promise(() => {}))
    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenCalledTimes(2)

    listUsers.mockResolvedValue({
      items: [createAdminUser({ status: 'disabled' })],
      total: 1, page: 1, page_size: 20, pages: 1
    })
    finishToggle(createAdminUser({ status: 'disabled' }))
    await flushPromises()

    expect(listUsers).toHaveBeenCalledTimes(3)
    expect(wrapper.get('[data-test="row-state"]').text()).toBe('42:disabled:0')
    wrapper.unmount()
  })

  it('shows active, used, and created activity columns in order and requests last_used_at sort', async () => {
    const wrapper = mount(UsersView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: true,
          ConfirmDialog: true,
          EmptyState: true,
          GroupBadge: true,
          Select: true,
          UserAttributesConfigModal: true,
          UserConcurrencyCell: true,
          UserCreateModal: true,
          UserEditModal: true,
          BulkEditUserModal: BulkEditUserModalStub,
          UserPlatformQuotaModal: true,
          UserApiKeysModal: true,
          UserAllowedGroupsModal: true,
          UserBalanceModal: true,
          UserBalanceHistoryModal: true,
          GroupReplaceModal: true,
          Icon: true,
          Teleport: true
        }
      }
    })

    await flushPromises()

    const columns = wrapper.get('[data-test="columns"]').text()
    const visibleColumns = columns.split(',')
    expect(visibleColumns.slice(-4, -1)).toEqual(['last_active_at', 'last_used_at', 'created_at'])
    expect(visibleColumns).not.toContain('last_login_at')

    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()

    expect(listUsers).toHaveBeenLastCalledWith(
      1,
      20,
      expect.objectContaining({
        sort_by: 'last_used_at',
        sort_order: 'desc'
      }),
      expect.any(Object)
    )
  })

  it('requests global usage sorting and clears it when switching to last_used_at', async () => {
    vi.useFakeTimers()
    localStorage.setItem('user-column-settings-version', '3')
    localStorage.setItem(
      'user-hidden-columns',
      JSON.stringify([
        'notes',
        'groups',
        'subscriptions',
        'concurrency',
        'usage_anthropic',
        'usage_openai',
        'usage_gemini',
        'usage_antigravity',
        'balance_platform_quota'
      ])
    )

    listUsers.mockResolvedValue({
      items: [
        createAdminUser({ id: 1, email: 'last-used-first@example.com' }),
        createAdminUser({ id: 2, email: 'usage-first@example.com' })
      ],
      total: 2,
      page: 1,
      page_size: 20,
      pages: 1
    })
    getBatchUsersUsage.mockResolvedValue({
      stats: {
        1: { user_id: 1, today_actual_cost: 1, total_actual_cost: 1, by_platform: [] },
        2: { user_id: 2, today_actual_cost: 9, total_actual_cost: 9, by_platform: [] }
      }
    })

    const wrapper = mount(UsersView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: true,
          ConfirmDialog: true,
          EmptyState: true,
          GroupBadge: true,
          Select: true,
          UserAttributesConfigModal: true,
          UserConcurrencyCell: true,
          UserCreateModal: true,
          UserEditModal: true,
          BulkEditUserModal: BulkEditUserModalStub,
          UserPlatformQuotaModal: true,
          UserApiKeysModal: true,
          UserAllowedGroupsModal: true,
          UserBalanceModal: true,
          UserBalanceHistoryModal: true,
          GroupReplaceModal: true,
          Icon: true,
          Teleport: true
        }
      }
    })

    await flushPromises()
    await vi.advanceTimersByTimeAsync(50)
    await flushPromises()

    expect(wrapper.get('[data-test="row-order"]').text()).toBe('last-used-first@example.com,usage-first@example.com')

    await wrapper.get('[data-test="usage-sort-trigger-usage"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="usage-sort-usage-today"]').trigger('click')
    await flushPromises()

    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'usage_today', sort_order: 'desc' }), expect.any(Object))
    // Keep server order even when the asynchronously loaded page costs disagree.
    await vi.advanceTimersByTimeAsync(50)
    await flushPromises()
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('last-used-first@example.com,usage-first@example.com')
    expect(localStorage.getItem('admin-users-usage-sort')).toContain('"key":"usage"')

    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()

    expect(localStorage.getItem('admin-users-usage-sort')).toBeNull()
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('last-used-first@example.com,usage-first@example.com')
    expect(listUsers).toHaveBeenLastCalledWith(
      1,
      20,
      expect.objectContaining({
        sort_by: 'last_used_at',
        sort_order: 'desc'
      }),
      expect.any(Object)
    )
  })

  it('retains restored platform usage sorting across pages and resets the page on sort changes', async () => {
    localStorage.setItem('user-column-settings-version', '3')
    localStorage.setItem('user-hidden-columns', JSON.stringify(['balance_platform_quota', 'usage_anthropic', 'usage_openai', 'usage_gemini', 'usage_antigravity']))
    localStorage.setItem('admin-users-usage-sort', JSON.stringify({ key: 'usage_openai', metric: 'total', order: 'asc' }))
    listUsers.mockResolvedValue({ items: [createAdminUser()], total: 45, page: 1, page_size: 20, pages: 3 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'usage_openai_total', sort_order: 'asc' }), expect.any(Object))
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(2, 20, expect.objectContaining({ sort_by: 'usage_openai_total', sort_order: 'asc' }), expect.any(Object))
    await wrapper.get('[data-test="usage-sort-trigger-usage"]').trigger('click')
    await wrapper.get('[data-test="usage-sort-usage-today"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'usage_today', sort_order: 'desc' }), expect.any(Object))
    await wrapper.get('[data-test="usage-sort-trigger-usage"]').trigger('click')
    await wrapper.get('[data-test="usage-sort-usage-today"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'usage_today', sort_order: 'asc' }), expect.any(Object))
    await wrapper.get('[data-test="usage-sort-trigger-usage"]').trigger('click')
    await wrapper.get('[data-test="usage-sort-usage-today"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'created_at', sort_order: 'desc' }), expect.any(Object))
    expect(localStorage.getItem('admin-users-usage-sort')).toBeNull()
    wrapper.unmount()
  })

  it('keeps selected user IDs across pages and clears them after a successful bulk update', async () => {
    let refreshed = false
    listUsers.mockImplementation(async (page: number) => {
      const user = page === 2
        ? createAdminUser({
            id: 43,
            email: refreshed ? 'refreshed-page-two@example.com' : 'page-two@example.com'
          })
        : createAdminUser({ id: 42, email: 'page-one@example.com' })
      return {
        items: [user],
        total: 2,
        page,
        page_size: 20,
        pages: 2
      }
    })

    const wrapper = mount(UsersView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: PaginationStub,
          ConfirmDialog: true,
          EmptyState: true,
          GroupBadge: true,
          Select: true,
          UserAttributesConfigModal: true,
          UserConcurrencyCell: true,
          UserCreateModal: true,
          UserEditModal: true,
          BulkEditUserModal: BulkEditUserModalStub,
          UserPlatformQuotaModal: true,
          UserApiKeysModal: true,
          UserAllowedGroupsModal: true,
          UserBalanceModal: true,
          UserBalanceHistoryModal: true,
          GroupReplaceModal: true,
          Icon: true,
          Teleport: true
        }
      }
    })

    await flushPromises()

    expect(wrapper.find('[data-test="bulk-edit-limits"]').exists()).toBe(false)
    await wrapper.get('[data-test="select-42"]').trigger('click')
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('42')
    expect(wrapper.find('[data-test="bulk-edit-limits"]').exists()).toBe(true)

    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('42')

    await wrapper.get('[data-test="select-43"]').trigger('click')
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('42,43')

    await wrapper.get('[data-test="bulk-edit-limits"]').trigger('click')
    expect(wrapper.get('[data-test="bulk-modal-ids"]').text()).toBe('42,43')

    const callsBeforeSuccess = listUsers.mock.calls.length
    refreshed = true
    await wrapper.get('[data-test="bulk-success"]').trigger('click')
    await flushPromises()

    expect(listUsers.mock.calls.length).toBeGreaterThan(callsBeforeSuccess)
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('refreshed-page-two@example.com')
    expect(wrapper.find('[data-test="bulk-edit-limits"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('')
  })
  it('opens the same credit dialog from actions and visible outstanding debt with a shared notice', async () => {
    listUsers.mockResolvedValue({ items: [createAdminUser({ auto_credit_outstanding: '5.00000001' })], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountBulkDeleteView(); await flushPromises()
    const action = wrapper.get('[data-test="actions-42"]').findAll('button').find(b => b.text() === 'autoCredit.title')
    expect(action).toBeTruthy(); await action!.trigger('click')
    expect(wrapper.get('[data-test="credit-dialog"]').text()).toBe('42')
    const debt = wrapper.get('[data-test="balance-42"]').findAll('button').find(b => b.text() === 'autoCredit.debt')
    expect(debt).toBeTruthy(); await debt!.trigger('click')
    expect(wrapper.get('[data-test="credit-dialog"]').text()).toBe('42')
    expect(wrapper.findAll('[data-notice="vip-auto-credit-initial-announcement"]')).toHaveLength(2)
    wrapper.unmount()
  })

})
