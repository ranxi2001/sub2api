import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, shallowMount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import ProxySelector from '@/components/common/ProxySelector.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import zhResources from '@/i18n/locales/zh/admin/resources'
import type { Proxy } from '@/types'
import ProxiesView from '../ProxiesView.vue'

const { proxies, auth, copy, showError, showSuccess } = vi.hoisted(() => ({
  proxies: {
    list: vi.fn(), getAllWithCount: vi.fn(), update: vi.fn(),
    getNativeIpv6Status: vi.fn(), updateNativeIpv6: vi.fn(), allocateNativeIpv6: vi.fn()
  },
  auth: { isAdmin: true, user: { id: 41 } },
  copy: vi.fn(), showError: vi.fn(), showSuccess: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { proxies } }))
vi.mock('@/api/admin/autoConfig', () => ({ getAutoConfig: vi.fn().mockResolvedValue({ static_proxy_ids: [] }), saveOAuthProxyPool: vi.fn() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: copy }) }))
vi.mock('vue-router', () => ({ useRoute: () => ({ hash: '' }), useRouter: () => ({ replace: vi.fn() }) }))
enableAutoUnmount(afterEach)

const exit = { id: 8, name: 'Exit', protocol: 'ipv6', host: '2001:db8::8', port: 0, status: 'active' } as Proxy
const status = {
  configured: true, available: true, prefix: '2001:db8::/64', interface: 'eth0',
  ready: 4, pending: 2, auto_assign: false, static_pool_platform: 'openai'
}
function plugins() {
  return [createPinia(), createI18n({
    legacy: false, locale: 'zh', missingWarn: false, fallbackWarn: false,
    messages: { zh: { admin: { proxies: zhResources.proxies } } }
  })]
}
async function render(shared = plugins()) {
  const view = shallowMount(ProxiesView, { global: { plugins: shared, stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /></div>' },
    DataTable: {
      props: ['data'],
      template: '<div v-for="row in data" :key="row.id"><slot name="cell-address" :row="row" /><slot name="cell-actions" :row="row" /></div>'
    },
    BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
    Toggle: false,
    NewFeatureBadge: false,
    Select: {
      props: ['modelValue', 'options', 'placeholder'], emits: ['update:modelValue', 'change'],
      template: `<select :aria-label="placeholder" :value="modelValue" @change="$emit('update:modelValue', $event.target.value); $emit('change')">
        <option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option>
      </select>`
    }
  } } })
  await flushPromises()
  return view
}
beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  auth.isAdmin = true
  proxies.list.mockResolvedValue({ items: [exit], total: 1, pages: 1 })
  proxies.getAllWithCount.mockResolvedValue([exit, { id: 4, name: 'Regular', protocol: 'http', host: '[2001:db8::4]', port: 8080 }])
  proxies.getNativeIpv6Status.mockResolvedValue(status)
  proxies.allocateNativeIpv6.mockResolvedValue(exit)
  proxies.updateNativeIpv6.mockResolvedValue({ ...status, auto_assign: true })
})

describe('IPv6 management', () => {
  it('shows a short message without controls when no prefix is configured', async () => {
    proxies.getNativeIpv6Status.mockResolvedValueOnce({ configured: false })
    const card = (await render()).get('[data-testid="native-ipv6"]')
    expect(card.text()).toContain('尚未配置 IPv6 地址段')
    expect(card.find('[role="switch"]').exists()).toBe(false)
    expect(card.find('[data-testid="allocate-ipv6"]').exists()).toBe(false)
  })

  it('does not request or expose IPv6 settings to observers', async () => {
    auth.isAdmin = false
    const view = await render()
    expect(proxies.getNativeIpv6Status).not.toHaveBeenCalled()
    expect(view.find('[data-testid="native-ipv6"]').exists()).toBe(false)
  })

  it('shows counts and pool priority, saves the switch and preserves its previous state on failure', async () => {
    const card = (await render()).get('[data-testid="native-ipv6"]')
    for (const label of ['2001:db8::/64', 'eth0', '已就绪 4', '待恢复 2', 'IPv6 自动分配', 'openai', '优先用静态代理池']) {
      expect(card.text()).toContain(label)
    }
    const toggle = card.get('[role="switch"]')
    await toggle.trigger('click')
    await flushPromises()
    expect(proxies.updateNativeIpv6).toHaveBeenCalledWith(true)
    expect(showSuccess).toHaveBeenCalledWith('IPv6 设置已保存')
    expect(toggle.attributes('aria-checked')).toBe('true')
    proxies.updateNativeIpv6.mockRejectedValueOnce({ message: '保存失败' })
    await toggle.trigger('click')
    await flushPromises()
    expect(showError).toHaveBeenCalledWith('保存失败')
    expect(toggle.attributes('aria-checked')).toBe('true')
  })

  it('reports the reason and permits turning off automatic assignment during an outage', async () => {
    proxies.getNativeIpv6Status.mockResolvedValueOnce({ ...status, auto_assign: true, available: false, error: '网卡不可用' })
    const card = (await render()).get('[data-testid="native-ipv6"]')
    expect(card.get('[role="alert"]').text()).toContain('IPv6 未就绪 网卡不可用')
    expect(card.get('[data-testid="allocate-ipv6"]').attributes('disabled')).toBeDefined()
    await card.get('[role="switch"]').trigger('click')
    expect(proxies.updateNativeIpv6).toHaveBeenCalledWith(false)
  })

  it('deduplicates clicks, refreshes the list and counts after allocation and shows any failure', async () => {
    let finish!: (proxy: Proxy) => void
    proxies.allocateNativeIpv6.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = await render()
    const button = view.get('[data-testid="allocate-ipv6"]')
    await button.trigger('click')
    await button.trigger('click')
    expect(button.attributes('disabled')).toBeDefined()
    expect(proxies.allocateNativeIpv6).toHaveBeenCalledTimes(1)
    proxies.getNativeIpv6Status.mockResolvedValueOnce({ ...status, ready: 5 })
    finish(exit)
    await flushPromises()
    expect(proxies.list).toHaveBeenCalledTimes(2)
    expect(view.text()).toContain('已就绪 5')
    expect(showSuccess).toHaveBeenCalledWith('已分配 ipv6://[2001:db8::8]')
    proxies.allocateNativeIpv6.mockRejectedValueOnce({ message: '已用完' })
    await button.trigger('click')
    await flushPromises()
    expect(showError).toHaveBeenCalledWith('已用完')
    expect(button.attributes('disabled')).toBeUndefined()
  })

  it('filters the table and copies only the bracketed URL even from the context menu', async () => {
    const view = await render()
    await view.get('select[aria-label="全部协议"]').setValue('ipv6')
    await flushPromises()
    expect(proxies.list.mock.lastCall?.[2]).toMatchObject({ protocol: 'ipv6' })
    const url = 'ipv6://[2001:db8::8]'
    expect(view.get('code.code').text()).toBe(url)
    const button = view.get('button[title="复制代理 URL"]')
    await button.trigger('click')
    expect(copy).toHaveBeenCalledWith(url, '代理 URL 已复制')
    await button.trigger('contextmenu')
    const choices = view.findAll('button .font-mono')
    expect(choices.map(choice => choice.text())).toEqual([url])
    await choices[0].trigger('click')
    expect(copy.mock.lastCall?.[0]).toBe(url)
  })

  it('locks the endpoint and saves just the name and status even though the port is zero', async () => {
    const view = await render()
    await view.findAll('button').find(button => button.text() === 'common.edit')!.trigger('click')
    const form = view.get('#edit-proxy-form')
    expect(form.get('[data-testid="ipv6-locked"]').text()).toContain('只能改名称和状态')
    expect(form.findAll('input')).toHaveLength(1)
    expect(form.findAll('select')).toHaveLength(1)
    expect(form.text()).not.toContain(']:0')
    await form.get('input').setValue(' Renamed ')
    await form.get('select').setValue('inactive')
    await form.trigger('submit')
    await flushPromises()
    expect(proxies.update.mock.calls).toEqual([[8, { name: 'Renamed', status: 'inactive' }]])
  })

  it('does not allow manually creating IPv6 or choosing it as a backup', async () => {
    const view = await render()
    await view.findAll('button').find(button => button.text().includes('添加代理'))!.trigger('click')
    const form = view.get('#create-proxy-form')
    expect(form.find('option[value="ipv6"]').exists()).toBe(false)
    await form.findAll('select').at(-1)!.setValue('proxy')
    const backup = form.findAll('select').at(-1)!
    expect(backup.find('option[value="8"]').exists()).toBe(false)
    expect(backup.find('option[value="4"]').exists()).toBe(true)
  })

  it.each(['card', 'picker'])('shares dismissal from the %s across actual entries and later upgrades', async source => {
    const a = NEW_FEATURE_NOTICES.proxyExitObservation
    const b = NEW_FEATURE_NOTICES.nativeIpv6
    const c = 'future-feature-C'
    expect(b).toBe('native-ipv6-egress-v1')
    const badge = (noticeId: string, shared = plugins()) => mount(NewFeatureBadge, {
      props: { noticeId, userId: 41 }, global: { plugins: shared }
    })
    const old = badge(a)
    await old.get('button').trigger('click')
    old.unmount()

    async function entries() {
      const shared = plugins()
      const card = await render(shared)
      const picker = mount(ProxySelector, {
        props: { proxies: [], modelValue: null, nativeIpv6: { userId: 41, status, allocating: false, allocate: vi.fn() } },
        global: { plugins: shared, stubs: { Icon: true } }
      })
      await picker.get('.select-trigger').trigger('click')
      const find = (id: string) => card.findAllComponents(NewFeatureBadge).find(item => item.props('noticeId') === id)!
      return { card: find(b), picker: picker.getComponent(NewFeatureBadge), old: find(a), close: () => { card.unmount(); picker.unmount() } }
    }
    const current = await entries()
    expect(current.old.find('button').exists()).toBe(false)
    expect(current.card.find('button').exists()).toBe(true)
    expect(current.picker.props('noticeId')).toBe(b)
    expect(current.picker.find('button').exists()).toBe(true)
    await current[source as 'card' | 'picker'].get('button').trigger('click')
    expect(current.card.find('button').exists()).toBe(false)
    expect(current.picker.find('button').exists()).toBe(false)
    expect(proxies.allocateNativeIpv6).not.toHaveBeenCalled()
    current.close()

    const reloaded = await entries()
    expect(reloaded.card.find('button').exists()).toBe(false)
    expect(reloaded.picker.find('button').exists()).toBe(false)
    reloaded.close()
    const upgraded = plugins()
    expect(badge(c, upgraded).find('button').exists()).toBe(true)
    expect(badge(a, upgraded).find('button').exists()).toBe(false)
    expect(badge(b, upgraded).find('button').exists()).toBe(false)
  })
})
