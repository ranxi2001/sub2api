import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { reactive } from 'vue'
import UsageDiscountPreview from '../UsageDiscountPreview.vue'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'

const fixture = vi.hoisted(() => ({
  auth: null as any,
  getAll: vi.fn(),
  get: vi.fn(),
  put: vi.fn(),
}))

vi.mock('@/stores/auth', () => ({ useAuthStore: () => fixture.auth }))
vi.mock('@/api/admin/groups', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/admin/groups')>()
  return { ...actual, getAll: fixture.getAll, default: { ...actual.default, getAll: fixture.getAll } }
})
vi.mock('@/api/client', () => {
  const client = { get: fixture.get, put: fixture.put }
  return { apiClient: client, default: client }
})

const stubs = {
  AppLayout: { template: '<main><slot /></main>' },
  SmartOpsNav: { template: '<nav />' },
  PrivateUsageRankStrip: true,
  DataTable: { template: '<div><slot name="empty" /></div>' },
}

function mountPage(locale: 'en' | 'zh') {
  return mount(UsageDiscountPreview, {
    global: {
      plugins: [createI18n({ legacy: false, locale, messages: { en, zh } })],
      stubs,
    },
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  fixture.auth = reactive({ isSimpleMode: false })
  fixture.getAll.mockResolvedValue([])
  fixture.get.mockResolvedValue({ data: null })
  fixture.put.mockResolvedValue({ data: null })
})
afterEach(() => vi.restoreAllMocks())

describe('UsageDiscountPreview mode behavior', () => {
  it.each([
    ['en', 'This personal wallet discount preview is unavailable in simple mode.'],
    ['zh', '简易模式不提供此个人钱包优惠预览'],
  ] as const)('explains the simple mode limit in %s without loading discount APIs', async (locale, message) => {
    fixture.auth.isSimpleMode = true
    const wrapper = mountPage(locale)
    await flushPromises()

    expect(wrapper.get('[role="status"]').text()).toBe(message)
    expect(wrapper.find('form').exists()).toBe(false)
    expect(fixture.getAll).not.toHaveBeenCalled()
    expect(fixture.get).not.toHaveBeenCalled()
    expect(fixture.put).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('loads standard groups and keeps subscription groups out of the selector', async () => {
    fixture.getAll.mockResolvedValue([
      { id: 4, name: 'Standard', subscription_type: 'standard' },
      { id: 9, name: 'Subscription', subscription_type: 'subscription' },
    ])
    const wrapper = mountPage('en')
    await flushPromises()

    expect(fixture.getAll).toHaveBeenCalledTimes(1)
    expect(wrapper.findAll('select').at(0)!.findAll('option').map(option => option.element.value)).toEqual(['', '4'])
    wrapper.unmount()
  })
})
