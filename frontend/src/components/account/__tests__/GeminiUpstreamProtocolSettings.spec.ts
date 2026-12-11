import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { describe, expect, it } from 'vitest'
import Settings from '../GeminiUpstreamProtocolSettings.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import { emptyGeminiProtocolURLs } from '@/utils/geminiUpstreamProtocol'
import en from '@/i18n/locales/en'

const i18n = () => createI18n({ legacy: false, locale: 'en', messages: { en } })
const render = (pinia = createPinia()) => mount(Settings, { props: { modelValue: 'gemini', urls: emptyGeminiProtocolURLs(), userId: 41 }, global: { plugins: [pinia, i18n()] } })
describe('Gemini upstream protocol controls', () => {
  it('offers native, three compatible protocols and adaptive endpoints', async () => {
    const w = render()
    expect(w.findAll('option').map(option => option.attributes('value'))).toEqual(['gemini', 'chat_completions', 'responses', 'anthropic', 'adaptive'])
    await w.get('select').setValue('adaptive')
    expect(w.emitted('update:modelValue')?.[0]).toEqual(['adaptive'])
    await w.setProps({ modelValue: 'adaptive' })
    expect(w.findAll('input')).toHaveLength(4)
    await w.findAll('input')[2].setValue('https://responses.example')
    expect(w.emitted('update:urls')?.[0]).toEqual([{ ...emptyGeminiProtocolURLs(), responses: 'https://responses.example' }])
    w.unmount()
  })
  it('shares dismissal across create/edit entries and retains it after reload without hiding later features', async () => {
    localStorage.clear()
    const A = NEW_FEATURE_NOTICES.crossPlatformGatewayAccounts, B = NEW_FEATURE_NOTICES.geminiUpstreamProtocols
    const pinia = createPinia()
    useNewFeatureNoticeStore(pinia).dismiss(41, A)
    const first = render(pinia), second = render(pinia)
    expect(first.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
    await first.get('[data-testid="new-feature-badge"]').trigger('click')
    expect(second.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    first.unmount(); second.unmount()
    const reloaded = createPinia(), third = render(reloaded)
    expect(third.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    expect(useNewFeatureNoticeStore(reloaded).isDismissed(41, A)).toBe(true)
    expect(useNewFeatureNoticeStore(reloaded).isDismissed(41, B)).toBe(true)
    const future = mount(NewFeatureBadge, { props: { noticeId: 'future-gemini-feature-c', userId: 41 }, global: { plugins: [reloaded, i18n()] } })
    expect(future.find('button').exists()).toBe(true)
    third.unmount(); future.unmount()
  })
})
