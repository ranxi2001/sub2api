import { describe, expect, it } from 'vitest'
import { readOpsErrorReportLink } from '../opsErrorReportLink'

describe('operations error report email links', () => {
  const query = {
    tab: 'errors', start_date: '2026-12-04T09:32:00.123Z', end_date: '2026-12-04T09:37:00.123Z',
    account_id: '42', group_id: '7', platform: 'openai', model: 'model/a + 漢',
    error_code: 'rate_limit_exceeded', reason_key: 'b'.repeat(32), report_key: 'a'.repeat(32),
    client_status: '200', upstream_status: '0', report_balance_mode: 'collapse',
  }
  it('round-trips encoded dimensions and the exact UTC exclusive end', () => {
    const encoded = new URLSearchParams(query).toString()
    const decoded = Object.fromEntries(new URLSearchParams(encoded))
    expect(readOpsErrorReportLink(decoded)).toEqual({
      start_time: query.start_date, end_time: query.end_date, account_id: 42, group_id: 7,
      platform: 'openai', model: query.model, error_code: query.error_code, reason_key: query.reason_key,
      report_key: query.report_key, client_status: 200, upstream_status: 0, report_balance_mode: 'collapse',
    })
  })
  it.each([
    { end_date: query.start_date }, { start_date: '2026-12-04' }, { upstream_status: '-1' },
    { account_id: 'not-a-number' }, { report_key: 'raw error text' }, { report_balance_mode: 'invalid' },
  ])('rejects malformed fixed filters: %o', change => {
    expect(readOpsErrorReportLink({ ...query, ...change })).toBeNull()
  })
})
