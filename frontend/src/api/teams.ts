/**
 * User-facing Team Collaboration & Shared Billing API endpoints (`/api/v1/teams*`).
 */

import { apiClient } from './client'
import type { ApiKeyVerificationPayload } from './teamKeyVerification'
import type {
  CreateApiKeyRequest,
  PaginatedResponse,
  UpdateApiKeyRequest,
} from '@/types'
import type {
  CreateTeamInvitationRequest,
  CreateTeamRequest,
  Team,
  TeamAPIKey,
  TeamAPIKeyListParams,
  TeamAPIKeySecret,
  TeamAttention,
  TeamActivity,
  TeamAccessPage,
  TeamAccessInput,
  TeamRequestAction,
  TeamAPIKeyUpdateResult,
  TeamDepositPreview,
  TeamDetail,
  TeamDissolveRequest,
  TeamDissolveResult,
  TeamInvitation,
  TeamInvitationCreated,
  TeamInvitationPreview,
  TeamMember,
  TeamMemberUsageItem,
  TeamSummary,
  TeamTransferOwnershipRequest,
  TeamUsageDateRangeParams,
  TeamUsageLog,
  TeamUsageQueryParams,
  TeamUsageSummary,
  TeamWalletDepositRequest,
  TeamWalletLedgerEntry,
  TeamWalletPreview,
  TeamWalletTransferResult,
  TeamWalletWithdrawRequest,
  UpdateTeamMemberRequest,
  UpdateTeamRequest,
} from '@/types/teams'

export async function listMyTeams(): Promise<TeamSummary[]> {
  const { data } = await apiClient.get<{ items?: TeamSummary[] } | TeamSummary[]>('/teams')
  if (Array.isArray(data)) return data
  return Array.isArray(data?.items) ? data.items : []
}

export async function createTeam(payload: CreateTeamRequest): Promise<TeamDetail> {
  const { data } = await apiClient.post<TeamDetail>('/teams', payload)
  return data
}

export async function getTeamDetail(teamId: number): Promise<TeamDetail> {
  const { data } = await apiClient.get<TeamDetail>(`/teams/${teamId}`)
  return data
}

export async function updateTeam(teamId: number, payload: UpdateTeamRequest): Promise<Team> {
  const { data } = await apiClient.patch<Team>(`/teams/${teamId}`, payload)
  return data
}

export async function dissolveTeam(
  teamId: number,
  payload?: TeamDissolveRequest,
): Promise<TeamDissolveResult> {
  const { data } = await apiClient.delete<TeamDissolveResult>(`/teams/${teamId}`, {
    data: payload ?? {},
  })
  return data
}

// ==================== Team Wallet ====================

export async function depositPreview(teamId: number, signal?: AbortSignal): Promise<TeamDepositPreview> {
  const { data } = await apiClient.get<TeamDepositPreview>(`/teams/${teamId}/wallet/deposit/preview`, { signal })
  return data
}

export async function depositToTeam(
  teamId: number,
  payload: TeamWalletDepositRequest,
): Promise<TeamWalletTransferResult> {
  const { data } = await apiClient.post<TeamWalletTransferResult>(`/teams/${teamId}/wallet/deposit`, payload)
  return data
}

export async function walletPreview(teamId: number): Promise<TeamWalletPreview> {
  const { data } = await apiClient.get<TeamWalletPreview>(`/teams/${teamId}/wallet/preview`)
  return data
}

export async function withdrawFromTeam(
  teamId: number,
  payload: TeamWalletWithdrawRequest,
): Promise<TeamWalletTransferResult> {
  const { data } = await apiClient.post<TeamWalletTransferResult>(`/teams/${teamId}/wallet/withdraw`, payload)
  return data
}

export async function exportWalletLedger(teamId: number) {
  const { data } = await apiClient.get<Blob>(`/teams/${teamId}/wallet/ledger`, {
    params: { format: 'csv' }, responseType: 'blob', timeout: 120000,
  })
  return data
}

export async function listWalletLedger(
  teamId: number,
  params?: { page?: number; page_size?: number },
): Promise<PaginatedResponse<TeamWalletLedgerEntry>> {
  const { data } = await apiClient.get<PaginatedResponse<TeamWalletLedgerEntry>>(`/teams/${teamId}/wallet/ledger`, {
    params,
  })
  return data
}

// ==================== Members & Ownership ====================

export async function listMembers(teamId: number): Promise<TeamMember[]> {
  const { data } = await apiClient.get<{ items?: TeamMember[] } | TeamMember[]>(`/teams/${teamId}/members`)
  if (Array.isArray(data)) return data
  return Array.isArray(data?.items) ? data.items : []
}

export async function updateMember(
  teamId: number,
  userId: number,
  payload: UpdateTeamMemberRequest,
): Promise<TeamMember> {
  const { data } = await apiClient.patch<TeamMember>(`/teams/${teamId}/members/${userId}`, payload)
  return data
}

export async function resetMemberQuota(teamId: number, userId: number): Promise<TeamMember> {
  const { data } = await apiClient.post<TeamMember>(`/teams/${teamId}/members/${userId}/reset-quota`)
  return data
}

export async function removeMember(teamId: number, userId: number): Promise<{ message: string }> {
  const { data } = await apiClient.delete<{ message: string }>(`/teams/${teamId}/members/${userId}`)
  return data
}

export async function leaveTeam(teamId: number): Promise<{ message: string }> {
  const { data } = await apiClient.post<{ message: string }>(`/teams/${teamId}/leave`)
  return data
}

export async function transferOwnership(
  teamId: number,
  payload: TeamTransferOwnershipRequest,
): Promise<Team> {
  const { data } = await apiClient.post<Team>(`/teams/${teamId}/transfer-ownership`, payload)
  return data
}

// ==================== Invitations ====================

export async function listMyInvitations(): Promise<TeamInvitation[]> {
  const { data } = await apiClient.get<{ items?: TeamInvitation[] } | TeamInvitation[]>('/teams/invitations/mine')
  if (Array.isArray(data)) return data
  return Array.isArray(data?.items) ? data.items : []
}

export async function getInvitationPreview(token: string): Promise<TeamInvitationPreview> {
  const { data } = await apiClient.get<TeamInvitationPreview>('/teams/invitations/preview', {
    params: { token },
  })
  return data
}

export async function acceptInvitationByToken(token: string): Promise<TeamMember> {
  const { data } = await apiClient.post<TeamMember>('/teams/invitations/accept', { token })
  return data
}

export async function acceptInvitationById(inviteId: number): Promise<TeamMember> {
  const { data } = await apiClient.post<TeamMember>(`/teams/invitations/${inviteId}/accept`)
  return data
}

export async function declineInvitation(inviteId: number): Promise<{ message: string }> {
  const { data } = await apiClient.post<{ message: string }>(`/teams/invitations/${inviteId}/decline`)
  return data
}

export async function listTeamInvitations(
  teamId: number,
  params?: { page?: number; page_size?: number },
): Promise<PaginatedResponse<TeamInvitation>> {
  const { data } = await apiClient.get<PaginatedResponse<TeamInvitation>>(`/teams/${teamId}/invitations`, {
    params,
  })
  return data
}

export async function createInvitation(
  teamId: number,
  payload: CreateTeamInvitationRequest,
): Promise<TeamInvitationCreated> {
  const { data } = await apiClient.post<TeamInvitationCreated>(`/teams/${teamId}/invitations`, payload)
  return data
}

export async function revokeInvitation(teamId: number, inviteId: number): Promise<{ message: string }> {
  const { data } = await apiClient.delete<{ message: string }>(`/teams/${teamId}/invitations/${inviteId}`)
  return data
}

// ==================== Usage & Attribution ====================

export async function getTeamUsage(
  teamId: number,
  params?: TeamUsageQueryParams,
): Promise<PaginatedResponse<TeamUsageLog> & { summary: TeamUsageSummary }> {
  const { data } = await apiClient.get<PaginatedResponse<TeamUsageLog> & { summary: TeamUsageSummary }>(`/teams/${teamId}/usage`, {
    params,
  })
  return data
}

export async function exportTeamUsage(teamId: number, params: TeamUsageQueryParams) {
  const { data } = await apiClient.get<Blob>(`/teams/${teamId}/usage`, {
    params: { ...params, format: 'csv' },
    responseType: 'blob',
    timeout: 120000,
  })
  return data
}

export async function getTeamUsageSummary(
  teamId: number,
  params?: TeamUsageDateRangeParams,
): Promise<TeamUsageSummary> {
  const { data } = await apiClient.get<TeamUsageSummary>(`/teams/${teamId}/usage/summary`, {
    params,
  })
  return data
}

export async function getTeamMemberUsageBreakdown(
  teamId: number,
  params?: TeamUsageDateRangeParams,
): Promise<TeamMemberUsageItem[]> {
  const { data } = await apiClient.get<{ items?: TeamMemberUsageItem[] } | TeamMemberUsageItem[]>(
    `/teams/${teamId}/usage/members`,
    { params },
  )
  if (Array.isArray(data)) return data
  return Array.isArray(data?.items) ? data.items : []
}

// ==================== Team API Keys ====================

export async function listTeamAPIKeys(
  teamId: number,
  params?: TeamAPIKeyListParams,
): Promise<PaginatedResponse<TeamAPIKey>> {
  const { data } = await apiClient.get<PaginatedResponse<TeamAPIKey>>(`/teams/${teamId}/api-keys`, {
    params,
  })
  return data
}

export async function createTeamAPIKey(
  teamId: number,
  payload: CreateApiKeyRequest & {verification?:import("./teamKeyVerification").ApiKeyVerificationPayload},
): Promise<TeamAPIKeySecret> {
  const { data } = await apiClient.post<TeamAPIKeySecret>(`/teams/${teamId}/api-keys`, payload)
  return data
}

export async function updateTeamAPIKey(
  teamId: number,
  keyId: number,
  payload: UpdateApiKeyRequest & {regenerate_key?:boolean;verification?:import("./teamKeyVerification").ApiKeyVerificationPayload},
): Promise<TeamAPIKeyUpdateResult> {
  const { data } = await apiClient.put<TeamAPIKeyUpdateResult>(`/teams/${teamId}/api-keys/${keyId}`, payload)
  return data
}

export async function deleteTeamAPIKey(teamId: number, keyId: number): Promise<{ message: string }> {
  const { data } = await apiClient.delete<{ message: string }>(`/teams/${teamId}/api-keys/${keyId}`)
  return data
}

export async function listAccess(teamId: number, page = 1, pageSize = 10) {
  const { data } = await apiClient.get<TeamAccessPage>(`/teams/${teamId}/requests`, { params: { page, page_size: pageSize } })
  return data
}

export async function createAccess(teamId: number, payload: TeamAccessInput) {
  const { data } = await apiClient.post<{ id: number }>(`/teams/${teamId}/requests`, payload)
  return data
}

export async function decideAccess(teamId: number, id: number, action: TeamRequestAction, note: string) {
  await apiClient.post(`/teams/${teamId}/requests/${id}/decision`, { action, note })
}

export async function claimKey(teamId: number, id: number, verification: ApiKeyVerificationPayload) {
  const { data } = await apiClient.post<TeamAPIKeySecret>(`/teams/${teamId}/requests/${id}/claim`, { verification })
  return data
}

export async function listActivity(teamId: number, params: { page: number; page_size: number }) {
  const { data } = await apiClient.get<PaginatedResponse<TeamActivity>>(`/teams/${teamId}/activity`, { params })
  return data
}

export async function attention(teamId: number) {
  const { data } = await apiClient.get<TeamAttention>(`/teams/${teamId}/attention`)
  return data
}

export const teamsAPI = {
  attention,
  listActivity,
  exportTeamUsage,
  listAccess,
  createAccess,
  decideAccess,
  claimKey,
  listMyTeams,
  createTeam,
  getTeamDetail,
  updateTeam,
  dissolveTeam,
  depositToTeam,
  depositPreview,
  withdrawFromTeam,
  walletPreview,
  listWalletLedger,
  exportWalletLedger,
  listMembers,
  updateMember,
  resetMemberQuota,
  removeMember,
  leaveTeam,
  transferOwnership,
  listMyInvitations,
  getInvitationPreview,
  acceptInvitationByToken,
  acceptInvitationById,
  declineInvitation,
  listTeamInvitations,
  createInvitation,
  revokeInvitation,
  getTeamUsage,
  getTeamUsageSummary,
  getTeamMemberUsageBreakdown,
  listTeamAPIKeys,
  createTeamAPIKey,
  updateTeamAPIKey,
  deleteTeamAPIKey,
}

export default teamsAPI
