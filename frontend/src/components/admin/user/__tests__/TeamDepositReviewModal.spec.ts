import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import TeamDepositReviewModal from '../TeamDepositReviewModal.vue'

enableAutoUnmount(afterEach)
const api = vi.hoisted(() => ({ getTransferReview: vi.fn(), changeTransferReview: vi.fn() }))
vi.mock('@/api/admin/teamDepositReview', () => api)
vi.mock('@/utils/format', () => ({ formatDateTime: (value: string) => value }))
vi.mock('@/utils/teamFormat', () => ({ extractTeamErrorMessage: (e: { reason: string }) => e.reason }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({
    t: (key: string, values?: { count?: number }) => key + (values?.count == null ? '' : '-' + values.count),
  }),
}))

const decision = { batch_id: 'batch-one', count: 1, reviewed_by: 1, reviewed_at: '2026-01-03', reason: 'ticket A' }
const data = {
  user_id: 7, review_requests: 2, legacy_review_requests: 2, waiting_requests: 8,
  candidates: [{ id: 'hold-one', created_at: '2026-01-01' }, { id: 'hold-two', created_at: '2026-01-02' }],
  funds_pending: false, has_more: false, snapshot: 'version-A', history: [],
}
const done = { ...data, history: [decision], candidates: [], review_requests: 0, legacy_review_requests: 0, snapshot: '' }

function panel() {
  return mount(TeamDepositReviewModal, {
    props: { user: { id: 7, email: 'owner@example.invalid' } },
    global: { stubs: {
      BaseDialog: { template: '<div><slot/><slot name="footer"/></div>' },
      TotpStepUpDialog: true,
    } },
  })
}

async function confirm(wrapper: ReturnType<typeof panel>) {
  await wrapper.get('textarea').setValue(' ticket A ')
  await wrapper.get('input[type="password"]').setValue('demo-admin')
  await wrapper.get('[data-testid="review-confirm"]').setValue(true)
  await wrapper.get('form').trigger('submit')
  await flushPromises()
}

beforeEach(() => {
  vi.resetAllMocks()
  api.getTransferReview.mockResolvedValue(data)
  api.changeTransferReview.mockResolvedValue(decision)
})

describe('Team deposit admin review', () => {
  it('requires a specific selection, a reason, confirmation and verification, then reloads', async () => {
    api.getTransferReview.mockResolvedValueOnce(data).mockResolvedValueOnce(done)
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('[data-testid="review-continue"]').attributes('disabled')).toBeDefined()
    await wrapper.findAll('[data-testid="review-item"]')[1].setValue(true)
    await wrapper.get('[data-testid="review-continue"]').trigger('click')
    expect(wrapper.text()).toContain('holdReview.action-1')
    await wrapper.get('form').trigger('submit')
    expect(api.changeTransferReview).not.toHaveBeenCalled()
    await confirm(wrapper)
    expect(api.changeTransferReview).toHaveBeenCalledWith(7, {
      action: 'approve', lease_ids: ['hold-two'], snapshot: 'version-A', confirmed: true, reason: 'ticket A',
      verification: { method: 'password', password: 'demo-admin', code: undefined },
    })
    expect(api.getTransferReview).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('holdReview.done-1')
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('ticket A')
  })

  it('does not reuse an expired selection or confirmation', async () => {
    api.changeTransferReview.mockRejectedValue({ status: 409 })
    const wrapper = panel()
    await flushPromises()
    await wrapper.get('[data-testid="review-all"]').setValue(true)
    await wrapper.get('[data-testid="review-continue"]').trigger('click')
    await confirm(wrapper)
    expect(wrapper.get('[role="alert"]').text()).toContain('holdReview.stale')
    expect(wrapper.get('[data-testid="review-continue"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('form').exists()).toBe(false)
    expect(api.changeTransferReview).toHaveBeenCalledTimes(1)
  })

  it('keeps all controls closed for open funds or an unexpected account', async () => {
    api.getTransferReview.mockResolvedValueOnce({ ...data, funds_pending: true })
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('[data-testid="review-all"]').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ user: { id: 8, email: 'another@example.invalid' } })
    await flushPromises()
    expect(wrapper.text()).toContain('holdReview.failed')
    expect(wrapper.find('[data-testid="review-all"]').exists()).toBe(false)
    expect(api.changeTransferReview).not.toHaveBeenCalled()
  })

  it('requires independent verification to revoke an exact batch', async () => {
    api.getTransferReview.mockResolvedValueOnce(done)
    const wrapper = panel()
    await flushPromises()
    await wrapper.get('[data-testid="review-undo"]').trigger('click')
    expect(api.changeTransferReview).not.toHaveBeenCalled()
    await confirm(wrapper)
    expect(api.changeTransferReview).toHaveBeenCalledWith(7, {
      action: 'revoke', batch_id: 'batch-one', confirmed: true, reason: 'ticket A',
      verification: { method: 'password', password: 'demo-admin', code: undefined },
    })
    expect(wrapper.text()).toContain('holdReview.undone-1')
  })

  it('keeps diagnostic traces out of the selection and submission', async () => {
    api.getTransferReview.mockResolvedValueOnce({
      ...data, review_requests: 3,
      traces: [{ id: 'stale-active', created_at: '2026-01-03', api_key_id: 3, client_request_id: 'trace-id', turn: 2 }],
    })
    const wrapper = panel()
    await flushPromises()
    expect(wrapper.get('details').text()).toContain('trace-id')
    expect(wrapper.get('details').text()).toContain('stale-active')
    expect(wrapper.find('details input').exists()).toBe(false)
    await wrapper.get('[data-testid="review-all"]').setValue(true)
    await wrapper.get('[data-testid="review-continue"]').trigger('click')
    await confirm(wrapper)
    expect(api.changeTransferReview).toHaveBeenCalledWith(7, expect.objectContaining({ lease_ids: ['hold-one', 'hold-two'] }))
  })

  it('asks for the missing second factor without silently resubmitting', async () => {
    api.changeTransferReview.mockRejectedValueOnce({ status: 403, reason: 'TEAM_TOTP_REQUIRED' })
    const wrapper = panel()
    await flushPromises()
    await wrapper.get('[data-testid="review-all"]').setValue(true)
    await wrapper.get('[data-testid="review-continue"]').trigger('click')
    await confirm(wrapper)
    expect(api.changeTransferReview).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[role="alert"]').text()).toContain('holdReview.codeRequired')
    await wrapper.get('[autocomplete="one-time-code"]').setValue('123456')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.changeTransferReview).toHaveBeenLastCalledWith(7, expect.objectContaining({
      verification: { method: 'password', password: 'demo-admin', code: '123456' },
    }))
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
  })

  it('ignores repeated submissions while awaiting a decision', async () => {
    let respond!: (value: typeof decision) => void
    api.changeTransferReview.mockReturnValueOnce(new Promise(resolve => { respond = resolve }))
    const wrapper = panel()
    await flushPromises()
    await wrapper.get('[data-testid="review-all"]').setValue(true)
    await wrapper.get('[data-testid="review-continue"]').trigger('click')
    await confirm(wrapper)
    await wrapper.get('form').trigger('submit')
    expect(api.changeTransferReview).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="review-submit"]').attributes('disabled')).toBeDefined()
    respond(decision)
    await flushPromises()
    expect(wrapper.text()).toContain('holdReview.done-1')
  })

  it('makes an ambiguous result read-only until a manual refresh', async () => {
    api.changeTransferReview.mockRejectedValue({ status: 0 })
    const wrapper = panel()
    await flushPromises()
    await wrapper.get('[data-testid="review-all"]').setValue(true)
    await wrapper.get('[data-testid="review-continue"]').trigger('click')
    await confirm(wrapper)
    expect(wrapper.get('[role="alert"]').text()).toContain('holdReview.saveFailed')
    expect(wrapper.find('form').exists()).toBe(false)
    await wrapper.get('[data-testid="review-refresh"]').trigger('click')
    expect(api.changeTransferReview).toHaveBeenCalledTimes(1)
  })
})
