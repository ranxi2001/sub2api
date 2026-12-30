import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'
import { reactive, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import en from '@/i18n/locales/en/common'
import zh from '@/i18n/locales/zh/common'
import AppHeader from '../AppHeader.vue'

const summary = ref<{ yesterday_site_rank?: {day:string;rank:number}; usage_discount_ranks?: unknown[] } | null>(null)
const refreshSummary = vi.fn()
vi.mock('@/composables/useCustomerSummary', () => ({ useCustomerSummary: () => ({ stats: summary, refresh: refreshSummary }) }))

const copyToClipboard = vi.fn().mockResolvedValue(true)
const authStore = reactive({
  user: {
    id: 42,
    username: 'Example',
    email: 'example@example.com',
    role: 'user',
    balance: 0,
  } as { id: number; username: string; email: string; role: string; balance: number } | null,
  get isAdmin() { return this.user?.role === 'admin' },
  isSimpleMode: false,
})

const appStoreState = reactive({ contactInfo: '', docUrl: '', cachedPublicSettings: {} })

vi.mock('@/stores', () => ({
  useAuthStore: () => authStore,
  useAppStore: () => appStoreState,
  useOnboardingStore: () => ({ replay: vi.fn() }),
}))

vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: vi.fn() }),
  useRoute: () => ({ name: 'Dashboard', params: {}, meta: {} }),
}))

vi.mock('@/router/title', () => ({
  resolveRouteMetaKeys: () => ({}),
}))

vi.mock('@/utils/featureFlags', () => ({
  FeatureFlags: { modelPlaza: {}, subscription: {} },
  isFeatureFlagEnabled: () => false,
  resolveFeatureFlag: () => false,
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copied: ref(false), copyToClipboard }),
}))

enableAutoUnmount(afterEach)

function mountHeader(locale = 'zh') {
  return shallowMount(AppHeader, {
    global: {
      plugins: [createI18n({ legacy: false, locale, messages: { en, zh }, missingWarn: false, fallbackWarn: false })],
      renderStubDefaultSlot: true,
      stubs: { RouterLink: { template: '<a><slot /></a>' } },
    },
  })
}

describe('AppHeader user ID', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    summary.value = null
    authStore.isSimpleMode = false
    authStore.user = {
      id: 42,
      username: 'Example',
      email: 'example@example.com',
      role: 'user',
      balance: 0,
    }
  })

  it.each(['user', 'admin'])('shows the current ID for %s accounts in the user menu', async (role) => {
    authStore.user!.role = role
    const wrapper = mountHeader()
    expect(wrapper.find('button[aria-label="复制用户 ID：42"]').exists()).toBe(false)

    await wrapper.get('button[aria-label="用户菜单"]').trigger('click')

    const button = wrapper.get('button[aria-label="复制用户 ID：42"]')
    expect(button.attributes('type')).toBe('button')
    expect(button.attributes('title')).toBe('复制用户 ID：42')
    expect(button.text()).toContain('用户 ID: 42')
    const badges = wrapper.findAllComponents({ name: 'NewFeatureBadge' })
    for (const noticeId of ['user-id-copy-initial-announcement', 'public-transit-v1']) {
      const matches = badges.filter((badge) => badge.props('noticeId') === noticeId)
      expect(matches).toHaveLength(role === 'admin' ? 1 : 0)
      if (role === 'admin') {
        expect(matches[0].props('userId')).toBe(42)
      }
    }
  })

  it('keeps the personal balance and primes the rank once without a sidebar or menu request', async () => {
    authStore.user!.balance = 12.5
    const wrapper = mountHeader()
    expect(wrapper.get('[data-testid="header-balance"]').text()).toContain('12.50')
    expect(refreshSummary).toHaveBeenCalledTimes(1)
    await wrapper.get('button[aria-label="用户菜单"]').trigger('click')
    expect(refreshSummary).toHaveBeenCalledTimes(1)
  })

  it.each(['admin', 'simple'])('does not load customer usage in %s mode', mode => {
    authStore.user!.role = mode === 'admin' ? 'admin' : 'user'
    authStore.isSimpleMode = mode === 'simple'
    mountHeader()
    expect(refreshSummary).not.toHaveBeenCalled()
  })

  it('shows only a current personal site rank below API keys, never a group rank or cost', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      vi.setSystemTime(new Date('2026-12-13T17:00:00Z'))
      const wrapper = mountHeader()
      await wrapper.get('button[aria-label="用户菜单"]').trigger('click')
      const selector = '[data-testid="yesterday-site-rank"]'
      summary.value = { usage_discount_ranks: [{ rank: 1 }] }
      await flushPromises()
      expect(wrapper.find(selector).exists()).toBe(false)
      summary.value = { yesterday_site_rank: { day: '2026-12-13', rank: 7 } }
      await flushPromises()
      expect(wrapper.get(selector).text()).toBe('昨日消费：全站第 7 名')
      expect(wrapper.get(selector).element.previousElementSibling?.getAttribute('to')).toBe('/keys')
      summary.value = { yesterday_site_rank: { day: '2026-12-12', rank: 3 } }
      await flushPromises()
      expect(wrapper.find(selector).exists()).toBe(false)
    } finally { vi.useRealTimers() }
  })

  it('copies only the ID and leaves the menu open', async () => {
    const wrapper = mountHeader()
    await wrapper.get('button[aria-label="用户菜单"]').trigger('click')

    await wrapper.get('button[aria-label="复制用户 ID：42"]').trigger('click')
    await flushPromises()

    expect(copyToClipboard).toHaveBeenCalledTimes(1)
    expect(copyToClipboard).toHaveBeenCalledWith('42')
    expect(wrapper.get('button[aria-label="复制用户 ID：42"]').isVisible()).toBe(true)
  })

  it('updates the displayed and copied ID when the current user changes', async () => {
    const wrapper = mountHeader()
    await wrapper.get('button[aria-label="用户菜单"]').trigger('click')

    authStore.user = { ...authStore.user!, id: 73 }
    await flushPromises()

    expect(wrapper.find('button[aria-label="复制用户 ID：42"]').exists()).toBe(false)
    const button = wrapper.get('button[aria-label="复制用户 ID：73"]')
    expect(button.text()).toContain('用户 ID: 73')
    await button.trigger('click')
    expect(copyToClipboard).toHaveBeenCalledTimes(1)
    expect(copyToClipboard).toHaveBeenCalledWith('73')
  })

  it('provides an English copy label', async () => {
    const wrapper = mountHeader('en')
    await wrapper.get('button[aria-label="User menu"]').trigger('click')

    const button = wrapper.get('button[aria-label="Copy user ID: 42"]')
    expect(button.text()).toContain('User ID: 42')
    expect(button.attributes('title')).toBe('Copy user ID: 42')
  })

  it('hides the ID when the user logs out', async () => {
    const wrapper = mountHeader()
    await wrapper.get('button[aria-label="用户菜单"]').trigger('click')
    expect(wrapper.find('button[aria-label="复制用户 ID：42"]').exists()).toBe(true)

    authStore.user = null
    await flushPromises()

    expect(wrapper.find('button[aria-label="复制用户 ID：42"]').exists()).toBe(false)
    expect(wrapper.find('button[aria-label="用户菜单"]').exists()).toBe(false)
    expect(copyToClipboard).not.toHaveBeenCalled()
  })
})

describe('AppHeader adaptive overflow menu', () => {
  const originalInnerWidth = window.innerWidth

  beforeEach(() => {
    vi.clearAllMocks()
    summary.value = null
    authStore.isSimpleMode = false
    appStoreState.docUrl = ''
    authStore.user = {
      id: 42,
      username: 'Example',
      email: 'example@example.com',
      role: 'admin',
      balance: 128.5,
    }
  })

  afterEach(() => {
    appStoreState.docUrl = ''
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: originalInnerWidth,
    })
  })

  async function setHeaderWidth(
    wrapper: ReturnType<typeof mountHeader>,
    containerW: number,
    viewportW = containerW,
  ) {
    Object.defineProperty(window, 'innerWidth', {
      configurable: true,
      writable: true,
      value: viewportW,
    })
    const inner = wrapper.get('header > div').element as HTMLElement
    Object.defineProperty(inner, 'clientWidth', { configurable: true, value: containerW })
    window.dispatchEvent(new Event('resize'))
    await flushPromises()
  }

  it('keeps mobile menu button shrink-0 and folds overflowing admin tools into More on narrow widths', async () => {
    const wrapper = mountHeader()
    await setHeaderWidth(wrapper, 390, 390)

    const toggleBtn = wrapper.get('button[aria-label="切换菜单"]')
    expect(toggleBtn.classes()).toContain('shrink-0')
    expect(toggleBtn.element.parentElement?.className).toContain('shrink-0')

    // Core priority tools remain inline
    expect(wrapper.get('[data-testid="header-balance"]').text()).toContain('$128.50')
    expect(wrapper.find('button[aria-label="用户菜单"]').exists()).toBe(true)

    // Overflow admin shortcut moves into More menu with its badge preserved
    await wrapper.get('[data-testid="header-more-button"]').trigger('click')
    expect(wrapper.find('[data-testid="header-more-menu"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="more-item-public-transit"]').exists()).toBe(true)
  })

  it('enforces admin-only permission inside More menu so regular users never see public-transit', async () => {
    authStore.user!.role = 'user'
    appStoreState.docUrl = 'https://docs.example.com'
    const wrapper = mountHeader()
    await setHeaderWidth(wrapper, 360, 360)

    await wrapper.get('[data-testid="header-more-button"]').trigger('click')
    expect(wrapper.find('[data-testid="header-more-menu"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="more-item-docs"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="more-item-public-transit"]').exists()).toBe(false)
  })

  it('keeps all default controls inline and hides More button when header width is ample', async () => {
    authStore.user!.role = 'admin'
    const wrapper = mountHeader()
    await setHeaderWidth(wrapper, 980, 980)

    expect(wrapper.find('[data-testid="header-more-button"]').exists()).toBe(false)
  })
})
