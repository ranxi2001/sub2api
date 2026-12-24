import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { useAccountProxies } from '@/composables/useAccountProxies'
import zhAccounts from '@/i18n/locales/zh/admin/accounts'
import zhResources from '@/i18n/locales/zh/admin/resources'
import type { Account, Proxy } from '@/types'
import ProxySelector from '../ProxySelector.vue'

const { getStatus, allocate, testProxy, auth } = vi.hoisted(() => ({
  getStatus: vi.fn(), allocate: vi.fn(), testProxy: vi.fn(), auth: { isAdmin: true, user: { id: 41 } }
}))
vi.mock('@/api/admin', () => ({ adminAPI: { proxies: { getNativeIpv6Status: getStatus, allocateNativeIpv6: allocate, testProxy } } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
enableAutoUnmount(afterEach)

const status = { configured: true, available: true, auto_assign: false }
const regular = { id: 1, name: 'Regular', host: '[2001:db8::1]', port: 3128, protocol: 'http', account_count: 4 } as Proxy
const exit = (id: number, count = 0) => ({
  id, name: 'Exit ' + id, protocol: 'ipv6', host: '2001:db8::' + id, port: 0, account_count: count, status: 'active'
} as Proxy)
const plugins = () => [createPinia(), createI18n({
  legacy: false, locale: 'zh', missingWarn: false, fallbackWarn: false,
  messages: { zh: { admin: { accounts: zhAccounts.accounts, proxies: zhResources.proxies } } }
})]

function render(account?: Partial<Account>) {
  const host = defineComponent({
    components: { ProxySelector },
    props: { show: Boolean, proxies: { type: Array, required: true }, account: Object },
    setup(props) {
      const selected = ref(account?.proxy_id ?? 1)
      const { proxyOptions, nativeIpv6 } = useAccountProxies(props as { show: boolean; proxies: Proxy[]; account?: Account })
      return { selected, proxyOptions, nativeIpv6 }
    },
    template: '<ProxySelector v-if="show" v-model="selected" :proxies="proxyOptions" :native-ipv6="nativeIpv6" /><output>{{ selected }}</output>'
  })
  return mount(host, {
    props: { show: true, proxies: [regular, exit(2, 2), exit(3)], account },
    global: { plugins: plugins(), stubs: { Icon: true } }
  })
}
beforeEach(() => {
  vi.resetAllMocks()
  auth.isAdmin = true
  getStatus.mockResolvedValue(status)
  allocate.mockResolvedValue(exit(4))
})

describe('single-account IPv6 picker', () => {
  it('merges once, selects the result and retains it after a catalog refresh without duplicating rows', async () => {
    let finish!: (value: Proxy) => void
    allocate.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = render()
    await flushPromises()
    await wrapper.get('.select-trigger').trigger('click')
    const button = wrapper.get('[data-testid="allocate-ipv6"]')
    expect(button.text()).toBe('分配 IPv6')
    await button.trigger('click')
    expect(button.attributes('disabled')).toBeDefined()
    await button.trigger('click')
    expect(allocate).toHaveBeenCalledTimes(1)
    finish(exit(4))
    await flushPromises()
    expect(wrapper.get('output').text()).toBe('4')
    expect(wrapper.get('.select-trigger').text()).toBe('Exit 4 (ipv6://[2001:db8::4])')
    await wrapper.get('.select-trigger').trigger('click')
    expect(wrapper.text()).toContain('ipv6://[2001:db8::3]')
    expect(wrapper.text()).not.toContain(']:0')
    await wrapper.setProps({ proxies: [regular, exit(4, 1)] })
    expect(wrapper.findAll('.select-option')).toHaveLength(3)
    expect(wrapper.findAll('.select-option')[2].text()).toContain('已分配')
  })

  it('keeps the original choice and reports the backend reason on failure', async () => {
    allocate.mockRejectedValueOnce({ response: { data: { detail: '地址段已用完' } } })
    const wrapper = render()
    await flushPromises()
    await wrapper.get('.select-trigger').trigger('click')
    await wrapper.get('[data-testid="allocate-ipv6"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('地址段已用完')
    expect(wrapper.get('output').text()).toBe('1')
    expect(wrapper.get('.select-trigger').text()).toBe('Regular (http://[2001:db8::1]:3128)')
    expect(wrapper.get('[data-testid="allocate-ipv6"]').attributes('disabled')).toBeUndefined()
  })

  it('prevents selecting an assigned IPv6 while still allowing shared ordinary proxies', async () => {
    const wrapper = render()
    await wrapper.get('.select-trigger').trigger('click')
    const [, shared, taken, unused] = wrapper.findAll('.select-option')
    expect(taken.attributes('aria-disabled')).toBe('true')
    expect(taken.text()).toContain('已分配')
    await taken.trigger('click')
    expect(wrapper.get('output').text()).toBe('1')
    expect(shared.attributes('aria-disabled')).toBe('false')
    await unused.trigger('click')
    expect(wrapper.get('output').text()).toBe('3')
  })

  it('recognizes the saved binding independently of the temporarily selected proxy and shadow count', async () => {
    const wrapper = render({ id: 17, proxy_id: 2, proxy: exit(2) })
    await wrapper.get('.select-trigger').trigger('click')
    await wrapper.findAll('.select-option')[1].trigger('click')
    await wrapper.get('.select-trigger').trigger('click')
    const own = wrapper.findAll('.select-option')[2]
    expect(own.text()).not.toContain('已分配')
    await own.trigger('click')
    expect(wrapper.get('output').text()).toBe('2')
    await wrapper.setProps({ proxies: [regular] })
    expect(wrapper.get('.select-trigger').text()).toContain('ipv6://[2001:db8::2]')
  })

  it.each(['unconfigured', 'failed'])('preserves regular selection when status is %s', async reason => {
    if (reason === 'failed') getStatus.mockRejectedValueOnce(new Error('offline'))
    else getStatus.mockResolvedValueOnce({ configured: false })
    const wrapper = render()
    await flushPromises()
    await wrapper.get('.select-trigger').trigger('click')
    expect(wrapper.find('[data-testid="allocate-ipv6"]').exists()).toBe(false)
    await wrapper.findAll('.select-option')[0].trigger('click')
    expect(wrapper.get('.select-trigger').text()).toBe('无代理')
    await wrapper.get('.select-trigger').trigger('click')
    await wrapper.findAll('.select-option')[1].trigger('click')
    expect(wrapper.get('output').text()).toBe('1')
  })

  it('disables allocation with the server reason when IPv6 is not ready', async () => {
    getStatus.mockResolvedValueOnce({ ...status, available: false, error: '网卡未就绪' })
    const wrapper = render()
    await flushPromises()
    await wrapper.get('.select-trigger').trigger('click')
    expect(wrapper.get('[data-testid="allocate-ipv6"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="alert"]').text()).toBe('网卡未就绪')
    expect(allocate).not.toHaveBeenCalled()
  })

  it('does not expose IPv6 options, batch tests or requests in the default shared selector', async () => {
    const wrapper = mount(ProxySelector, {
      props: { modelValue: null, proxies: [regular, exit(2)] }, global: { plugins: plugins(), stubs: { Icon: true } }
    })
    await wrapper.get('.select-trigger').trigger('click')
    expect(wrapper.find('[data-testid="allocate-ipv6"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('ipv6://')
    await wrapper.get('.batch-test-btn').trigger('click')
    expect(testProxy.mock.calls).toEqual([[1]])
    expect(getStatus).not.toHaveBeenCalled()
  })

  it('skips requests for non-admins and shadow accounts', async () => {
    render({ id: 11, parent_account_id: 7 })
    auth.isAdmin = false
    const wrapper = render()
    await wrapper.get('.select-trigger').trigger('click')
    expect(getStatus).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="allocate-ipv6"]').exists()).toBe(false)
  })
})
