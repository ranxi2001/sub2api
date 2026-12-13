import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import PrivateUsageRankStrip from '../PrivateUsageRankStrip.vue'

function render(rank: number) {
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en: { usageDiscount: {
    rankSummary: 'Group {group}: my rank yesterday is {rank}', rateHint: 'See your group-specific rates on the API Keys page.',
  } } } })
  return mount(PrivateUsageRankStrip, { props: { snapshot: { group_id: 3, day: '2026-12-13', rank } }, global: { plugins: [i18n] } })
}
describe('dashboard private rank strip', () => {
  it('only shows the viewer’s position and where to find their group rate', () => {
    const wrapper = render(2)
    expect(wrapper.findAll('p').map(p => p.text())).toEqual(['Group 3: my rank yesterday is 2', 'See your group-specific rates on the API Keys page.'])
    expect(wrapper.find('ol').exists()).toBe(false)
  })
  it('shows nothing without a rank', () => { expect(render(0).text()).toBe('') })
})
