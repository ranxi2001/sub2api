import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import PrivateUsageRankStrip from '../PrivateUsageRankStrip.vue'
import type { PrivateUsageRank } from '@/api/usage'

function render(rows: PrivateUsageRank['rows']) {
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en: { usageDiscount: {
    rankSummary: 'My rank {rank}: N = {amount}', mine: 'Me · N', relativeHint: 'Anonymous bands', bands: { five_plus: '≥ 5 × N' },
  } } } })
  return mount(PrivateUsageRankStrip, { props: { snapshot: { group_id: 3, day: '2026-12-13', own_spend: '100', rows } }, global: { plugins: [i18n] } })
}
describe('dashboard private rank strip', () => {
  it('shows the personal baseline in a collapsed summary, not a separate route', () => {
    const wrapper = render([{ rank: 1, self: false, band: 'five_plus' }, { rank: 2, self: true }])
    expect(wrapper.get('summary').text()).toContain('My rank 2: N = 100')
    expect(wrapper.get('details').attributes('open')).toBeUndefined()
    expect(wrapper.get('ol').text()).toContain('≥ 5 × N')
    expect(wrapper.find('a').exists()).toBe(false)
  })
  it('does not show a peer-only or empty snapshot', () => {
    expect(render([{ rank: 1, self: false, band: 'five_plus' }]).find('details').exists()).toBe(false)
    expect(render([]).find('details').exists()).toBe(false)
  })
})
