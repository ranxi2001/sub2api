import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { TeamDetail, TeamMember } from '@/types/teams'
import TeamUsagePanel from '../TeamUsagePanel.vue'
import TeamRequestsPanel from '../TeamRequestsPanel.vue'

const api = vi.hoisted(() => ({
  getTeamUsage: vi.fn(),
  exportTeamUsage: vi.fn(),
  listAccess: vi.fn(),
  createAccess: vi.fn(),
  saveAs: vi.fn(),
}))
vi.mock('@/api/teams', () => ({ teamsAPI: api }))
vi.mock('file-saver', () => ({ saveAs: api.saveAs }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('@/utils/teamFormat', () => ({
  formatTeamDateTime: (value: string) => value,
  formatTeamUsd: (value: number) => String(value),
  extractTeamErrorMessage: (_e: unknown, fallback: string) => fallback,
}))

const stubs = {
  DataTable: true,
  Pagination: true,
  Badge: true,
  BaseDialog: { props: ['show'], template: '<div v-if="show"><slot/><slot name="footer"/></div>' },
}
function report(user: number, requests: number) {
  return {
    items: [{ id: 1, user_id: user }], total: requests, page: 1, page_size: 20,
    summary: { requests, members: [], start_date: '2026-12-01', end_date: '2026-12-15',
      input_tokens: 20, output_tokens: 10, cache_tokens: 0, total_cost: 10, actual_cost: 8 },
  }
}
const usage = (manager: boolean) => mount(TeamUsagePanel, {
  global: { stubs },
  props: {
    teamId: 7, canViewTeam: manager, initialMember: 42, initialKey: 33,
    members: [{ user_id: 42, username: 'Test' } as TeamMember],
  },
})

beforeEach(() => { vi.resetAllMocks() })

describe('team call history', () => {
  it('exports the last applied filters, excluding pagination and unsubmitted edits', async () => {
    api.getTeamUsage.mockResolvedValue(report(42, 46))
    api.exportTeamUsage.mockResolvedValue(new Blob(['csv'], { type: 'text/csv' }))
    const wrapper = usage(true)
    await flushPromises()
    await wrapper.get('[data-testid="team-usage-group"]').setValue('9')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    await wrapper.get('[data-testid="team-usage-group"]').setValue('19')
    await wrapper.get('[data-testid="team-usage-export"]').trigger('click')
    await flushPromises()
    expect(api.exportTeamUsage).toHaveBeenCalledWith(7, expect.objectContaining({
      user_id: 42, api_key_id: 33, group_id: 9, start_date: '2026-12-01', end_date: '2026-12-15',
    }))
    expect(api.exportTeamUsage.mock.calls[0][1]).not.toHaveProperty('page')
    expect(api.saveAs).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('never applies another member filter and discards a late team response', async () => {
    let resolve!: (result: ReturnType<typeof report>) => void
    api.getTeamUsage.mockReturnValueOnce(new Promise(done => { resolve = done }))
    api.getTeamUsage.mockResolvedValueOnce(report(5, 15))
    const wrapper = usage(false)
    expect(wrapper.find('[data-testid="team-usage-member"]').exists()).toBe(false)
    expect(api.getTeamUsage.mock.calls[0][1].user_id).toBeUndefined()
    await wrapper.setProps({ teamId: 8 })
    await flushPromises()
    resolve(report(42, 99))
    await flushPromises()
    expect(wrapper.getComponent({ name: 'DataTable' }).props('data')).toEqual([{ id: 1, user_id: 5 }])
    wrapper.unmount()
  })

  it('shows a retry instead of reporting an empty page after a failed fetch', async () => {
    api.getTeamUsage.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(report(42, 1))
    const wrapper = usage(true)
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('teams.usage.loadFailed')
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(api.getTeamUsage).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })
})

describe('team request actions', () => {
  it('prioritizes approved keys and clears failed verification without closing the request', async () => {
    const claim = vi.fn().mockRejectedValueOnce({ reason: 'TEAM_VERIFICATION_FAILED' }).mockResolvedValueOnce(undefined)
    api.listAccess.mockResolvedValue({
      items: [{ id: 18, kind: 'key', status: 'approved', can_claim: true, group_id: 3, key_name: 'test' }],
      total: 1, my_pending: 0, pending_review: 0, ready_to_claim: 1,
    })
    const wrapper = mount(TeamRequestsPanel, {
      global: { stubs },
      props: {
        active: true,
        team: { id: 7, my_role: 'member', my_quota_limit: 30, allow_member_key_creation: false, allowed_actions: ['request_key'] } as TeamDetail,
        factors: { required: true, available_methods: ['password'], totp_enabled: false },
        groups: [{ id: 3, name: 'Team' }], claim,
      },
    })
    await flushPromises()
    expect(wrapper.find('[data-testid="ask-key"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="ask-quota"]').exists()).toBe(false)
    await wrapper.get('[data-testid="claim-request"]').trigger('click')
    const password = wrapper.get('input[type="password"]')
    await password.setValue('invalid')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect((password.element as HTMLInputElement).value).toBe('')
    expect(wrapper.emitted('changed')).toBeUndefined()
    await password.setValue('valid')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(claim).toHaveBeenLastCalledWith(18, expect.objectContaining({ password: 'valid' }))
    expect(wrapper.emitted('changed')).toHaveLength(1)
    expect(wrapper.find('input[type="password"]').exists()).toBe(false)
    wrapper.unmount()
  })
})
