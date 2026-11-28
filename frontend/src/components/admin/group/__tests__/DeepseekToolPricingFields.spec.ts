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
import { splitDeepseekToolPrices } from '../deepseekToolPricing'

describe('DeepseekToolPricingFields', () => {
  it('isolates the old, pricing and future notices, syncing both pricing dialogs and persisting dismissal on re-login', async () => {
    const userId = 41
    const key = 'sub2api:new-feature-notices:v1:41'
    const { deepSeekSearch, deepSeekToolPricing, groupAntiDistillation } = NEW_FEATURE_NOTICES
    localStorage.setItem(key, JSON.stringify([deepSeekSearch]))
    const session = () => ({ plugins: [createPinia(), createI18n({
      legacy: false, locale: 'en', messages: { en: { admin: en, common: { newFeature: 'New', dismissNewFeature: 'Dismiss' } } },
    })] })
    const first = session()
    const pricing = (global: ReturnType<typeof session>) => mount(DeepseekToolPricingFields, {
      global, props: { modelValue: {}, genericPricing: [], noticeUserId: userId },
    })
    const badge = (noticeId: string, global: ReturnType<typeof session>) => mount(NewFeatureBadge, {
      global, props: { noticeId, userId },
    })
    const create = pricing(first)
    const edit = pricing(first)
    const old = badge(deepSeekSearch, first)
    expect(old.find('button').exists()).toBe(false)
    expect(create.getComponent(NewFeatureBadge).props('noticeId')).toBe(deepSeekToolPricing)
    expect(edit.find('button').exists()).toBe(true)
    await create.get('button').trigger('click')
    expect(create.find('button').exists()).toBe(false)
    expect(edit.find('button').exists()).toBe(false)
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual([deepSeekSearch, deepSeekToolPricing])
    for (const wrapper of [create, edit, old]) wrapper.unmount()

    const next = session()
    const reloaded = pricing(next)
    const previous = badge(deepSeekSearch, next)
    const future = badge(groupAntiDistillation, next)
    expect(future.find('button').exists()).toBe(true)
    expect(previous.find('button').exists()).toBe(false)
    expect(reloaded.find('button').exists()).toBe(false)
    for (const wrapper of [reloaded, previous, future]) wrapper.unmount()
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
