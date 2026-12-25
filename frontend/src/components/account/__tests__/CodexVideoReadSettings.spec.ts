import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import CodexVideoReadSettings from '../CodexVideoReadSettings.vue'

const scopes = ['create', 'edit', 'bulk', 'channel'] as const
const bridge = NEW_FEATURE_NOTICES.codexVideoReadBridge
const audio = NEW_FEATURE_NOTICES.codexVideoReadAudio
const auto = NEW_FEATURE_NOTICES.codexVideoAutoAudio

function mountSettings(userId: number) {
  const pinia = createPinia()
  const i18n = createI18n({ legacy: false, locale: 'zh', missingWarn: false, fallbackWarn: false })
  return scopes.map((scope) => mount(CodexVideoReadSettings, {
    props: { scope, userId, mode: 'inherit' },
    global: { plugins: [i18n, pinia], stubs: { Select: true, Toggle: true } },
  }))
}

describe('Codex video settings announcements', () => {
  it('shares dismissals across entry points without toggling bulk options or hiding unrelated features', async () => {
    localStorage.clear()
    const old = NEW_FEATURE_NOTICES.vipAutoCredit
    useNewFeatureNoticeStore(createPinia()).dismiss(41, old)
    const views = mountSettings(41)
    const ids = (view: typeof views[number]) =>
      view.findAllComponents(NewFeatureBadge)
        .filter(badge => badge.find('button').exists())
        .map(badge => badge.props('noticeId'))
    const visible = [[bridge, audio, auto], [bridge, audio, auto], [bridge, audio, auto], [bridge]]
    expect(views.map(ids)).toEqual(visible)
    await views[3].get('[data-testid="new-feature-badge"]').trigger('click')
    expect(views.map(ids)).toEqual([[audio, auto], [audio, auto], [audio, auto], []])
    await views[2].get('[data-testid="new-feature-badge"]').trigger('click')
    expect(views.map(ids)).toEqual([[auto], [auto], [auto], []])
    views.forEach(view => view.unmount())
    const upgraded = mountSettings(41)
    expect(upgraded.map(ids)).toEqual([[auto], [auto], [auto], []])
    await upgraded[2].get('[data-testid="new-feature-badge"]').trigger('click')
    expect(upgraded.map(ids)).toEqual([[], [], [], []])
    expect(upgraded[2].findAll('input:checked')).toHaveLength(0)
    upgraded.forEach(view => view.unmount())

    const afterLogin = mountSettings(41)
    expect(afterLogin.map(ids)).toEqual([[], [], [], []])
    const notices = useNewFeatureNoticeStore(createPinia())
    expect(notices.isDismissed(41, old)).toBe(true)
    expect(notices.isDismissed(41, 'future-video-feature')).toBe(false)
    const otherAdmin = mountSettings(42)
    expect(otherAdmin.map(ids)).toEqual(visible)
    for (const view of [...afterLogin, ...otherAdmin]) view.unmount()
    localStorage.clear()
  })
})
