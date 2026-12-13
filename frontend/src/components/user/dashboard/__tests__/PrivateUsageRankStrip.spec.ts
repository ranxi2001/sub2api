import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import PrivateUsageRankStrip from '../PrivateUsageRankStrip.vue'

function render(rank: number, chart?: import('@/api/usage').PrivateUsageRank['chart']) {
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en: { usageDiscount: {
    rankSummary: 'Group {group}: my rank yesterday is {rank}', rateHint: 'See your group-specific rates on the API Keys page.', distribution: 'Distribution', topBand: 'Around the top {percent}%', lowSpend: 'Lower', highSpend: 'Higher', chartLegend: 'Benefit trend', chartAlt: 'Band {bin} of {total}',
  } } } })
  return mount(PrivateUsageRankStrip, { props: { snapshot: { group_id: 3, day: '2026-12-13', rank, chart } }, global: { plugins: [i18n] } })
}
describe('dashboard private rank strip', () => {
  it('only shows the viewer’s position and where to find their group rate', () => {
    const wrapper = render(2)
    expect(wrapper.findAll('p').map(p => p.text())).toEqual(['Group 3: my rank yesterday is 2', 'See your group-specific rates on the API Keys page.'])
    expect(wrapper.find('ol').exists()).toBe(false)
  })
  it('layers anonymous bars and indicative points in a single plot only with a safe distribution', () => {
    expect(render(1).find('svg').exists()).toBe(false)
    const wrapper = render(2, { top_percent: 10, own_bin: 1, bars: [7, 3], points: [0, 3] })
    expect(wrapper.get('svg').attributes('aria-label')).toBe('Band 2 of 2')
    expect(wrapper.findAll('svg rect')).toHaveLength(2)
    expect(wrapper.findAll('svg circle')).toHaveLength(2)
    expect(wrapper.get('figcaption').text()).toContain('Around the top 10%')
  })
  it('shows nothing without a rank', () => { expect(render(0).text()).toBe('') })
})
