import { defineComponent } from 'vue'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ChannelMonitor } from '@/api/admin/channelMonitor'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import MonitorFormDialog from '@/components/admin/monitor/MonitorFormDialog.vue'

const { update } = vi.hoisted(() => ({ update: vi.fn() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41 } }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ cachedPublicSettings: null, showError: vi.fn(), showSuccess: vi.fn() }) }))
vi.mock('@/api/admin', () => ({ adminAPI: {
  channelMonitor: { update, create: vi.fn() },
  channelMonitorTemplate: { list: vi.fn().mockResolvedValue({ items: [] }) },
  accounts: { list: vi.fn().mockResolvedValue({ items: [] }), getById: vi.fn() },
} }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key }),
}))
const BaseDialog = defineComponent({ template: '<div><slot /><slot name="footer" /></div>' })
const wrappers: VueWrapper[] = []
const monitor = (stream = false, provider = 'openai') => ({
  id: 42, name: 'Stream probe fixture', provider, api_mode: 'responses', stream,
  check_mode: 'probe', endpoint: 'https://upstream.example.com', primary_model: 'fixture-model',
  extra_models: [], group_name: '', enabled: true, interval_seconds: 60, jitter_seconds: 0,
  template_id: null, extra_headers: {}, body_override_mode: 'off', body_override: null,
} as ChannelMonitor)
function mountDialog(value: ChannelMonitor | null = monitor()) {
  const pinia = createPinia()
  const wrapper = mount(MonitorFormDialog, {
    props: { show: true, monitor: value },
    global: { plugins: [pinia], stubs: {
      BaseDialog, Select: true, Toggle: true, ModelTagInput: true, ProviderIcon: true,
      MonitorKeyPickerDialog: true, MonitorAdvancedRequestConfig: true,
    } },
  })
  wrappers.push(wrapper)
  return { wrapper, pinia }
}
const selector = '[data-testid="monitor-stream-probe"]'
beforeEach(() => { localStorage.clear(); update.mockReset().mockResolvedValue({}) })
afterEach(() => { wrappers.forEach(w => w.unmount()); wrappers.length = 0 })

describe('MonitorFormDialog stream probe', () => {
  it('supports the Ollama Cloud provider inherited from production', async () => {
    const { wrapper } = mountDialog(monitor(true, 'ollama_cloud'))
    await flushPromises()
    expect((wrapper.get(selector).element as HTMLInputElement).checked).toBe(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(update).toHaveBeenCalledWith(42, expect.objectContaining({ stream: true }))
  })

  it('defaults off, saves on, and resets when an enabled monitor becomes a new form', async () => {
    const { wrapper } = mountDialog()
    await flushPromises()
    expect((wrapper.get(selector).element as HTMLInputElement).checked).toBe(false)
    await wrapper.get(selector).setValue(true)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(update).toHaveBeenCalledWith(42, expect.objectContaining({ stream: true }))
    await wrapper.setProps({ monitor: null })
    await wrapper.get('[data-testid="monitor-provider-openai"]').trigger('click')
    expect((wrapper.get(selector).element as HTMLInputElement).checked).toBe(false)
  })

  it('hides and saves false for unsupported providers', async () => {
    const { wrapper } = mountDialog(monitor(true, 'anthropic'))
    await flushPromises()
    expect(wrapper.find(selector).exists()).toBe(false)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(update).toHaveBeenCalledWith(42, expect.objectContaining({ stream: false }))
  })

  it('keeps a new notice visible after an older notice was dismissed and persists its own dismissal', async () => {
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify(['older-feature-fixture']))
    const { wrapper, pinia } = mountDialog()
    await flushPromises()
    const card = wrapper.get(selector).element.parentElement!
    expect(card.querySelector('[data-testid="new-feature-badge"]')).not.toBeNull()
    await wrapper.get('[for="monitor-stream-probe"] [data-testid="new-feature-badge"]').trigger('click')
    expect(card.querySelector('[data-testid="new-feature-badge"]')).toBeNull()
    expect(useNewFeatureNoticeStore(pinia).isDismissed(41, 'older-feature-fixture')).toBe(true)
    wrapper.unmount()
    wrappers.splice(wrappers.indexOf(wrapper), 1)
    const refreshed = mountDialog()
    await flushPromises()
    expect(refreshed.wrapper.find('[for="monitor-stream-probe"] [data-testid="new-feature-badge"]').exists()).toBe(false)
    const notices = useNewFeatureNoticeStore(refreshed.pinia)
    expect(notices.isDismissed(41, NEW_FEATURE_NOTICES.channelMonitorStreamProbe)).toBe(true)
    expect(notices.isDismissed(41, 'future-feature-fixture')).toBe(false)
  })
})
