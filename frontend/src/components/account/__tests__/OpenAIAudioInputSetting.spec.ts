import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import { isAudioInputDisabled, writeAudioInput } from '@/utils/openaiAudioInput'
import OpenAIAudioInputSetting from '../OpenAIAudioInputSetting.vue'

const badge = '[data-testid="new-feature-badge"]'
const notice = NEW_FEATURE_NOTICES.openaiAudioInputSwitch

function mountSetting(scope: 'create' | 'edit' | 'bulk', props: Record<string, unknown> = {}, pinia = createPinia()) {
  const i18n = createI18n({ legacy: false, locale: 'zh', missingWarn: false, fallbackWarn: false })
  return mount(OpenAIAudioInputSetting, {
    props: { scope, userId: 41, allowed: true, ...props },
    global: { plugins: [i18n, pinia] },
  })
}

describe('openaiAudioInput', () => {
  it('reads only an explicit opt-out on OpenAI accounts', () => {
    const account = (platform: string, value: unknown) =>
      ({ platform, extra: { audio_input_disabled: value } }) as Parameters<typeof isAudioInputDisabled>[0]
    expect(isAudioInputDisabled(account('openai', true))).toBe(true)
    for (const value of [false, null, 'true', undefined]) expect(isAudioInputDisabled(account('openai', value))).toBe(false)
    expect(isAudioInputDisabled(account('grok', true))).toBe(false)
    expect(isAudioInputDisabled(null)).toBe(false)
  })

  it.each([
    [true, false, { keep: 1 }],
    [false, false, { keep: 1, audio_input_disabled: true }],
    [true, true, { keep: 1, audio_input_disabled: false }],
    [false, true, { keep: 1, audio_input_disabled: true }],
  ])('writes allowed=%s bulk=%s without touching other keys', (allowed, bulk, expected) => {
    const extra: Record<string, unknown> = { keep: 1, audio_input_disabled: true }
    writeAudioInput(extra, allowed, bulk)
    expect(extra).toEqual(expected)
  })
})

describe('OpenAIAudioInputSetting', () => {
  beforeEach(() => localStorage.clear())

  it('names the result of a bulk edit and stays inert until it is opted in', async () => {
    const view = mountSetting('bulk')
    const status = () => view.get('[role="status"]').text()
    const toggle = view.get('[data-testid="bulk-audio-input-toggle"]')
    expect(status()).toContain('audioInputUnchanged')
    expect(toggle.attributes('disabled')).toBeDefined()
    await view.get('[data-testid="bulk-audio-input-apply"]').setValue(true)
    expect(view.emitted('update:apply')).toEqual([[true]])
    await view.setProps({ apply: true })
    expect(status()).toContain('audioInputAllowed')
    await toggle.trigger('click')
    expect(view.emitted('update:allowed')).toEqual([[false]])
    await view.setProps({ allowed: false })
    expect(status()).toContain('audioInputDisabled')
  })

  it('shares one announcement across create, edit and bulk without hiding other features', async () => {
    const other = NEW_FEATURE_NOTICES.codexVideoReadBridge
    const pinia = createPinia()
    useNewFeatureNoticeStore(pinia).dismiss(41, other)
    const views = (['create', 'edit', 'bulk'] as const).map(scope => mountSetting(scope, {}, pinia))
    expect(views.map(view => view.find(badge).exists())).toEqual([true, true, true])
    await views[2].get(badge).trigger('click')
    expect(views.map(view => view.find(badge).exists())).toEqual([false, false, false])
    expect(views[2].emitted('update:apply')).toBeUndefined()
    // A new store stands for a reload or another sign-in in the same browser.
    expect(mountSetting('edit').find(badge).exists()).toBe(false)
    expect(mountSetting('edit', { userId: 42 }).find(badge).exists()).toBe(true)
    const reloaded = useNewFeatureNoticeStore(createPinia())
    expect([notice, other, 'a-later-feature'].map(id => reloaded.isDismissed(41, id))).toEqual([true, true, false])
    expect(Object.values(NEW_FEATURE_NOTICES).filter(id => id === notice)).toHaveLength(1)
  })
})
