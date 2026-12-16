import type { TeamQuotaPeriod, TeamDetail, TeamMember, UpdateTeamMemberRequest, TeamAPIKey } from '@/types/teams'
import type { UpdateApiKeyRequest } from '@/types'

// Older servers omit action lists. Keep their existing role checks as a
// fallback, but respect an explicit empty list returned by the server.
export function mayShowTeamAction(resource: { allowed_actions?: string[] } | null, action: string): boolean {
  if (!resource) return false
  return resource.allowed_actions?.includes(action) ?? true
}

type TeamScope = Pick<TeamDetail, 'allowed_actions' | 'my_role' | 'my_status' | 'status' | 'allow_member_key_creation'>

export function canManageTeamMember(team: TeamScope | null, actor: number, target: TeamMember) {
  if (!team || team.status !== 'active' || team.my_status !== 'active') return false
  if (!mayShowTeamAction(target, 'edit') || !actor || actor === target.user_id || target.status === 'removed' || target.role === 'owner') return false
  return team.my_role === 'owner' || (team.my_role === 'admin' && target.role === 'member')
}

export function canManageTeamKeys(team: TeamScope | null) {
  return !!team && mayShowTeamAction(team, 'create_key') && team.status === 'active' && team.my_status === 'active' &&
    (team.my_role === 'owner' || team.my_role === 'admin' || team.allow_member_key_creation)
}

export interface TeamPolicyForm {
  quota_limit: string | number
  quota_period: TeamQuotaPeriod
  allowed_group_ids: number[]
}

export function defaultTeamPolicy(): TeamPolicyForm {
  return { quota_limit: 0, quota_period: 'lifetime', allowed_group_ids: [] }
}

export function validQuota(value: string | number) {
  const n = Number(value)
  return String(value).trim().length > 0 && Number.isFinite(n) && (n === 0 || n >= 0.00000001)
}

export function memberChanges(
  member: TeamMember,
  form: { role: 'member' | 'admin'; status: 'active' | 'suspended'; quota_limit: string | number; quota_period?: TeamQuotaPeriod; allowed_group_ids?: number[] },
  owner: boolean,
): UpdateTeamMemberRequest | null {
  const value = Number(form.quota_limit)
  if (!validQuota(form.quota_limit)) return null
  const changes: UpdateTeamMemberRequest = {}
  if (owner && member.role !== form.role) changes.role = form.role
  if (member.status !== form.status) changes.status = form.status
  if (value !== (member.quota_limit ?? 0)) changes.quota_limit = value
  if (form.quota_period && form.quota_period !== (member.quota_period || 'lifetime')) changes.quota_period = form.quota_period
  if (form.allowed_group_ids) {
    const previous = new Set(member.allowed_group_ids || [])
    if (form.allowed_group_ids.length !== previous.size || form.allowed_group_ids.some(id => !previous.has(id))) {
      changes.allowed_group_ids = [...form.allowed_group_ids]
    }
  }
  return changes
}

// Missing means "preserve" in the API. An empty array explicitly removes the restriction.
export function keyChanges(key: TeamAPIKey, next: UpdateApiKeyRequest): UpdateApiKeyRequest {
  const changes: UpdateApiKeyRequest = {}
  if (next.name !== key.name) changes.name = next.name
  if (next.group_id !== key.group_id) changes.group_id = next.group_id
  if (next.quota !== (key.quota ?? 0)) changes.quota = next.quota
  if (next.concurrency_limit !== (key.concurrency_limit ?? 0)) changes.concurrency_limit = next.concurrency_limit
  if (next.rate_limit_5h !== (key.rate_limit_5h ?? 0)) changes.rate_limit_5h = next.rate_limit_5h
  if (next.rate_limit_1d !== (key.rate_limit_1d ?? 0)) changes.rate_limit_1d = next.rate_limit_1d
  if (next.rate_limit_7d !== (key.rate_limit_7d ?? 0)) changes.rate_limit_7d = next.rate_limit_7d
  if (next.status && next.status !== key.status) changes.status = next.status
  if (next.ip_whitelist && JSON.stringify(next.ip_whitelist) !== JSON.stringify(key.ip_whitelist ?? [])) {
    changes.ip_whitelist = next.ip_whitelist
  }
  return changes
}
