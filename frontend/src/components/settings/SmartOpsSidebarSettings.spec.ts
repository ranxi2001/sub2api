import { mount, RouterLinkStub } from '@vue/test-utils'
import fields from '@/utils/settingsFields'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { defineComponent, nextTick, ref } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import Panel from './SmartOpsSidebarSettings.vue'
import Badge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { DEFAULT_SMART_OPS_HIDDEN_MENU_ITEMS, SMART_OPS_MENU_ITEMS } from '@/constants/smartOpsMenu'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'

vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41 } }) }))
const settings = {
  catfk_enabled: true, affiliate_enabled: false, agent_reseller_enabled: false, support_ticket_enabled: false,
  channel_monitor_enabled: false, available_channels_enabled: true, payment_enabled: false, subscription_enabled: true,
  plugin_management_enabled: false, risk_control_enabled: false, request_capture_enabled: false,
}
const props = { hidden: [], modelValue: [], settings }
function setup(locale = 'zh') {
  const pinia = createPinia()
  return { pinia, global: { stubs: { RouterLink: RouterLinkStub }, plugins: [pinia, createI18n({ legacy: false, locale, messages: { zh, en } })] } }
}
beforeEach(() => localStorage.clear())
describe('smart operations sidebar settings', () => {
  it('edits smart operations without touching user or admin visibility', async () => {
    const Harness = defineComponent({
      components: { Panel },
      setup: () => ({ settings, menus: ref(['/connect']), hidden: ref<string[]>([...DEFAULT_SMART_OPS_HIDDEN_MENU_ITEMS, '/admin/future-entry']) }),
      template: '<form><Panel v-model="hidden" v-model:hidden="menus" :settings="settings"/></form>',
    })
    const wrapper = mount(Harness, { global: setup().global })
    const total = SMART_OPS_MENU_ITEMS.length
    const visible = SMART_OPS_MENU_ITEMS.filter(item => !wrapper.vm.hidden.includes(item.path)).length
    expect(wrapper.findAll('[role="switch"]')).toHaveLength(total + 10)
    expect(wrapper.findAll('details [role="switch"][aria-checked="true"]')).toHaveLength(visible)
    expect(wrapper.text()).toContain(`已选择 ${visible} / ${total} 个入口`)
    expect(wrapper.findAll('button').every(button => button.attributes('type') === 'button')).toBe(true)
    expect(wrapper.get('#smart-ops-sidebar-overview').attributes('aria-checked')).toBe('false')
    await wrapper.get('#smart-ops-sidebar-overview').trigger('click')
    expect(wrapper.vm.hidden).not.toContain('/admin/qqbot/overview')
    await wrapper.get('#smart-ops-sidebar-overview').trigger('click')
    expect(wrapper.vm.hidden).toContain('/admin/qqbot/overview')
    for (const former of ['channel-operations', 'account-ops']) {
      expect(wrapper.find(`#smart-ops-sidebar-${former}`).exists()).toBe(false)
    }
    for (const path of ['profit-operations', 'ai-ops']) {
      await wrapper.get('#smart-ops-sidebar-' + path).trigger('click')
      expect(wrapper.vm.hidden).toContain('/admin/' + path)
    }
    await wrapper.get('#smart-ops-sidebar-proxies').trigger('click')
    const channelConfig = wrapper.get('#smart-ops-sidebar-channel-config')
    expect(channelConfig.attributes('aria-label')).toBe('渠道管理')
    expect(channelConfig.attributes('aria-checked')).toBe('true')
    await channelConfig.trigger('click')
    expect(wrapper.vm.hidden).toContain('/admin/channel-config')
    expect(channelConfig.attributes('aria-checked')).toBe('false')
    expect(wrapper.get('#smart-ops-sidebar-token-guard-v2').attributes('aria-checked')).toBe('true')
    await wrapper.findAll('button').find(button => button.text() === '全部隐藏')!.trigger('click')
    expect(SMART_OPS_MENU_ITEMS.every(item => wrapper.vm.hidden.includes(item.path))).toBe(true)
    await wrapper.findAll('button').find(button => button.text() === '全部显示')!.trigger('click')
    expect(wrapper.vm.hidden).toEqual(['/admin/future-entry'])
    expect(wrapper.findAll('details [role="switch"]').every(toggle => toggle.attributes('aria-checked') === 'true')).toBe(true)
    expect(wrapper.vm.menus).toEqual(['/connect', '/admin/proxies'])
  })
  it('links to real settings fields and reflects the current draft without extra switches', async () => {
    const wrapper = mount(Panel, { props, global: setup().global })
    const links = wrapper.findAllComponents(RouterLinkStub)
    expect(links.map(link => link.props('to'))).toContain('/admin/pelican-tests')
    for (const link of links) {
      const url = new URL(String(link.props('to')), 'http://localhost')
      const id = url.searchParams.get('field')
      if (id) expect(fields.some(field => field.id === id && field.tab === url.searchParams.get('tab')), id).toBe(true)
    }
    const catfk = links.find(link => String(link.props('to')).includes('payment.catfkEnabled'))!
    expect(catfk.element.parentElement?.textContent).toContain('已启用')
    await wrapper.setProps({ settings: { ...settings, catfk_enabled: false } })
    expect(catfk.element.parentElement?.textContent).toContain('未启用')
    expect(wrapper.emitted('update:hidden')).toBeUndefined()
  })
  it.each(['zh', 'en'])('renders translated labels and scope explanation in %s', locale => {
    const wrapper = mount(Panel, { props, global: setup(locale).global })
    expect(wrapper.text()).not.toMatch(/admin\.settings\.|\.title\b/)
    expect(wrapper.text()).toContain(String(SMART_OPS_MENU_ITEMS.length))
  })
  it('shares its new notice ID and keeps dismissals across refresh without hiding future notices', async () => {
    const { pinia, global } = setup()
    const A = NEW_FEATURE_NOTICES.smartOpsSidebar
    const B = NEW_FEATURE_NOTICES.sidebarVisibility
    const C = 'fixture-future-sidebar-announcement'
    useNewFeatureNoticeStore(pinia).dismiss(41, A)
    const wrapper = mount(Panel, { props, global })
    const other = mount(Badge, { props: { noticeId: B, userId: 41 }, global })
    expect(wrapper.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
    await wrapper.get('[data-testid="new-feature-badge"]').trigger('click')
    await nextTick()
    expect(other.find('[data-testid="new-feature-badge"]').exists()).toBe(false)
    const refreshed = useNewFeatureNoticeStore(createPinia())
    expect(refreshed.isDismissed(41, A)).toBe(true)
    expect(refreshed.isDismissed(41, B)).toBe(true)
    expect(refreshed.isDismissed(41, C)).toBe(false)
    expect(refreshed.isDismissed(42, B)).toBe(false)
  })
})
