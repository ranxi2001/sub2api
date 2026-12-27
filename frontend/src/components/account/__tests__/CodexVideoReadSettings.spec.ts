import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it, vi } from 'vitest'
import { probeVideoRead } from '@/api/admin/accounts'
import { createI18n } from 'vue-i18n'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import CodexVideoReadSettings from '../CodexVideoReadSettings.vue'

vi.mock('@/api/admin/accounts', () => ({ probeVideoRead: vi.fn() }))

it('shows cached video availability and checks only the saved API key on demand', async () => {
  const i18n = createI18n({ legacy: false, locale: 'zh', missingWarn: false, fallbackWarn: false })
  const extra = { codex_video_read_bridge: 'auto', codex_video_read_probe: { supported: false } }
  const view = mount(CodexVideoReadSettings, {
    props: { scope: 'edit', apiKey: true, account: { id: 17, extra }, mode: 'auto' },
    global: { plugins: [i18n], stubs: { Select: true } },
  })
  expect(view.text()).toContain('videoProbeUnavailable')
  expect(probeVideoRead).not.toHaveBeenCalled()
  vi.mocked(probeVideoRead).mockResolvedValueOnce({ checked_at: 1700000000, next_at: 1700086400, supported: true, http_status: 400 })
  await view.get('button').trigger('click')
  await flushPromises()
  expect(probeVideoRead).toHaveBeenCalledWith(17)
  expect(view.text()).toContain('videoProbeAvailable')
  await view.setProps({ connectionChanged: true })
  expect(view.text()).toContain('videoProbeOnSave')
  expect(view.find('button').exists()).toBe(false)
  view.unmount()
})

const scopes = ['create', 'edit', 'bulk', 'channel'] as const
const bridge = NEW_FEATURE_NOTICES.codexVideoReadBridge
const audio = NEW_FEATURE_NOTICES.codexVideoReadAudio
const auto = NEW_FEATURE_NOTICES.codexVideoAutoAudio

function mountSettings(userId: number, apiKey = false) {
  const pinia = createPinia()
  const i18n = createI18n({ legacy: false, locale: 'zh', missingWarn: false, fallbackWarn: false })
  return scopes.filter(scope => !apiKey || scope !== 'channel').map((scope) => mount(CodexVideoReadSettings, {
    props: { scope, userId, apiKey, mode: apiKey ? 'disabled' : 'inherit' },
    global: { plugins: [i18n, pinia], stubs: { Select: true, Toggle: true } },
  }))
}

describe('Codex video settings announcements', () => {
  it('announces auto detection independently across API key creation, editing and bulk editing', async () => {
    localStorage.clear()
    useNewFeatureNoticeStore(createPinia()).dismiss(41, NEW_FEATURE_NOTICES.apiKeyVideoRead)
    const views = mountSettings(41, true)
    const badge = '[data-testid="new-feature-badge"]'
    expect(views.map(view => view.findAll(badge).length)).toEqual([1, 1, 1])
    await views[2].get(badge).trigger('click')
    expect(views[2].find('input:checked').exists()).toBe(false)
    const reloaded = mountSettings(41, true)
    for (const view of [...views, ...reloaded]) {
      expect(view.find(badge).exists()).toBe(false)
      view.unmount()
    }
    const notices = useNewFeatureNoticeStore(createPinia())
    expect(notices.isDismissed(41, NEW_FEATURE_NOTICES.apiKeyVideoReadProbe)).toBe(true)
    expect(notices.isDismissed(41, 'future-video-feature')).toBe(false)
    localStorage.clear()
  })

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
