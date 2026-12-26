import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import GroupBadge from '../GroupBadge.vue'
import GroupOptionItem from '../GroupOptionItem.vue'
import { hasRateDiscount } from '@/utils/groupRate'

describe('group prices', () => {
  it.each([
    [0.12, false, 0.08], [0.08, false, 0.08], [0.06, true, 0.08], [0, true, 0.08], [0.12, false, undefined]
  ] as const)('shows %s with discount=%s against %s', (rate, discount, reference) => {
    for (const component of [GroupBadge, GroupOptionItem]) {
      const wrapper = mount(component, {
        props: { name: 'Group', platform: 'openai', rateMultiplier: reference, userRateMultiplier: rate },
        global: { plugins: [createPinia(), createI18n({ legacy: false, locale: 'en',
          messages: { en: { admin: { groups: { rateLabel: 'Rate' } } } } })] }
      })
      expect(wrapper.text()).toContain(`${rate}x`)
      expect(wrapper.find('.line-through').exists()).toBe(discount)
      if (rate > 0.08) expect(wrapper.text()).not.toContain('0.08x')
    }
  })

  it('ignores float noise when comparing display prices', () => {
    expect(hasRateDiscount(0.1 + 0.2, 0.3)).toBe(false)
    expect(hasRateDiscount(0.3, null)).toBe(false)
  })
})
