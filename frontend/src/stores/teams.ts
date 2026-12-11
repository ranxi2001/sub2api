/**
 * Pinia Store for User Teams & Pending Invitations.
 */

import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { teamsAPI } from '@/api/teams'
import type { TeamInvitation, TeamSummary } from '@/types/teams'

const ACTIVE_TEAM_STORAGE_KEY = 'app.active_team_id'

function readPersistedActiveTeamId(): number | null {
  if (typeof localStorage === 'undefined') return null
  try {
    const raw = localStorage.getItem(ACTIVE_TEAM_STORAGE_KEY)
    if (!raw) return null
    const parsed = Number.parseInt(raw, 10)
    return Number.isFinite(parsed) && parsed > 0 ? parsed : null
  } catch {
    return null
  }
}

function persistActiveTeamId(teamId: number | null): void {
  if (typeof localStorage === 'undefined') return
  try {
    if (teamId && teamId > 0) {
      localStorage.setItem(ACTIVE_TEAM_STORAGE_KEY, String(teamId))
    } else {
      localStorage.removeItem(ACTIVE_TEAM_STORAGE_KEY)
    }
  } catch {
    // Ignore storage quota / privacy mode failures
  }
}

export const useTeamsStore = defineStore('teams', () => {
  const myTeams = ref<TeamSummary[]>([])
  const pendingInvites = ref<TeamInvitation[]>([])
  const activeTeamId = ref<number | null>(readPersistedActiveTeamId())
  const loading = ref(false)
  const invitesLoading = ref(false)
  const loaded = ref(false)
  let teamsFetchSeq = 0
  let invitesFetchSeq = 0

  const pendingInvitesCount = computed(
    () => pendingInvites.value.filter((invite) => invite.status === 'pending').length,
  )

  const activeTeam = computed<TeamSummary | null>(
    () => myTeams.value.find((team) => team.id === activeTeamId.value) ?? myTeams.value[0] ?? null,
  )

  function setActiveTeamId(teamId: number | null): void {
    const normalized = teamId && Number.isFinite(teamId) && teamId > 0 ? teamId : null
    activeTeamId.value = normalized
    persistActiveTeamId(normalized)
  }

  async function fetchMyTeams(force = false): Promise<TeamSummary[]> {
    if (loaded.value && !force && !loading.value) {
      return myTeams.value
    }
    const seq = ++teamsFetchSeq
    loading.value = true
    try {
      const items = await teamsAPI.listMyTeams()
      if (seq !== teamsFetchSeq) return myTeams.value
      myTeams.value = Array.isArray(items) ? items : []
      loaded.value = true
      if (activeTeamId.value && !myTeams.value.some((team) => team.id === activeTeamId.value)) {
        setActiveTeamId(myTeams.value[0]?.id ?? null)
      }
      return myTeams.value
    } finally {
      if (seq === teamsFetchSeq) {
        loading.value = false
      }
    }
  }

  async function fetchMyInvitations(): Promise<TeamInvitation[]> {
    const seq = ++invitesFetchSeq
    invitesLoading.value = true
    try {
      const items = await teamsAPI.listMyInvitations()
      if (seq !== invitesFetchSeq) return pendingInvites.value
      pendingInvites.value = Array.isArray(items) ? items : []
      return pendingInvites.value
    } finally {
      if (seq === invitesFetchSeq) {
        invitesLoading.value = false
      }
    }
  }

  function removeInvitation(inviteId: number): void {
    pendingInvites.value = pendingInvites.value.filter((invite) => invite.id !== inviteId)
  }

  function clear(): void {
    teamsFetchSeq += 1
    invitesFetchSeq += 1
    myTeams.value = []
    pendingInvites.value = []
    loaded.value = false
    loading.value = false
    invitesLoading.value = false
    setActiveTeamId(null)
  }

  return {
    myTeams,
    pendingInvites,
    pendingInvitesCount,
    activeTeamId,
    activeTeam,
    loading,
    invitesLoading,
    loaded,
    fetchMyTeams,
    fetchMyInvitations,
    removeInvitation,
    setActiveTeamId,
    clear,
  }
})
