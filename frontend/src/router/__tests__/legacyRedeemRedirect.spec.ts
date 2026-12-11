import { describe, expect, it } from 'vitest'
import type { RouteLocationGeneric, RouteLocationNormalized } from 'vue-router'
import { isLegacyRedeemNavigation, redirectLegacyRedeem } from '../legacyRedeemRedirect'

describe('legacy redemption route', () => {
  it('preserves deep-link query and hash while selecting the redemption tab', () => {
    const source = {
      query: { campaign: 'spring', tab: 'orders' },
      hash: '#redeem-form',
    } as RouteLocationGeneric

    expect(redirectLegacyRedeem(source)).toEqual({
      path: '/billing',
      query: { campaign: 'spring', tab: 'redeem' },
      hash: '#redeem-form',
    })
  })

  it('recognizes a legacy redirect so simple mode keeps the old restriction', () => {
    const source = { path: '/redeem' } as RouteLocationNormalized
    const destination = {
      path: '/billing',
      redirectedFrom: source,
    } as RouteLocationNormalized

    expect(isLegacyRedeemNavigation(destination)).toBe(true)
    expect(
      isLegacyRedeemNavigation({ path: '/billing', redirectedFrom: undefined } as RouteLocationNormalized),
    ).toBe(false)
  })
})
