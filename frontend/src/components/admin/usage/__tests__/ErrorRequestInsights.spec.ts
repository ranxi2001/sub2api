import { mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import ErrorRequestInsights from '../ErrorRequestInsights.vue'
import zh from '@/i18n/locales/zh/errorInsights'
const global = { plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { errorInsights: zh, common: { loading: '加载中', noData: '无数据' } } } })], stubs: { Doughnut: true } }
describe('ErrorRequestInsights', () => {
  it('uses the full filtered count for all four dimensions and shows unknown buckets', () => {
    const buckets = [{ key: '', label: '', count: 25 }, { key: '__other__', label: '__other__', count: 75 }]
    const wrapper = mount(ErrorRequestInsights, { props: { data: { total: 100, balance_mode: 'collapse', types: buckets, accounts: buckets, groups: buckets, models: buckets }, loading: false, failed: false }, global })
    expect(wrapper.findAll('article')).toHaveLength(4)
    expect(wrapper.text()).toContain('25.0%')
    expect(wrapper.text()).toContain('75.0%')
    expect(wrapper.text()).toContain('未分配')
    expect(wrapper.text()).toContain('共 100 次')
  })
  it('distinguishes loading, empty and failed states', async () => {
    const wrapper = mount(ErrorRequestInsights, { props: { data: null, loading: true, failed: false }, global })
    expect(wrapper.text()).toContain('加载中')
    await wrapper.setProps({ loading: false })
    expect(wrapper.text()).toContain('无数据')
    await wrapper.setProps({ failed: true })
    expect(wrapper.find('[role="alert"]').text()).toContain('加载失败')
    expect(wrapper.findAll('article')).toHaveLength(0)
  })
})
