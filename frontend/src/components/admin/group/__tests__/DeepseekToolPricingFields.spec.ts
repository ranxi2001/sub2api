import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { ChannelModelPricing } from '@/api/admin/channels'
import en from '@/i18n/locales/en/admin/overview'
import zh from '@/i18n/locales/zh/admin/overview'
import DeepseekToolPricingFields from '../DeepseekToolPricingFields.vue'
import { deepseekTools, setDeepseekToolPrice, splitDeepseekToolPrices } from '../deepseekToolPricing'

describe('DeepseekToolPricingFields', () => {
  it.each(deepseekTools)('converts list units, preserves free pricing and clears $id', tool => {
    const price = (amount: number | null) => setDeepseekToolPrice({}, tool, amount)[tool.id]
    expect(price(tool.usd)?.per_request_price).toBe(tool.usd / tool.units)
    expect(price(0)?.per_request_price).toBe(0)
    expect(setDeepseekToolPrice({ [tool.id]: price(0) }, tool, null)).toEqual({})
  })

  it('shares a dismissal across pricing dialogs and persists it for this user', async () => {
    const key = 'sub2api:new-feature-notices:v1:41'
    const notice = NEW_FEATURE_NOTICES.deepSeekToolPricing
    const mountPricing = (pinia = createPinia()) => mount(DeepseekToolPricingFields, {
      props: { modelValue: {}, genericPricing: [], noticeUserId: 41 },
      global: { plugins: [pinia, createI18n({ legacy: false, locale: 'en', messages: { en: { admin: en } } })] },
    })
    localStorage.setItem(key, JSON.stringify([NEW_FEATURE_NOTICES.deepSeekSearch]))
    const pinia = createPinia()
    const create = mountPricing(pinia)
    const edit = mountPricing(pinia)
    expect(create.getComponent(NewFeatureBadge).props('noticeId')).toBe(notice)
    expect(edit.find('button').exists()).toBe(true)
    await create.get('button').trigger('click')
    expect(edit.find('button').exists()).toBe(false)
    const reloaded = mountPricing()
    expect(reloaded.find('button').exists()).toBe(false)
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual([NEW_FEATURE_NOTICES.deepSeekSearch, notice])
    const later = createPinia()
    const badge = (noticeId: string) => mount(NewFeatureBadge, {
      props: { noticeId, userId: 41 },
      global: { plugins: [later, createI18n({ legacy: false, locale: 'en', messages: { en: {} }, missingWarn: false })] },
    })
    const badges = [NEW_FEATURE_NOTICES.deepSeekSearch, notice, NEW_FEATURE_NOTICES.groupAntiDistillation].map(badge)
    expect(badges.map(wrapper => wrapper.find('button').exists())).toEqual([false, false, true])
    for (const wrapper of [create, edit, reloaded, ...badges]) wrapper.unmount()
    localStorage.removeItem(key)
  })

  it.each(['en', 'zh'] as const)('shows both official price lists and identifies existing pricing rules (%s)', locale => {
    const wildcard: ChannelModelPricing = {
      platform: 'deepseek', models: ['DEEPSEEK-TOOLS-T*'], billing_mode: 'per_request', per_request_price: 0.25,
      input_price: null, output_price: null, image_input_price: null, image_output_price: null,
      cache_write_price: null, cache_read_price: null, intervals: [], time_pricing: null,
    }
    const tokenWildcard: ChannelModelPricing = { ...wildcard, models: ['deepseek-*'], billing_mode: 'token', per_request_price: null }
    const { tools, generic } = splitDeepseekToolPrices('deepseek', [wildcard, tokenWildcard])
    expect(tools).toEqual({})
    expect(generic).toEqual([wildcard, tokenWildcard])
    const wrapper = mount(DeepseekToolPricingFields, {
      props: { modelValue: tools, genericPricing: generic },
      global: { plugins: [createI18n({ legacy: false, locale, messages: { en: { admin: en }, zh: { admin: zh } } })] },
    })
    const refs = ['USD 0.75 / CNY 5', 'USD 0.75 / CNY 5', 'USD 0.225 / CNY 1.5', 'USD 0.45 / CNY 3', 'USD 0.116 / CNY 0.78']
    const inputs = wrapper.findAll<HTMLInputElement>('input')
    expect(inputs).toHaveLength(5)
    for (const [i, input] of inputs.entries()) {
      const hint = wrapper.get(`[id="${input.attributes('aria-describedby')}"]`).text()
      expect(hint).toContain(refs[i])
      expect(input.element.disabled).toBe(i === 3)
      if (i === 3) expect(hint).toContain(wildcard.models[0])
    }
    expect(wrapper.get('h4').text()).toBe(locale === 'en' ? 'DeepSeek tool prices' : 'DeepSeek 工具价格')
    wrapper.unmount()
  })
})
