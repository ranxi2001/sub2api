import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import TeamRequestsPanel from '@/components/teams/TeamRequestsPanel.vue'
import { clearViewCache } from '@/utils/viewCache'
import TeamWorkspaceView from '../TeamWorkspaceView.vue'

const mocks = vi.hoisted(() => ({ claimKey: vi.fn(), showWarning: vi.fn(), setActiveTeamId: vi.fn() }))
vi.mock('@/api/teams', () => ({
  teamsAPI: {
    getTeamDetail: async (id: number) => ({ id, name: 'Team', status: 'active', my_role: 'member' }),
    claimKey: mocks.claimKey,
  },
}))
vi.mock('@/api/groups', () => ({ userGroupsAPI: { getAvailable: async () => [] } }))
vi.mock('@/api/teamKeyVerification', () => ({
  teamKeyVerificationAPI: { getVerificationFactors: async () => null },
  needsKeyVerification: () => true,
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showWarning: mocks.showWarning }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 17 } }) }))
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
})

async function openWorkspace() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/teams/:id', component: TeamWorkspaceView },
      { path: '/teams', component: { template: '<div />' } },
    ],
  })
  await router.push('/teams/7?tab=requests')
  const wrapper = shallowMount(RouterView, {
    global: {
      plugins: [router],
      stubs: {
        TeamWorkspaceView: false,
        AppLayout: { template: '<main><slot /></main>' },
        UserPageHeader: { template: '<header><slot name="actions" /></header>' },
        ApiKeySecretDialog: { props: ['secret'], template: '<output>{{ secret }}</output>' },
      },
    },
  })
  await flushPromises()
  const claim = wrapper.getComponent(TeamRequestsPanel).props('claim')
  return { wrapper, router, claim: () => claim(88, { method: 'password', password: 'fixture' }) }
}

function unloadPrevented() {
  const event = new Event('beforeunload', { cancelable: true })
  window.dispatchEvent(event)
  return event.defaultPrevented
}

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
