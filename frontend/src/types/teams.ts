/**
 * TypeScript definitions for the Teams collaboration & shared-billing module.
 * Mirrors backend DTOs in:
 * - backend/internal/service/team.go
 * - backend/internal/service/team_service.go
 * - backend/internal/service/team_admin.go
 * - backend/internal/handler/team_handler.go
 * - backend/internal/handler/team_api_key_handler.go
 * - backend/internal/handler/admin/team_handler.go
 */

import type {
  AdminUsageLog,
  ApiKey,
  UsageRequestType,
} from './index'

import type {ApiKeyVerificationPayload} from '@/api/teamKeyVerification'
type ApiKeySecret=ApiKey & {key:string;api_key?:ApiKey;plaintext_key?:string}
type ApiKeyUpdateResult=ApiKey
export type TeamQuotaPeriod = 'lifetime' | 'monthly'
export type TeamDeliveryStatus = 'not_requested' | 'unavailable' | 'queued' | 'submitted' | 'failed' | 'limited' | 'unknown'
export type TeamStatus = 'active' | 'disabled'
export type TeamRole = 'owner' | 'admin' | 'member'
export type TeamMemberStatus = 'active' | 'suspended' | 'removed'
export type TeamInviteType = 'direct' | 'link'
export type TeamInviteStatus = 'pending' | 'accepted' | 'declined' | 'revoked' | 'expired'
export type TeamWalletAction = 'deposit' | 'withdraw' | 'admin_adjust'

export interface Team {
  paused_by_owner?: boolean
  id: number
  name: string
  description: string
  owner_user_id: number
  subsite_id?: number | null
  status: TeamStatus
  balance: number
  frozen_balance: number
  max_members: number
  max_api_keys: number
  allow_member_key_creation: boolean
  daily_limit_usd?: number | null
  daily_usage_usd: number
  daily_window_start?: string | null
  monthly_limit_usd?: number | null
  monthly_usage_usd: number
  monthly_window_start?: string | null
  created_at: string
  updated_at: string
  deleted_at?: string | null
}

export interface TeamSummary {
  id: number
  name: string
  description: string
  owner_user_id: number
  subsite_id?: number | null
  status: TeamStatus
  my_role: TeamRole
  my_status: TeamMemberStatus
  my_quota_period?: TeamQuotaPeriod
  my_allowed_group_ids?: number[]
  my_quota_limit: number
  my_quota_used: number
  member_count: number
  allow_member_key_creation: boolean
  balance?: number | null
  created_at: string
  updated_at: string
}

export interface TeamDepositPreview {
  balance: number
  frozen_balance: number
  pending_debits: number
  reserved_amount: number
  available: number
  waiting_limit?: number
  active_requests: number
  waiting_requests: number
  review_requests: number
  legacy_review_requests?: number
  frozen_mismatch: boolean
}

export interface TeamWalletPreview {
  balance: number
  frozen_balance: number
  owner_cap: number
  withdrawable: number
  pending: boolean
  active: boolean
  can_transfer: boolean
  can_dissolve: boolean
  key_count: number
}

export interface TeamDetail {
  allowed_actions?: string[]
  paused_by_owner?: boolean
  id: number
  name: string
  description: string
  owner_user_id: number
  subsite_id?: number | null
  status: TeamStatus
  max_members: number
  max_api_keys: number
  allow_member_key_creation: boolean
  member_count: number
  my_role: TeamRole
  my_status: TeamMemberStatus
  my_quota_period?: TeamQuotaPeriod
  my_allowed_group_ids?: number[]
  my_quota_limit: number
  my_quota_used: number
  balance?: number | null
  frozen_balance?: number | null
  daily_limit_usd?: number | null
  daily_usage_usd?: number | null
  daily_window_start?: string | null
  monthly_limit_usd?: number | null
  monthly_usage_usd?: number | null
  monthly_window_start?: string | null
  created_at: string
  updated_at: string
}

export interface TeamMember {
  allowed_actions?: string[]
  quota_period?: TeamQuotaPeriod
  allowed_group_ids?: number[]
  id: number
  team_id: number
  user_id: number
  email?: string
  username: string
  role: TeamRole
  status: TeamMemberStatus
  quota_limit?: number | null
  quota_used?: number | null
  invited_by?: number | null
  joined_at: string
  created_at: string
  updated_at: string
}

export interface TeamInvitation {
  quota_period?: TeamQuotaPeriod
  allowed_group_ids?: number[]
  quota_limit?: number
  delivery_status?: TeamDeliveryStatus
  id: number
  team_id: number
  team_name?: string
  inviter_user_id: number
  inviter_name?: string
  invitee_user_id?: number | null
  invitee_email?: string
  invite_type: TeamInviteType
  role: TeamRole
  token_prefix: string
  max_uses: number
  used_count: number
  status: TeamInviteStatus
  expires_at: string
  accepted_by?: number | null
  accepted_at?: string | null
  created_at: string
  updated_at: string
}

export interface TeamInvitationCreated {
  invitation: TeamInvitation | null
  token: string
}

export interface TeamInvitationPreview {
  quota_period?: TeamQuotaPeriod
  allowed_group_ids?: number[]
  quota_limit?: number
  team_id: number
  team_name: string
  team_description: string
  team_status: TeamStatus | string
  role: TeamRole
  invite_type: TeamInviteType
  inviter_name: string
  expires_at: string
  valid: boolean
  invalid_reason?: string
  already_member?: boolean
}

export interface TeamActivity {
  id: number
  actor_id: number
  actor_name: string
  target_id?: number
  target_name?: string
  action: string
  object_id?: number
  details: {
    role?: string
    status?: string
    period?: string
    quota?: number
    previous_quota?: number
    group_ids?: number[]
    amount?: number
    kind?: TeamRequestKind
    changes?: string[]
  }
  created_at: string
}

export interface TeamWalletLedgerEntry {
  id: number
  team_id: number
  actor_user_id: number
  actor_username?: string
  actor_email?: string
  action: TeamWalletAction | string
  amount: number
  team_balance_after: number
  user_balance_after?: number | null
  ref_id: string
  note: string
  created_at: string
}

export interface TeamWalletTransferResult {
  ledger: TeamWalletLedgerEntry | null
  team_balance: number
  user_balance: number
  idempotent_replay?: boolean
}

export interface TeamDissolveResult {
  team_id: number
  owner_user_id?: number
  refunded_amount: number
  owner_balance: number
}

export interface TeamMemberUsageItem {
  user_id: number
  username: string
  email?: string
  role: TeamRole | string
  status: TeamMemberStatus | string
  requests: number
  input_tokens: number
  output_tokens: number
  cache_tokens: number
  total_cost: number
  actual_cost: number
}

export interface TeamUsageSummary {
  team_id: number
  start_date: string
  end_date: string
  requests: number
  input_tokens: number
  output_tokens: number
  cache_tokens: number
  total_cost: number
  actual_cost: number
  members: TeamMemberUsageItem[]
}

export interface TeamAPIKey extends ApiKey {
  allowed_actions?: string[]
  team_id?: number | null
}

export interface TeamAPIKeySecret extends ApiKeySecret {
  team_id?: number | null
}

export type TeamAPIKeyUpdateResult = ApiKeyUpdateResult & {
  team_id?: number | null
}

// ==================== Request Payloads ====================

export interface CreateTeamRequest {
  name: string
  description?: string
  max_members?: number
  max_api_keys?: number
  allow_member_key_creation?: boolean
  daily_limit_usd?: number | null
  monthly_limit_usd?: number | null
}

export interface UpdateTeamRequest {
  name?: string
  description?: string
  max_members?: number
  max_api_keys?: number
  allow_member_key_creation?: boolean
  daily_limit_usd?: number | null
  clear_daily_limit?: boolean
  monthly_limit_usd?: number | null
  clear_monthly_limit?: boolean
  status?: TeamStatus
}

export interface UpdateTeamMemberRequest {
  quota_period?: TeamQuotaPeriod
  allowed_group_ids?: number[]
  role?: 'admin' | 'member'
  status?: 'active' | 'suspended'
  quota_limit?: number
}

export interface CreateTeamInvitationRequest {
  quota_period?: TeamQuotaPeriod
  allowed_group_ids?: number[]
  quota_limit?: number
  send_email?: boolean
  invite_type?: TeamInviteType
  invitee_email?: string
  invitee_user_id?: number
  role?: 'admin' | 'member'
  max_uses?: number
  expires_in_hours?: number
}

export interface TeamWalletDepositRequest {
  amount: number
  wait_for_settlement?: boolean
  ref_id?: string
  note?: string
  password?: string
  verification?: ApiKeyVerificationPayload
}

export interface TeamWalletWithdrawRequest {
  amount: number
  ref_id?: string
  note?: string
  password?: string
  verification?: ApiKeyVerificationPayload
}

export interface TeamTransferOwnershipRequest {
  target_user_id: number
  password?: string
  verification?: ApiKeyVerificationPayload
}

export interface TeamDissolveRequest {
  password?: string
  verification?: ApiKeyVerificationPayload
}

export interface TeamUsageDateRangeParams {
  start_date?: string
  end_date?: string
}

export interface TeamUsageQueryParams {
  page?: number
  page_size?: number
  sort_by?: string
  sort_order?: 'asc' | 'desc'
  user_id?: number
  api_key_id?: number
  group_id?: number
  request_id?: string
  model?: string
  request_type?: UsageRequestType
  stream?: boolean
  start_date?: string
  end_date?: string
  timezone?: string
}

export interface TeamAPIKeyListParams {
  page?: number
  page_size?: number
  sort_by?: string
  sort_order?: 'asc' | 'desc'
  search?: string
  status?: string
  group_id?: number | string
}

export interface TeamUsageLog {
  id: number
  team_id: number
  user_id: number
  username: string
  api_key_id: number
  key_name: string
  group_id: number
  model: string
  input_tokens: number
  output_tokens: number
  cache_tokens: number
  total_cost: number
  actual_cost: number
  created_at: string
}

export type AdminTeamUsageLog = AdminUsageLog & {
  team_id?: number | null
}

// ==================== Admin Team Models ====================

export interface TeamAdminListFilters {
  page?: number
  page_size?: number
  search?: string
  status?: '' | TeamStatus
  subsite_id?: number
  owner_user_id?: number
  include_deleted?: boolean
}

export interface TeamAdminListItem extends Team {
  owner_username?: string
  owner_email?: string
  member_count: number
  api_key_count: number
}

export interface TeamAdminDetail {
  team: Team
  owner_username?: string
  owner_email?: string
  member_count: number
  api_key_count: number
  members: TeamMember[]
}

export interface UserTeamMembershipItem {
  team_id: number
  team_name: string
  team_status: TeamStatus | string
  owner_user_id: number
  subsite_id?: number | null
  role: TeamRole | string
  status: TeamMemberStatus | string
  quota_limit: number
  quota_used: number
  balance: number
  joined_at: string
  created_at: string
}

export interface AdminAdjustTeamBalanceRequest {
  amount: number
  ref_id?: string
  note?: string
}

export type TeamRequestAction = 'approve' | 'reject' | 'cancel'
export type TeamRequestKind = 'key' | 'quota'

export interface TeamAccessInput {
  kind: TeamRequestKind
  reason: string
  requested_quota?: number
  key_name?: string
  group_id?: number
}

export interface TeamAccessRequest extends TeamAccessInput {
  id: number
  team_id: number
  user_id: number
  username: string
  base_quota: number
  quota_period: TeamQuotaPeriod
  status: 'pending' | 'approved' | 'claimed' | 'rejected' | 'cancelled' | 'expired'
  review_note?: string
  reviewer_id?: number
  created_at: string
  expires_at: string
  reviewed_at?: string
  key_id?: number
  can_review: boolean
  can_claim: boolean
  can_cancel: boolean
}

export interface TeamRequestMetrics {
  pending_review: number
  ready_to_claim: number
  my_pending: number
}

export interface TeamAccessPage extends TeamRequestMetrics {
  items: TeamAccessRequest[]
  total: number
  page: number
  page_size: number
  pages: number
}

export interface TeamAttention {
  pending_invitations: number
  near_limit: { user_id: number; username: string; used: number; limit: number }[]
}
