import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import TeamRequestsPanel from '@/components/teams/TeamRequestsPanel.vue'
import { clearViewCache } from '@/utils/viewCache'
import TeamWorkspaceView from '../TeamWorkspaceView.vue'

const mocks = vi.hoisted(() => ({
  claimKey: vi.fn(), showWarning: vi.fn(), setActiveTeamId: vi.fn(),
  depositToTeam: vi.fn(), depositPreview: vi.fn(), showError: vi.fn(), showSuccess: vi.fn(),
  refreshUser: vi.fn(), role: 'member',
}))
vi.mock('@/api/teams', () => ({
  teamsAPI: {
    getTeamDetail: async (id: number) => ({ id, name: 'Team', status: 'active', my_role: mocks.role }),
    listWalletLedger: async () => ({ items: [], total: 0 }),
    depositToTeam: mocks.depositToTeam,
    depositPreview: mocks.depositPreview,
    claimKey: mocks.claimKey,
  },
}))
vi.mock('@/api/groups', () => ({ userGroupsAPI: { getAvailable: async () => [] } }))
vi.mock('@/api/teamKeyVerification', () => ({
  teamKeyVerificationAPI: { getVerificationFactors: async () => null },
  needsKeyVerification: () => true,
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({
  showWarning: mocks.showWarning, showError: mocks.showError, showSuccess: mocks.showSuccess,
}) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 17 }, refreshUser: mocks.refreshUser }) }))
vi.mock('@/stores/teams', () => ({
  useTeamsStore: () => ({
    myTeams: [{ id: 7, name: 'A' }, { id: 8, name: 'B' }],
    fetchMyTeams: async () => [],
    setActiveTeamId: mocks.setActiveTeamId,
  }),
}))
vi.mock('vue-i18n', async original => ({
  ...await original<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))

enableAutoUnmount(afterEach)
beforeEach(() => {
  clearViewCache()
  vi.clearAllMocks()
  mocks.role = 'member'
})

async function mountWorkspace(tab: 'requests' | 'billing') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/teams/:id', component: TeamWorkspaceView },
      { path: '/teams', component: { template: '<div />' } },
    ],
  })
  await router.push('/teams/7?tab=' + tab)
  const wrapper = shallowMount(RouterView, {
    global: {
      plugins: [router],
      stubs: {
        TeamWorkspaceView: false,
        ...(tab === 'billing' ? {
          TeamDepositCheck: false,
          UInput: false,
          UButton: false,
          UFormField: { template: '<div><slot /></div>' },
          BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
        } : {}),
        AppLayout: { template: '<main><slot /></main>' },
        UserPageHeader: { template: '<header><slot name="actions" /></header>' },
        ApiKeySecretDialog: { props: ['secret'], template: '<output>{{ secret }}</output>' },
      },
    },
  })
  await flushPromises()
  return { wrapper, router }
}

async function openWorkspace() {
  const { wrapper, router } = await mountWorkspace('requests')
  const claim = wrapper.getComponent(TeamRequestsPanel).props('claim')
  return { wrapper, router, claim: () => claim(88, { method: 'password', password: 'fixture' }) }
}

function unloadPrevented() {
  const event = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(event)
  return event.defaultPrevented
}

describe('personal deposits', () => {
  it('allows 4 reviews and 3 live requests, checks updated availability and never resubmits credentials on refresh', async () => {
    mocks.role = 'admin'
    const funds = {
      balance: 100, frozen_balance: 0, pending_debits: 0, reserved_amount: 0, available: 93, estimated_amount: 7,
      waiting_requests: 3, review_requests: 4, active_requests: 7, frozen_mismatch: false,
    }
    mocks.depositPreview.mockResolvedValueOnce(funds).mockResolvedValue({
      ...funds, estimated_amount: 0, review_requests: 0, balance: 40, available: 40, waiting_requests: 0, active_requests: 0,
    })
    const { wrapper, router } = await mountWorkspace('billing')
    const byID = (id: string) => wrapper.get(`[data-testid="${id}"]`)
    await byID('open-deposit-btn').trigger('click')
    await flushPromises()
    await byID('deposit-all').trigger('click')
    expect((byID('deposit-amount-input').element as HTMLInputElement).value).toBe('93')
    await byID('deposit-amount-input').setValue('94')
    expect(wrapper.text()).toContain('teams.billing.contribution')
    expect(byID('submit-deposit-btn').attributes('disabled')).toBeDefined()
    await wrapper.get('#team-deposit-form').trigger('submit')
    expect(mocks.depositToTeam).not.toHaveBeenCalled()
    await byID('deposit-amount-input').setValue('50')
    expect(byID('submit-deposit-btn').attributes('disabled')).toBeUndefined()
    const password = () => wrapper.get('#team-deposit-form input[type=password]')
    await password().setValue('fixture')
    let reject!: (error: unknown) => void
    mocks.depositToTeam.mockReturnValueOnce(new Promise((_, fail) => { reject = fail }))
    await wrapper.get('#team-deposit-form').trigger('submit')
    await wrapper.get('#team-deposit-form').trigger('submit')
    expect(mocks.depositToTeam).toHaveBeenCalledTimes(1)
    const first = mocks.depositToTeam.mock.calls[0][1]
    expect(first).toMatchObject({ amount: 50, password: 'fixture' })
    expect(first).not.toHaveProperty('wait_for_settlement')
    await router.push('/teams/8')
    expect(router.currentRoute.value.path).toBe('/teams/7')
    reject({ reason: 'USER_INSUFFICIENT_BALANCE' })
    await flushPromises()
    expect(mocks.showError).toHaveBeenCalledWith('teams.billing.depositFunds.updated')
    expect(mocks.depositPreview).toHaveBeenCalledTimes(2)
    expect(mocks.depositToTeam).toHaveBeenCalledTimes(1)
    expect((password().element as HTMLInputElement).value).toBe('')
    expect((byID('deposit-amount-input').element as HTMLInputElement).value).toBe('50')
    expect(byID('submit-deposit-btn').attributes('disabled')).toBeDefined()
    await byID('deposit-all').trigger('click')
    mocks.depositToTeam.mockResolvedValueOnce({})
    await wrapper.get('#team-deposit-form').trigger('submit')
    await flushPromises()
    expect(mocks.depositToTeam).toHaveBeenLastCalledWith(7, expect.objectContaining({
      ref_id: first.ref_id, amount: 40, password: undefined,
    }))
    expect(mocks.refreshUser).toHaveBeenCalledOnce()
    expect(wrapper.find('#team-deposit-form').exists()).toBe(false)
    await router.push('/teams')
    expect(router.currentRoute.value.path).toBe('/teams')
  })
})

describe('one-time team key receipt', () => {
  it('keeps the workspace mounted until the key arrives, then releases navigation', async () => {
    const { wrapper, router, claim } = await openWorkspace()
    let finish!: (key: { id: number; key: string }) => void
    mocks.claimKey.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    expect(unloadPrevented()).toBe(false)
    const pending = claim()
    expect(unloadPrevented()).toBe(true)
    await router.push('/teams')
    await router.push('/teams/8?tab=requests')
    expect(router.currentRoute.value.path).toBe('/teams/7')
    expect(mocks.showWarning).toHaveBeenCalledWith('teams.access.claimInProgress')
    const switcher = wrapper.getComponent('[data-testid="workspace-team-switcher"]')
    expect(switcher.props('disabled')).toBe(true)
    switcher.vm.$emit('update:modelValue', 8)
    expect(mocks.setActiveTeamId).not.toHaveBeenCalledWith(8)
    await expect(claim()).rejects.toThrow('teams.access.claimInProgress')
    expect(mocks.claimKey).toHaveBeenCalledTimes(1)

    finish({ id: 34, key: 'one-time-fixture' })
    await pending
    await flushPromises()
    expect(wrapper.get('output').text()).toBe('one-time-fixture')
    expect(unloadPrevented()).toBe(false)
    expect(switcher.props('disabled')).toBe(false)
    await router.push('/teams')
    expect(router.currentRoute.value.path).toBe('/teams')
    expect(wrapper.find('output').exists()).toBe(false)
  })

  it('does not trap the member after a failed claim or a missing credential', async () => {
    const { router, claim } = await openWorkspace()
    mocks.claimKey.mockRejectedValueOnce(new Error('rejected')).mockResolvedValueOnce({})
    await expect(claim()).rejects.toThrow('rejected')
    expect(unloadPrevented()).toBe(false)
    await expect(claim()).rejects.toThrow('teams.access.noCredential')
    expect(unloadPrevented()).toBe(false)
    await router.push('/teams/8?tab=requests')
    expect(router.currentRoute.value.path).toBe('/teams/8')
  })
})
