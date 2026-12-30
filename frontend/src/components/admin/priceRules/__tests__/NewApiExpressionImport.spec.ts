import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { afterEach, describe, expect, it, vi } from 'vitest'
import common from '@/i18n/locales/en/common'
import en from '@/i18n/locales/en/priceCatalog'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import NewApiExpressionImport from '../NewApiExpressionImport.vue'

vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41 } }) }))
const i18n = createI18n({ legacy: false, locale: 'en', messages: { en: { ...common, priceCatalog: en } } })
const initial = 'base * 1.25'
const render = (currency = 'USD', pinia = createPinia()) => mount(NewApiExpressionImport, {
  props: { modelValue: initial, timezone: 'UTC', currency },
  global: { plugins: [pinia, i18n] }
})
const open = '[data-testid="import-new-api"]'
const source = '[data-testid="new-api-source"]'
const apply = '[data-testid="apply-new-api"]'
const undo = '[data-testid="undo-new-api"]'
const replace = 'update:modelValue'
const badge = '[data-testid="new-feature-badge"]'

describe('New API import', () => {
  afterEach(() => localStorage.clear())
  it('only edits the draft after a complete translation and confirmation, then allows undo', async () => {
    const view = render()
    await view.get(open).trigger('click')
    await view.get(source).setValue('tier("ok", fixed(0.2))')
    expect(view.get('[data-testid="new-api-preview"]').text()).toBe('label("ok", 0.2 * requests)')
    await view.get(source).setValue('tier("ok", fixed(0.2)) ||| rule("x", 1)')
    expect(view.get('[role="alert"]').text()).toContain('request multipliers')
    expect(view.get(apply).attributes('disabled')).toBeDefined()
    await view.get('[data-testid="cancel-new-api"]').trigger('click')
    expect(view.emitted(replace)).toBeUndefined()
    await view.get(open).trigger('click')
    expect(view.get<HTMLTextAreaElement>(source).element.value).toBe('')
    await view.get(source).setValue('tier("free", fixed(0))')
    await view.get(apply).trigger('click')
    const converted = 'label("free", 0 * requests)'
    expect(view.emitted(replace)).toEqual([[converted]])
    await view.setProps({ modelValue: converted })
    await view.get(undo).trigger('click')
    expect(view.emitted(replace)).toEqual([[converted], [initial]])
    view.unmount()
  })

  it('rejects a different ledger and rechecks time zones before applying', async () => {
    const view = render('CNY')
    await view.get(open).trigger('click')
    expect(view.text()).toContain('CNY')
    expect(view.find(apply).exists()).toBe(false)
    await view.setProps({ currency: 'USD' })
    await view.get(source).setValue('hour("UTC") < 5 ? tier("a", p) : tier("b", c)')
    expect(view.get(apply).attributes('disabled')).toBeUndefined()
    await view.setProps({ timezone: 'Asia/Shanghai' })
    expect(view.get(apply).attributes('disabled')).toBeDefined()
    expect(view.emitted(replace)).toBeUndefined()
    view.unmount()
  })

  it('shares dismissal within the admin and does not revive earlier notices', async () => {
    const { priceRules: a, newApiExpressionImport: b } = NEW_FEATURE_NOTICES
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([a]))
    const pinia = createPinia()
    const first = render('USD', pinia)
    const other = render('USD', pinia)
    expect(first.getComponent(NewFeatureBadge).props('noticeId')).toBe(b)
    expect(other.find(badge).exists()).toBe(true)
    await first.get(badge).trigger('click')
    expect(first.find(badge).exists()).toBe(false)
    expect(other.find(badge).exists()).toBe(false)
    first.unmount()
    other.unmount()
    const reloaded = render()
    expect(reloaded.find(badge).exists()).toBe(false)
    reloaded.unmount()
    for (const id of [a, b, 'next-import-v2']) {
      const notice = mount(NewFeatureBadge, {
        props: { userId: 41, noticeId: id }, global: { plugins: [createPinia(), i18n] }
      })
      expect(notice.find(badge).exists()).toBe(id === 'next-import-v2')
      await notice.setProps({ userId: 42 })
      expect(notice.find(badge).exists()).toBe(true)
      notice.unmount()
    }
  })
})
