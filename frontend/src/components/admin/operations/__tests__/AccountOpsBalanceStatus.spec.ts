import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import Status from '../AccountOpsBalanceStatus.vue'
import { getUpstreamBillingProbeSettings, setUpstreamBillingProbeEnabled } from '@/api/admin/accounts'
import { refreshAccountOpsBalance } from '@/api/admin/accountOps'
import type { AccountOpsThresholdAccount } from '@/api/admin/accountOps'
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/admin/accounts', () => ({ getUpstreamBillingProbeSettings: vi.fn(), setUpstreamBillingProbeEnabled: vi.fn() }))
vi.mock('@/api/admin/accountOps', () => ({ refreshAccountOpsBalance: vi.fn() }))
const account: AccountOpsThresholdAccount = { account_id: 1, account_name: 'Demo', platform: 'openai', type: 'apikey', unit: 'USD', balance: null, balance_status: 'stale', received_at: '2026-01-01T00:00:00Z', probe_enabled: false, last_known_balance: 42, usage_windows: [] }
const create = () => mount(Status, { props: { accounts: [account] } })
beforeEach(() => { vi.resetAllMocks(); vi.mocked(getUpstreamBillingProbeSettings).mockResolvedValue({ enabled: true, interval_minutes: 30 }) })
describe('balance collection recovery', () => {
  it.each(['ok', 'stale', 'failed'] as const)('refreshes an enabled CN fallback with %s status without consulting the global enable guard', async balance_status => {
    vi.mocked(getUpstreamBillingProbeSettings).mockResolvedValue({ enabled: false, interval_minutes: 30 })
    vi.mocked(refreshAccountOpsBalance).mockResolvedValue({ account_id: 1, balance_status: 'ok' })
    const wrapper = mount(Status, { props: { accounts: [{ ...account, platform: 'deepseek', unit: 'CNY', probe_enabled: true, balance_status }] } })
    await wrapper.get('button').trigger('click'); await flushPromises()
    expect(getUpstreamBillingProbeSettings).not.toHaveBeenCalled()
    expect(setUpstreamBillingProbeEnabled).not.toHaveBeenCalled()
    expect(refreshAccountOpsBalance).toHaveBeenCalledWith(1)
    expect(wrapper.find('[role="status"]').exists()).toBe(false)
    expect(wrapper.emitted('updated')).toHaveLength(1)
    wrapper.unmount()
  })
  it('explains disabled collection and keeps historical balances labelled', () => {
    const wrapper = create()
    expect(wrapper.text()).toContain('accountOps.collectionDisabled')
    expect(wrapper.text()).toContain('accountOps.lastKnownBalance')
    expect(wrapper.text()).toContain('accountOps.sampleTime')
    expect(refreshAccountOpsBalance).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('enables only the chosen account before probing and reloads after an unsupported response', async () => {
    vi.mocked(refreshAccountOpsBalance).mockResolvedValue({ account_id: 1, balance_status: 'unsupported' })
    const wrapper = create()
    await wrapper.get('button').trigger('click'); await flushPromises()
    expect(setUpstreamBillingProbeEnabled).toHaveBeenCalledTimes(1)
    expect(setUpstreamBillingProbeEnabled).toHaveBeenCalledWith(1, true)
    expect(refreshAccountOpsBalance).toHaveBeenCalledTimes(1)
    expect(refreshAccountOpsBalance).toHaveBeenCalledWith(1)
    expect(vi.mocked(setUpstreamBillingProbeEnabled).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(refreshAccountOpsBalance).mock.invocationCallOrder[0]!)
    expect(wrapper.text()).toContain('accountOps.balanceUnsupportedHint')
    expect(wrapper.emitted('updated')).toHaveLength(1)
    wrapper.unmount()
  })
  it('does not silently enable global collection', async () => {
    vi.mocked(getUpstreamBillingProbeSettings).mockResolvedValue({ enabled: false, interval_minutes: 30 })
    const wrapper = create()
    await wrapper.get('button').trigger('click'); await flushPromises()
    expect(setUpstreamBillingProbeEnabled).not.toHaveBeenCalled()
    expect(refreshAccountOpsBalance).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('accountOps.collectionGloballyDisabled')
    wrapper.unmount()
  })
  it('reloads the saved toggle even if the subsequent probe fails', async () => {
    vi.mocked(refreshAccountOpsBalance).mockRejectedValue(new Error('offline failure'))
    const wrapper = create()
    await wrapper.get('button').trigger('click'); await flushPromises()
    expect(setUpstreamBillingProbeEnabled).toHaveBeenCalledOnce()
    expect(wrapper.emitted('updated')).toHaveLength(1)
    expect(wrapper.get('[role="status"]').text()).toBeTruthy()
    wrapper.unmount()
  })
  it('blocks duplicate actions and stops the probe after leaving during enable', async () => {
    let resolve!: () => void
    vi.mocked(setUpstreamBillingProbeEnabled).mockImplementation(() => new Promise<void>(done => { resolve = done }))
    const wrapper = create()
    await wrapper.get('button').trigger('click'); await flushPromises()
    expect(wrapper.get('button').attributes('disabled')).toBeDefined()
    wrapper.unmount(); resolve(); await flushPromises()
    expect(refreshAccountOpsBalance).not.toHaveBeenCalled()
  })
})

it('uses the provider balance source without probing an individual key', () => {
  const wrapper = mount(Status, { props: { accounts: [{ ...account, provider_id: 7 }] } })
  expect(wrapper.get('a[href="/admin/channel-operations"]').exists()).toBe(true)
  expect(wrapper.find('button').exists()).toBe(false)
  expect(refreshAccountOpsBalance).not.toHaveBeenCalled()
})

it.each(['deepseek', 'kimi'])('enables %s explicitly, refreshes, then displays only the reloaded CNY zero', async platform => {
  vi.mocked(refreshAccountOpsBalance).mockResolvedValue({ account_id: 1, balance_status: 'ok' })
  const cn = { ...account, platform, unit: 'CNY' }
  const wrapper = mount(Status, { props: { accounts: [cn] } })
  expect(refreshAccountOpsBalance).not.toHaveBeenCalled()
  await wrapper.get('button').trigger('click'); await flushPromises()
  expect(setUpstreamBillingProbeEnabled).toHaveBeenCalledWith(1, true)
  expect(vi.mocked(setUpstreamBillingProbeEnabled).mock.invocationCallOrder[0]).toBeLessThan(vi.mocked(refreshAccountOpsBalance).mock.invocationCallOrder[0]!)
  expect(wrapper.emitted('updated')).toHaveLength(1)
  expect(wrapper.text()).toContain('accountOps.lastKnownBalance')
  await wrapper.setProps({ accounts: [{ ...cn, probe_enabled: true, balance_status: 'ok', balance: 0, last_known_balance: undefined }] })
  expect(wrapper.text()).toContain('0.00 CNY')
  expect(wrapper.text()).not.toContain('accountOps.lastKnownBalance')
  expect(wrapper.text()).not.toContain('accountOps.collectionDisabled')
  expect(refreshAccountOpsBalance).toHaveBeenCalledTimes(1)
  wrapper.unmount()
})

it('reports rejected or failed CN collection and reloads without promoting historical zero', async () => {
  vi.mocked(refreshAccountOpsBalance).mockResolvedValue({ account_id: 1, balance_status: 'failed' })
  const cn = { ...account, platform: 'deepseek', probe_enabled: true, unit: 'USD', last_known_balance: 0 }
  const wrapper = mount(Status, { props: { accounts: [cn] } })
  await wrapper.get('button').trigger('click'); await flushPromises()
  expect(wrapper.text()).toContain('accountOps.balanceRefreshFailed')
  expect(wrapper.emitted('updated')).toHaveLength(1)
  await wrapper.setProps({ accounts: [{ ...cn, balance_status: 'failed' }] })
  expect(wrapper.text()).toContain('accountOps.observations.failed')
  expect(wrapper.text()).toContain('accountOps.lastKnownBalance')
  expect(wrapper.find('p.font-mono').exists()).toBe(false)
  expect(setUpstreamBillingProbeEnabled).not.toHaveBeenCalled()
  wrapper.unmount()
})

it('leaves CN collection disabled when explicit enable fails', async () => {
  vi.mocked(setUpstreamBillingProbeEnabled).mockRejectedValue(new Error('enable failed'))
  const wrapper = mount(Status, { props: { accounts: [{ ...account, platform: 'kimi' }] } })
  await wrapper.get('button').trigger('click'); await flushPromises()
  expect(refreshAccountOpsBalance).not.toHaveBeenCalled()
  expect(wrapper.emitted('updated')).toHaveLength(1)
  expect(wrapper.find('[role="status"]').exists()).toBe(true)
  wrapper.unmount()
})
