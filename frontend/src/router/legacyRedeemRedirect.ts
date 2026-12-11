import type { RouteLocationGeneric, RouteLocationNormalized, RouteLocationRaw } from 'vue-router'

export function redirectLegacyRedeem(to: RouteLocationGeneric): RouteLocationRaw {
  return {
    path: '/billing',
    query: { ...to.query, tab: 'redeem' },
    hash: to.hash,
  }
}

export function isLegacyRedeemNavigation(
  to: Pick<RouteLocationNormalized, 'path' | 'redirectedFrom'>,
): boolean {
  return to.path === '/redeem' || to.redirectedFrom?.path === '/redeem'
}
