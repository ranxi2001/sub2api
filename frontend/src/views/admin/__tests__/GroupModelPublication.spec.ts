import { enableAutoUnmount, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { afterEach, describe, expect, it } from 'vitest'
import overview from '@/i18n/locales/zh/admin/overview'
import GroupModelPublication from '../GroupModelPublication.vue'
import {
  buildModelAllowlistConfig,
  hydrateModelAllowlistState,
  setModelAllowlistCandidates,
} from '../groupModelAllowlist'

enableAutoUnmount(afterEach)
const labels = overview.groups.modelAllowlist
const render = (options: { loading?: boolean, unavailable?: boolean } = {}) => {
  const state = reactive(hydrateModelAllowlistState(
    { enabled: true, models: ['other', 'Luna-*'] },
    options.loading || options.unavailable ? [] : ['luna-v2', 'luna-v1', 'Other', 'extra'],
  ))
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { zh: { admin: { groups: { modelAllowlist: labels } } } } })
  const wrapper = mount(GroupModelPublication, {
    props: { state, loading: false, unavailable: false, ...options },
    global: { plugins: [i18n], stubs: { Icon: true } },
  })
  const config = () => buildModelAllowlistConfig(state).models
  const search = wrapper.get('input[type=search]')
  const custom = wrapper.get('input[type=text]')
  const clickBulk = async (label: string) => {
    const button = wrapper.findAll('fieldset button').find(button => button.text() === label)
    expect(button).toBeDefined()
    await button!.trigger('click')
  }
  return { state, wrapper, config, search, custom, clickBulk }
}

describe('GroupModelPublication', () => {
  it('separates selected rules from wildcard matches and can remove a hidden rule', async () => {
    const { wrapper, search, config } = render()
    expect(wrapper.text()).toContain('已选 2 条规则')
    expect(wrapper.text()).toContain('匹配 3 个候选模型')
    expect(wrapper.findAll('label').filter(row => row.text().includes('已由 Luna-* 匹配'))).toHaveLength(2)
    await search.setValue('v2')
    expect(wrapper.findAll('label')).toHaveLength(1)
    expect(wrapper.get('label').text()).toContain('已由 Luna-* 匹配')
    await wrapper.get('button[aria-label="取消选择 Luna-*"]').trigger('click')
    expect(wrapper.text()).toContain('匹配 1 个候选模型')
    expect(wrapper.get('label').text()).not.toContain('Luna-*')
    expect(config()).toEqual(['other'])
  })

  it('scopes select, invert and clear to search results and preserves unrelated rules', async () => {
    const { search, config, clickBulk, wrapper } = render()
    await search.setValue(' LUNA ')
    expect(wrapper.text()).toContain('仅操作这 3 项搜索结果')
    expect(wrapper.find('button[aria-label^="上移"]').exists()).toBe(false)
    await clickBulk(labels.selectAll)
    expect(config()).toEqual(['other', 'Luna-*', 'luna-v2', 'luna-v1'])
    await clickBulk(labels.clearAll)
    expect(config()).toEqual(['other'])
    await clickBulk(labels.invertSelection)
    expect(config()).toEqual(['other', 'Luna-*', 'luna-v2', 'luna-v1'])
    await search.setValue('absent')
    expect(wrapper.get('fieldset').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain(labels.noSearchMatches)
  })

  it('shows saved entries on error, supports retry and preserves edits while waiting', async () => {
    const { state, wrapper, config } = render({ unavailable: true })
    expect(wrapper.get('[role=status]').text()).toBe(labels.unavailable)
    expect(wrapper.text()).not.toContain('匹配 0 个候选模型')
    expect(wrapper.findAll('label')).toHaveLength(2)
    await wrapper.get('[role=status] + button').trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    await wrapper.setProps({ unavailable: false, loading: true })
    await wrapper.get('input[type=checkbox]').setValue(false)
    setModelAllowlistCandidates(state, ['luna-one', 'other'])
    await wrapper.setProps({ loading: false })
    expect(config()).toEqual(['Luna-*'])
    expect(wrapper.text()).toContain('匹配 1 个候选模型')
    expect(wrapper.text()).toContain('已由 Luna-* 匹配')
  })

  it('adds an exact rule by Enter, rejects duplicates and clears the search on success', async () => {
    const { custom, search, wrapper, config } = render()
    await search.setValue('other')
    await custom.setValue(' LUNA-* ')
    await custom.trigger('keydown.enter')
    expect(wrapper.get('[role=alert]').text()).toBe(labels.errors.duplicate)
    await custom.setValue('   exact-id ')
    await custom.trigger('keydown.enter')
    expect(wrapper.find('[role=alert]').exists()).toBe(false)
    expect(config()).toEqual(['other', 'Luna-*', 'exact-id'])
    expect((search.element as HTMLInputElement).value).toBe('')
    expect(wrapper.text()).toContain('已选 3 条规则')
    expect(wrapper.text()).toContain('匹配 3 个候选模型')
  })

  it('keeps the preview in listing order and deduplicates overlapping rules', async () => {
    const { wrapper, config } = render()
    const preview = () => wrapper.findAll('details ul:last-of-type').at(-1)?.findAll('li').map(item => item.text())
    expect(preview()).toEqual(['Other', 'luna-v2', 'luna-v1'])
    await wrapper.get('button[aria-label="上移 Luna-*"]').trigger('click')
    expect(config()).toEqual(['Luna-*', 'other'])
    expect(preview()).toEqual(['luna-v2', 'luna-v1', 'Other'])
    await wrapper.findAll('input[type=checkbox]')[2].setValue(true)
    expect(config()).toContain('luna-v2')
    expect(preview()).toEqual(['luna-v2', 'luna-v1', 'Other'])
  })
})
