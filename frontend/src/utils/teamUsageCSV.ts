import type { TeamWalletLedgerEntry } from '@/types/teams'

function field(value: string | number) {
  if (typeof value === 'number') return String(value)
  // A spreadsheet must not evaluate a user-supplied name as a formula.
  const prefix = /^[\s\uFEFF]*[=+@-]/.test(value) ? "'" : ''
  return '"' + prefix + value.replace(/"/g, '""') + '"'
}

// Wallet history belongs to the team. Omit personal balances and emails.
export function ledgerCSV(items: TeamWalletLedgerEntry[]) {
  const headers = 'time_utc,team_id,entry_id,action,actor_id,actor_name,amount_usd,team_balance_usd,reference,note'
  return '\uFEFF' + [headers, ...items.map(row => [
    new Date(row.created_at).toISOString(), row.team_id, row.id, row.action, row.actor_user_id ?? '',
    row.actor_username ?? '', row.amount, row.team_balance_after, row.ref_id ?? '', row.note ?? '',
  ].map(field).join(','))].join('\r\n')
}
