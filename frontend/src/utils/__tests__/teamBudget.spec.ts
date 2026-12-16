import { describe, expect, it } from 'vitest'
import { teamBudget, nextQuotaMonth } from '../teamBudget'

describe('personal and shared budget indicators', () => {
  it('distinguishes an unlimited account from a depleted one', () => {
    expect(teamBudget(5, 0)).toMatchObject({ remaining: null, percent: null, threshold: 0 })
    expect(teamBudget(5, null)).toMatchObject({ remaining: null, percent: null })
    expect(teamBudget(5.1, 5)).toMatchObject({ remaining: 0, threshold: 100 })
  })
  it('does not round a user into the next threshold', () => {
    expect([79.999, 80, 94.99, 95, 99.999, 100].map(x => teamBudget(x, 100).threshold)).toEqual([0, 80, 80, 95, 95, 100])
    expect(teamBudget(99.999, 100).percent).toBe(99.9)
  })
  it('follows UTC even at the year boundary', () => {
    expect(nextQuotaMonth(new Date('2027-01-01T07:59:59+08:00'))).toBe('2027-01-01')
    expect(nextQuotaMonth(new Date('2027-01-01T08:00:00+08:00'))).toBe('2027-02-01')
  })
})
