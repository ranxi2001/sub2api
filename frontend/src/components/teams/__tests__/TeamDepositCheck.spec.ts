import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { TeamDepositPreview } from '@/types/teams'
import TeamDepositCheck from '../TeamDepositCheck.vue'

const api = vi.hoisted(() => ({ depositPreview: vi.fn() }))
vi.mock('@/api/teams', () => ({ teamsAPI: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const ready: TeamDepositPreview = {
  balance: 96, frozen_balance: 4, reserved_amount: 6, available: 89.99999999,
  pending_debits: 0.00000001, waiting_requests: 0, active_requests: 1,
  review_requests: 0, frozen_mismatch: false,
}
const waiting = { ...ready, available: 88.99999999, waiting_requests: 1, estimated_amount: 1 }

function panel() {
  return mount(defineComponent({
    components: { TeamDepositCheck },
    props: { teamId: { type: Number, default: 7 }, amount: { type: Number, default: 10 }, busy: Boolean },
    setup: () => ({ preview: ref<TeamDepositPreview | null>(null) }),
    template: `<TeamDepositCheck v-model="preview" :team-id="teamId" :amount="amount" :busy="busy" />`,
  }))
}

afterEach(() => {
  vi.useRealTimers()
  vi.resetAllMocks()
})

describe('Team deposit preview', () => {
  it('distinguishes historical holds from live traffic while showing available funds', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    api.depositPreview.mockResolvedValueOnce({
      ...waiting, review_requests: 26, legacy_review_requests: 26, waiting_requests: 8,
    }).mockResolvedValueOnce(waiting)
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('[data-testid="deposit-available"]').text()).toBe('$88.99999999')
    expect(wrapper.text()).toContain('depositFunds.legacy')
    expect(wrapper.text()).toContain('depositFunds.waiting')
    expect(wrapper.text()).not.toContain('depositFunds.review')
    expect(wrapper.find('[data-testid="deposit-wait"]').exists()).toBe(false)
    await wrapper.get('[data-testid="deposit-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="deposit-legacy"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('blocks inconsistent billing even when there are no review requests', async () => {
    api.depositPreview.mockResolvedValueOnce({ ...ready, billing_mismatch: true, available: 0 })
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('[data-testid="deposit-available"]').text()).toBe('—')
    expect(wrapper.get('[role="alert"]').text()).toContain('depositFunds.billingMismatch')
    wrapper.unmount()
  })

  it('uses the server limit, shows small amounts and checks edits without sending them', async () => {
    api.depositPreview.mockResolvedValue(ready)
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('[data-testid="deposit-available"]').text()).toBe('$89.99999999')
    expect(wrapper.text()).toContain('$0.00000001')
    expect(wrapper.text()).toContain('$86.00')
    await wrapper.setProps({ amount: 90 })
    expect(wrapper.get('[role="alert"]').text()).toContain('depositFunds.exceeds')
    expect(api.depositPreview).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('shows an estimate immediately and updates it after settlement', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    api.depositPreview.mockResolvedValueOnce(waiting).mockResolvedValue(ready)
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('[data-testid="deposit-available"]').text()).toBe('$88.99999999')
    expect(wrapper.text()).toContain('depositFunds.estimated')
    await vi.advanceTimersByTimeAsync(3000)
    expect(wrapper.vm.preview).toEqual(ready)
    await vi.advanceTimersByTimeAsync(6000)
    expect(api.depositPreview).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('stops during submission and refreshes once after a rejected deposit', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    api.depositPreview.mockResolvedValueOnce(waiting).mockResolvedValueOnce({ ...ready, available: 2 })
    const wrapper = panel()
    await flushPromises()
    await wrapper.setProps({ busy: true })
    await vi.advanceTimersByTimeAsync(6000)
    expect(api.depositPreview).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="deposit-refresh"]').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ busy: false })
    await flushPromises()
    expect(wrapper.vm.preview?.available).toBe(2)
    expect(wrapper.get('[role="alert"]').text()).toContain('depositFunds.exceeds')
    wrapper.unmount()
  })

  it('discards stale responses on team switch and fails closed on preview errors', async () => {
    let finish!: (value: TeamDepositPreview) => void
    api.depositPreview.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce({ ...waiting, review_requests: 1, frozen_mismatch: true })
      .mockRejectedValueOnce(new Error('temporary failure'))
    const wrapper = panel()
    await wrapper.setProps({ teamId: 8 })
    await flushPromises()
    expect(api.depositPreview.mock.calls[0][1].aborted).toBe(true)
    finish(ready)
    await flushPromises()
    expect(wrapper.text()).toContain('depositFunds.review')
    expect(wrapper.text()).toContain('depositFunds.mismatch')
    expect(wrapper.find('[data-testid="deposit-wait"]').exists()).toBe(false)
    await wrapper.get('[data-testid="deposit-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.vm.preview).toBeNull()
    expect(wrapper.get('[role="alert"]').text()).toContain('previewError')
    wrapper.unmount()
    expect(api.depositPreview.mock.calls[2][1].aborted).toBe(true)
  })
})
