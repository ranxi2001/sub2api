import { describe, expect, it } from 'vitest'
import { canManageTeamKeys, canManageTeamMember, keyChanges, memberChanges } from '../teamPolicy'
import type { TeamMember, TeamAPIKey } from '@/types/teams'

const admin = { my_role: 'admin', status: 'active', my_status: 'active', allow_member_key_creation: false } as const
const member = { user_id: 3, role: 'member', status: 'active', quota_limit: 50 } as TeamMember
const form = { role: 'member', status: 'active', quota_limit: '80' } as const

describe('team editing policy', () => {
  it('never permits admins to manage themselves, peers or owners', () => {
    expect(canManageTeamMember(admin, 2, member)).toBe(true)
    expect(canManageTeamMember(admin, 3, member)).toBe(false)
    for (const role of ['owner', 'admin'] as const) {
      expect(canManageTeamMember(admin, 2, { ...member, role })).toBe(false)
    }
    expect(canManageTeamMember({ ...admin, my_role: 'owner' }, 1, { ...member, role: 'admin' })).toBe(true)
    expect(canManageTeamMember({ ...admin, status: 'disabled' }, 1, member)).toBe(false)
  })
  it('honors an explicit empty action list while supporting an older server', () => {
    expect(canManageTeamMember(admin, 2, { ...member, allowed_actions: [] })).toBe(false)
    expect(canManageTeamKeys({ ...admin, allowed_actions: [] })).toBe(false)
    expect(canManageTeamKeys({ ...admin, allowed_actions: ['create_key'] })).toBe(true)
    expect(canManageTeamKeys({ ...admin, my_role: 'member', allowed_actions: ['create_key'] })).toBe(false)
  })

  it('sends only changed fields, never a role from an administrator', () => {
    expect(memberChanges(member, form, false)).toEqual({ quota_limit: 80 })
    expect(memberChanges(member, { ...form, role: 'admin' }, false)).toEqual({ quota_limit: 80 })
    expect(memberChanges(member, { ...form, role: 'admin', quota_limit: 50 }, true)).toEqual({ role: 'admin' })
    expect(memberChanges(member, { ...form, quota_limit: '' }, true)).toBeNull()
    expect(memberChanges(member, { ...form, quota_limit: 0 }, true)).toEqual({ quota_limit: 0 })
  })
  it('applies the member key switch to all mutations', () => {
    expect(canManageTeamKeys(admin)).toBe(true)
    expect(canManageTeamKeys({ ...admin, my_role: 'member' })).toBe(false)
    expect(canManageTeamKeys({ ...admin, my_status: 'suspended' })).toBe(false)
  })
  it('keeps unknown or untouched IP limits on rename and supports explicit clearing', () => {
    const key = { name: 'before', group_id: 1, quota: 0, ip_whitelist: ['192.0.2.1'] } as TeamAPIKey
    const values = { name: 'after', group_id: 1, quota: 0, ip_whitelist: ['192.0.2.1'] }
    expect(keyChanges(key, values)).toEqual({ name: 'after' })
    expect(keyChanges({ ...key, ip_whitelist: undefined }, { ...values, ip_whitelist: [] })).toEqual({ name: 'after' })
    expect(keyChanges(key, { ...values, ip_whitelist: [] })).toEqual({ name: 'after', ip_whitelist: [] })
  })
})
