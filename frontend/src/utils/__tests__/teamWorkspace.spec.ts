import { describe, expect, it } from 'vitest'
import { registrationRedirect, teamInvitationPath } from '@/utils/embedded-url'
import { ledgerCSV } from '@/utils/teamUsageCSV'
import type { TeamWalletLedgerEntry } from '@/types/teams'

describe('team workspace boundaries', () => {
  it('keeps an invitation in one path segment across signup redirects', () => {
    const token = 'tinv_' + 'fa'.repeat(24)
    expect(registrationRedirect(teamInvitationPath(token))).toBe('/teams/invite/' + token)
    const invalid = teamInvitationPath(token + '/?redirect=/admin#x')
    expect(invalid).toBe('/teams/invite/' + token + '%2F%3Fredirect%3D%2Fadmin%23x')
    expect(registrationRedirect(invalid)).toBeUndefined()
  })

  it('preserves only canonical invite links and existing app authorization redirects', () => {
    const path = '/teams/invite/tinv_' + 'af'.repeat(24)
    expect(registrationRedirect(path)).toBe(path)
    for (const other of [path + '?return=/', path + '#fragment', path.slice(0, -1), path + '/', [path], 'https://invalid.example' + path, '/' + path, '/admin']) {
      expect(registrationRedirect(other)).toBeUndefined()
    }
    const oauth = '/app-oauth/authorize?client_id=test'
    expect(registrationRedirect(oauth)).toBe(oauth)
  })

  it('quotes spreadsheet expressions and omits private account data', () => {
    const row: TeamWalletLedgerEntry = {
      team_id: 1, id: 2, action: 'deposit', actor_user_id: 3, actor_username: '  =1+1',
      amount: 4, team_balance_after: 5, user_balance_after: 77663.56, actor_email: 'hidden@example.invalid',
      created_at: '2026-12-15T08:00:00+08:00', ref_id: 'tx-01', note: '\t@name, "hi"',
    }
    const csv = ledgerCSV([row])
    expect(csv.startsWith('\uFEFFtime_utc')).toBe(true)
    expect(csv).toContain('2026-12-15T00:00:00.000Z')
    expect(csv).toContain("'  =1+1")
    expect(csv).toContain("'\t@name, \"\"hi\"\"")
    expect(csv).not.toContain('77663')
    expect(csv).not.toContain('hidden@')
  })
})
