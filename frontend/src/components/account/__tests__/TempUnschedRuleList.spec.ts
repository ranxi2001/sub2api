import { enableAutoUnmount, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { nextTick, reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import TempUnschedRuleList from '../TempUnschedRuleList.vue'
import type { TempUnschedRuleForm } from '../tempUnschedRuleForm'

enableAutoUnmount(afterEach)

const rule = (overrides: Partial<TempUnschedRuleForm> = {}): TempUnschedRuleForm => ({
  error_code: 529,
  keywords: 'overloaded, too many requests',
  duration_minutes: 60,
  description: '',
  scope: 'model',
  stream_timing: 'after_stream',
  stream_timing_explicit: true,
  trigger_count: 1,
  trigger_window_minutes: 5,
  ...overrides
})

function renderList(rules: TempUnschedRuleForm[], locale = 'en', reveal = false) {
  const state = reactive({ rules })
  const wrapper = mount(TempUnschedRuleList, {
    props: { rules: state.rules, userId: 41, reveal },
    // jsdom only reports v-show's display:none through getComputedStyle for attached elements.
    attachTo: document.body,
    global: {
      plugins: [createPinia(), createI18n({ legacy: false, locale, warnHtmlMessage: false, messages: { en, zh } })]
    }
  })
  return { wrapper, state }
}

const items = (wrapper: VueWrapper) => wrapper.findAll('[data-testid="temp-unsched-rule"]')
const toggles = (wrapper: VueWrapper) => wrapper.findAll('[data-testid="temp-unsched-rule-toggle"]')
const fields = (wrapper: VueWrapper) => wrapper.findAll('[data-testid="temp-unsched-rule-fields"]')
const summaries = (wrapper: VueWrapper) => wrapper.findAll('[data-testid="temp-unsched-rule-summary"]')
const isExpanded = (wrapper: VueWrapper, index: number) => toggles(wrapper)[index]!.attributes('aria-expanded') === 'true'

describe('TempUnschedRuleList', () => {
  it('collapses saved rules into compact summaries that still show every setting', () => {
    const { wrapper } = renderList([rule(), rule({ error_code: 429, keywords: 'rate limit', duration_minutes: 10, scope: 'account', stream_timing: 'before_stream', trigger_count: 3, trigger_window_minutes: 8 })])

    expect(wrapper.get('[data-testid="temp-unsched-rule-count"]').text()).toBe('Rules: 2')
    expect(items(wrapper)).toHaveLength(2)
    expect(toggles(wrapper).every((toggle) => toggle.attributes('aria-expanded') === 'false')).toBe(true)
    expect(fields(wrapper).every((body) => !body.isVisible())).toBe(true)

    const first = toggles(wrapper)[0]!.text()
    expect(first).toContain('Rule #1')
    expect(first).toContain('529')
    expect(first).toContain('overloaded, too many requests')
    expect(first).toContain('1× / 5 min')
    expect(first).toContain('Cooldown 60 min')
    expect(first).toContain('Model')
    expect(first).toContain('Also after stream starts')
    expect(summaries(wrapper)[0]!.get('[title="overloaded, too many requests"]').exists()).toBe(true)

    const second = toggles(wrapper)[1]!.text()
    expect(second).toContain('Rule #2')
    expect(second).toContain('429')
    expect(second).toContain('3× / 8 min')
    expect(second).toContain('Cooldown 10 min')
    expect(second).toContain('Account')
    expect(second).toContain('Before stream only')
  })

  it('labels a legacy rule as not set while showing the behaviour it keeps', () => {
    const { wrapper } = renderList([rule({ stream_timing_explicit: false }), rule()])

    expect(summaries(wrapper)[0]!.text()).toContain('Not set (current behavior: Also after stream starts)')
    expect(summaries(wrapper)[1]!.text()).not.toContain('Not set')
    expect(summaries(wrapper)[1]!.text()).toContain('Also after stream starts')
  })

  it('expands and collapses with a keyboard-reachable toggle and keeps edited values', async () => {
    const { wrapper, state } = renderList([rule()])
    const toggle = toggles(wrapper)[0]!
    expect(toggle.element.tagName).toBe('BUTTON')
    expect(toggle.attributes('title')).toBe('Expand rule #1')

    await toggle.trigger('click')
    expect(isExpanded(wrapper, 0)).toBe(true)
    expect(toggle.attributes('aria-controls')).toBe(fields(wrapper)[0]!.attributes('id'))
    expect(fields(wrapper)[0]!.isVisible()).toBe(true)
    expect(toggles(wrapper)[0]!.attributes('title')).toBe('Collapse rule #1')

    await fields(wrapper)[0]!.get('[data-testid="temp-unsched-trigger-count"]').setValue('4')
    expect(state.rules[0]!.trigger_count).toBe(4)
    expect(summaries(wrapper)[0]!.text()).toContain('4× / 5 min')

    await toggle.trigger('click')
    expect(isExpanded(wrapper, 0)).toBe(false)
    expect(fields(wrapper)[0]!.isVisible()).toBe(false)
    expect(state.rules[0]!.trigger_count).toBe(4)
  })

  it('moves and deletes without toggling and keeps the open rule open', async () => {
    const { wrapper, state } = renderList([rule(), rule({ error_code: 429 }), rule({ error_code: 503 })])
    const up = (index: number) => items(wrapper)[index]!.get('[data-testid="temp-unsched-rule-up"]')
    const down = (index: number) => items(wrapper)[index]!.get('[data-testid="temp-unsched-rule-down"]')

    expect(up(0).attributes('disabled')).toBeDefined()
    expect(up(0).attributes('aria-label')).toBe('Move rule #1 up')
    expect(down(2).attributes('disabled')).toBeDefined()
    expect(down(1).attributes('aria-label')).toBe('Move rule #2 down')

    await toggles(wrapper)[0]!.trigger('click')
    expect(isExpanded(wrapper, 0)).toBe(true)

    await down(0).trigger('click')
    expect(wrapper.emitted('move')).toEqual([[0, 1]])
    expect(isExpanded(wrapper, 0)).toBe(true)
    const moved = state.rules[1]!
    state.rules[1] = state.rules[0]!
    state.rules[0] = moved
    await nextTick()
    expect(summaries(wrapper)[0]!.text()).toContain('429')
    expect(isExpanded(wrapper, 0)).toBe(false)
    expect(isExpanded(wrapper, 1)).toBe(true)

    await up(1).trigger('click')
    expect(wrapper.emitted('move')).toEqual([[0, 1], [1, -1]])

    const remove = items(wrapper)[1]!.get('[data-testid="temp-unsched-rule-remove"]')
    expect(remove.attributes('aria-label')).toBe('Delete rule #2')
    await remove.trigger('click')
    expect(wrapper.emitted('remove')).toEqual([[1]])
    expect(isExpanded(wrapper, 0)).toBe(false)
    expect(isExpanded(wrapper, 1)).toBe(true)
  })

  it('opens a blank custom rule, keeps complete presets folded, and resets a replaced list', async () => {
    const { wrapper, state } = renderList([rule()])

    await toggles(wrapper)[0]!.trigger('click')
    state.rules.push(rule({ error_code: null, keywords: '', duration_minutes: 30 }))
    await nextTick()
    expect(isExpanded(wrapper, 0)).toBe(true)
    expect(isExpanded(wrapper, 1)).toBe(true)

    state.rules.push(rule({ error_code: 529, keywords: 'overloaded', duration_minutes: 60 }))
    await nextTick()
    expect(isExpanded(wrapper, 2)).toBe(false)
    expect(summaries(wrapper)[2]!.text()).toContain('529')

    state.rules.push(rule({ error_code: 429, keywords: 'rate limit', duration_minutes: 10 }), rule({ error_code: 503, keywords: 'unavailable', duration_minutes: 30 }))
    await nextTick()
    expect(isExpanded(wrapper, 3)).toBe(false)
    expect(isExpanded(wrapper, 4)).toBe(false)
    expect(wrapper.get('[data-testid="temp-unsched-rule-count"]').text()).toBe('Rules: 5')

    // Another account with the same number of rules, then a new blank rule: it must still open.
    state.rules = [rule({ error_code: 401 }), rule({ error_code: 403 }), rule({ error_code: 429 }), rule({ error_code: 502 }), rule({ error_code: 503 })]
    await wrapper.setProps({ rules: state.rules })
    await nextTick()
    expect(toggles(wrapper).every((toggle) => toggle.attributes('aria-expanded') === 'false')).toBe(true)
    expect(summaries(wrapper)[0]!.text()).toContain('401')
    state.rules.push(rule({ error_code: null, keywords: '', duration_minutes: 30 }))
    await nextTick()
    expect(isExpanded(wrapper, 5)).toBe(true)
    expect(toggles(wrapper).slice(0, 5).every((toggle) => toggle.attributes('aria-expanded') === 'false')).toBe(true)
  })

  it('opens a collapsed rule when native validation rejects one of its hidden inputs', async () => {
    const { wrapper, state } = renderList([rule(), rule({ error_code: 429 })])
    const code = fields(wrapper)[1]!.findAll('input[type="number"]')[0]!
    await code.setValue('99')
    expect(isExpanded(wrapper, 1)).toBe(false)

    code.element.dispatchEvent(new Event('invalid'))
    await nextTick()
    expect(isExpanded(wrapper, 1)).toBe(true)
    expect(items(wrapper)[1]!.attributes('data-incomplete')).toBe('true')
    expect(document.activeElement).toBe(code.element)
    expect(state.rules[1]!.error_code).toBe(99)
  })

  it('reveals incomplete rules after a failed submit and drops the flag once fixed', async () => {
    const { wrapper, state } = renderList([rule(), rule({ keywords: '', error_code: null })])

    expect(items(wrapper)[1]!.attributes('data-incomplete')).toBeUndefined()
    expect(summaries(wrapper)[1]!.text()).toContain('No error code')
    expect(summaries(wrapper)[1]!.text()).toContain('No keywords')
    expect(summaries(wrapper)[1]!.text()).toContain('Incomplete')

    await (wrapper.vm as unknown as { revealIncomplete: () => Promise<void> }).revealIncomplete()
    await nextTick()
    expect(isExpanded(wrapper, 0)).toBe(false)
    expect(isExpanded(wrapper, 1)).toBe(true)
    expect(items(wrapper)[0]!.attributes('data-incomplete')).toBeUndefined()
    expect(items(wrapper)[1]!.attributes('data-incomplete')).toBe('true')

    state.rules[1]!.keywords = 'unauthorized'
    state.rules[1]!.error_code = 401
    await nextTick()
    expect(items(wrapper)[1]!.attributes('data-incomplete')).toBeUndefined()
    expect(summaries(wrapper)[1]!.text()).not.toContain('Incomplete')
    expect(isExpanded(wrapper, 1)).toBe(true)
  })

  it('keeps one dismissible stream-timing badge per rule', () => {
    const { wrapper } = renderList([rule(), rule({ error_code: 429 })])
    const badges = wrapper
      .findAllComponents(NewFeatureBadge)
      .filter((badge) => badge.props('noticeId') === NEW_FEATURE_NOTICES.tempUnschedStreamCountWindow)
    expect(badges).toHaveLength(2)
    expect(badges.every((badge) => badge.props('userId') === 41)).toBe(true)
  })

  it('focuses only the first invalid input of a batch and still locates a later attempt', async () => {
    const { wrapper } = renderList([rule({ error_code: 99 }), rule({ trigger_count: 1001 })])
    const code = fields(wrapper)[0]!.findAll('input[type="number"]')[0]!
    const count = fields(wrapper)[1]!.get('[data-testid="temp-unsched-trigger-count"]')

    code.element.dispatchEvent(new Event('invalid'))
    count.element.dispatchEvent(new Event('invalid'))
    await nextTick()
    await nextTick()
    expect(isExpanded(wrapper, 0)).toBe(true)
    expect(isExpanded(wrapper, 1)).toBe(true)
    expect(document.activeElement).toBe(code.element)

    count.element.dispatchEvent(new Event('invalid'))
    await nextTick()
    await nextTick()
    expect(document.activeElement).toBe(count.element)
  })

  it('shows raw out-of-range inputs and an empty code instead of masking them', async () => {
    const { wrapper } = renderList([rule({ error_code: null, trigger_count: 0, trigger_window_minutes: 0 }), rule({ trigger_count: 1001 }), rule(), rule()])
    const code = (index: number) => items(wrapper)[index]!.get('[data-testid="temp-unsched-rule-code"]').text()
    const tag = (index: number) => summaries(wrapper)[index]!.text().includes('Incomplete')

    expect(code(0)).toBe('No error code')
    expect(summaries(wrapper)[0]!.text()).toContain('0× / 0 min')
    expect(tag(0)).toBe(true)
    expect(summaries(wrapper)[1]!.text()).toContain('1001× / 5 min')
    expect(tag(1)).toBe(true)

    // Emptied number inputs (v-model.number yields '') keep the saved defaults instead of reading as 0.
    await fields(wrapper)[2]!.get('[data-testid="temp-unsched-trigger-count"]').setValue('')
    await fields(wrapper)[2]!.get('[data-testid="temp-unsched-trigger-window"]').setValue('')
    expect(summaries(wrapper)[2]!.text()).toContain('1× / 1 min')
    expect(tag(2)).toBe(false)
    await fields(wrapper)[3]!.findAll('input[type="number"]')[0]!.setValue('')
    expect(code(3)).toBe('No error code')
    expect(tag(3)).toBe(true)
  })

  it('reveals incomplete rules when asked through the reveal flag, even after mounting late', async () => {
    const { wrapper } = renderList([rule(), rule({ keywords: '' })])
    expect(isExpanded(wrapper, 1)).toBe(false)

    await wrapper.setProps({ reveal: true })
    await nextTick()
    expect(isExpanded(wrapper, 1)).toBe(true)
    expect(wrapper.emitted('update:reveal')?.[0]).toEqual([false])

    // The list was not mounted when validation failed (OAuth step two); it must open the rows once it mounts.
    const late = renderList([rule(), rule({ keywords: '' })], 'en', true)
    expect(isExpanded(late.wrapper, 1)).toBe(true)
    expect(isExpanded(late.wrapper, 0)).toBe(false)
  })

  it('renders the same summaries and control labels in Chinese', async () => {
    const { wrapper } = renderList([rule({ stream_timing_explicit: false }), rule({ error_code: 429, scope: 'account', stream_timing: 'before_stream' })], 'zh')

    expect(wrapper.get('[data-testid="temp-unsched-rule-count"]').text()).toBe('2 条规则')
    const first = toggles(wrapper)[0]!.text()
    expect(first).toContain('规则 #1')
    expect(first).toContain('1 次 / 5 分钟')
    expect(first).toContain('冷却 60 分钟')
    expect(first).toContain('模型级')
    expect(first).toContain('未指定（按当前行为：流开始后也可以）')
    const second = summaries(wrapper)[1]!.text()
    expect(second).toContain('账户级')
    expect(second).toContain('仅流开始前')
    expect(second).not.toContain('未指定')
    expect(toggles(wrapper)[0]!.attributes('title')).toBe('展开规则 #1')
    expect(items(wrapper)[0]!.get('[data-testid="temp-unsched-rule-up"]').attributes('aria-label')).toBe('上移规则 #1')
    expect(items(wrapper)[1]!.get('[data-testid="temp-unsched-rule-remove"]').attributes('aria-label')).toBe('删除规则 #2')
  })
})
