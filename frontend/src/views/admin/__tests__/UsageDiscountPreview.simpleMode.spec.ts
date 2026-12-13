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
  post: vi.fn(),
}))

vi.mock('@/stores/auth', () => ({ useAuthStore: () => fixture.auth }))
vi.mock('@/api/admin/groups', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/api/admin/groups')>()
  return { ...actual, getAll: fixture.getAll, default: { ...actual.default, getAll: fixture.getAll } }
})
vi.mock('@/api/client', () => {
  const client = { get: fixture.get, put: fixture.put, post: fixture.post }
  return { apiClient: client, default: client }
})

const stubs = {
  AppLayout: { template: '<main><slot /></main>' },
  SmartOpsNav: { template: '<nav />' },
  PrivateUsageRankStrip: true,
  ConfirmDialog: true,
  UserTokenRanking: true,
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
    ['en', 'Usage discounts are unavailable in simple mode.'],
    ['zh', '简易模式不提供用量优惠。'],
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

  it('loads the single global draft without a group selector', async () => {
    fixture.get.mockResolvedValue({ data: { revision: 1, min_spend: '500', top_n: 40, margin_reduction_bps: 1000, algorithm: 'reciprocal' } })
    const wrapper = mountPage('en')
    await flushPromises()

    expect(fixture.get).toHaveBeenCalledWith('/admin/usage/discount-draft', expect.anything())
    expect(fixture.getAll).not.toHaveBeenCalled()
    expect(wrapper.findAll('select')).toHaveLength(1)
    wrapper.unmount()
  })

  it('applies overrides to selected matches, previews unsaved values and resets all to inherit', async () => {
    const draft = { revision: 0, min_spend: '5', top_n: 40, margin_reduction_bps: 1000, algorithm: 'reciprocal' }
    fixture.get.mockResolvedValue({ data: draft })
    fixture.getAll.mockResolvedValue(['North A', 'North B', 'South'].map((name, i) => ({ id: i + 1, name, status: 'active', subscription_type: 'standard', rate_multiplier: 1 })))
    fixture.post.mockResolvedValue({ data: null })
    fixture.put.mockResolvedValue({ data: { ...draft, revision: 1, group_margin_bps: { 1: 0, 2: 1250 } } })
    const wrapper = mountPage('zh')
    await flushPromises()
    const click = async (text: string) => wrapper.findAll('button').find(b => b.text().includes(text))!.trigger('click')
    await click('分组让利与批量编辑')
    await flushPromises()
    await wrapper.get('input[type="search"]').setValue('North')
    await click('全选搜索结果')
    await wrapper.get('fieldset input[type="number"][min="0"][required]').setValue('12.5')
    await click('应用到所选')
    await wrapper.get('form').trigger('submit')
    expect(fixture.post).toHaveBeenCalledWith('/admin/usage/discount-preview', expect.objectContaining({ group_margin_bps: { 1: 1250, 2: 1250 } }), expect.anything())
    await wrapper.get('li input[type="number"]').setValue('0')
    await click('保存全局草稿')
    expect(fixture.put).toHaveBeenCalledWith('/admin/usage/discount-draft', { ...draft, group_margin_bps: { 1: 0, 2: 1250 } })
    await flushPromises()
    await click('选择全部分组')
    await click('恢复跟随')
    await wrapper.get('form').trigger('submit')
    expect(fixture.post).toHaveBeenLastCalledWith('/admin/usage/discount-preview', expect.objectContaining({ group_margin_bps: {} }), expect.anything())
    wrapper.unmount()
  })
})
