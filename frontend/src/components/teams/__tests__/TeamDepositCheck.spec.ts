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
const waiting = { ...ready, available: 0, waiting_requests: 1, waiting_limit: 89.99999999 }

function panel() {
  return mount(defineComponent({
    components: { TeamDepositCheck },
    props: { teamId: { type: Number, default: 7 }, amount: { type: Number, default: 10 }, busy: Boolean },
    setup: () => ({ preview: ref<TeamDepositPreview | null>(null), wait: ref(false) }),
    template: `<TeamDepositCheck v-model="preview" v-model:wait="wait" :team-id="teamId" :amount="amount" :busy="busy" />`,
  }))
}

afterEach(() => {
  vi.useRealTimers()
  vi.resetAllMocks()
})

describe('Team deposit preview', () => {
  it('distinguishes historical holds from live traffic without enabling a wait or polling', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    api.depositPreview.mockResolvedValueOnce({
      ...waiting, review_requests: 26, legacy_review_requests: 26, waiting_requests: 8,
    }).mockResolvedValueOnce(waiting)
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('[data-testid="deposit-available"]').text()).toBe('—')
    expect(wrapper.text()).toContain('depositFunds.legacy')
    expect(wrapper.text()).toContain('depositFunds.alsoWaiting')
    expect(wrapper.text()).not.toContain('depositFunds.review')
    expect(wrapper.find('[data-testid="deposit-wait"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(6000)
    expect(api.depositPreview).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="deposit-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="deposit-legacy"]').exists()).toBe(false)
    expect((wrapper.get('[data-testid="deposit-wait"]').element as HTMLInputElement).checked).toBe(false)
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

  it('rechecks only unresolved amounts and clears consent on settlement', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    api.depositPreview.mockResolvedValueOnce(waiting).mockResolvedValue(ready)
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('[data-testid="deposit-available"]').text()).toBe('—')
    expect(wrapper.vm.wait).toBe(false)
    await wrapper.get('[data-testid="deposit-wait"]').setValue(true)
    expect(wrapper.vm.wait).toBe(true)
    await vi.advanceTimersByTimeAsync(3000)
    expect(wrapper.vm.preview).toEqual(ready)
    expect(wrapper.vm.wait).toBe(false)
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
    expect(wrapper.get('[data-testid="deposit-wait"]').attributes('disabled')).toBeDefined()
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
