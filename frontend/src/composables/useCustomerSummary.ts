import { onScopeDispose, ref, watch } from 'vue'
import { defineStore, storeToRefs } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { usageAPI, type UserDashboardStats } from '@/api/usage'

export const CUSTOMER_SUMMARY_TTL_MS = 60_000

// Pinia owns this scope: consumers share one snapshot without sharing across apps/SSR requests.
const useCustomerSummaryStore = defineStore('customerSummary', () => {
  const auth = useAuthStore()
  const stats = ref<UserDashboardStats | null>(null)
  const loading = ref(false)
  const error = ref<string | null>(null)
  const updatedAt = ref<number | null>(null)
  let epoch = 0
  let logoutPending = false
  let request: AbortController | null = null
  let inflight: Promise<void> | null = null
  let forcedRefresh: Promise<void> | null = null

  function reset() {
    epoch++
    request?.abort()
    request = null
    inflight = null
    forcedRefresh = null
    stats.value = null
    loading.value = false
    error.value = null
    updatedAt.value = null
  }

  watch([() => auth.user?.id, () => auth.isAuthenticated], () => {
    logoutPending = false
    reset()
  }, { flush: 'sync' })
  watch([() => auth.user?.id, () => auth.user?.balance], ([id, balance], [previousId, previous]) => {
    if (id === previousId && previous !== undefined && balance !== undefined && balance !== previous && (stats.value || inflight)) {
      void refresh(true)
    }
  })
  // Clear at logout initiation, even while the revocation request is pending.
  const unsubscribe = auth.$onAction(({ name }) => { if (name === 'logout') { logoutPending = true; reset() } }, true)
  onScopeDispose(() => { unsubscribe(); reset() })

  function refresh(force = false): Promise<void> {
    if (logoutPending || !auth.isAuthenticated || auth.user?.id == null) {
      reset()
      return Promise.resolve()
    }
    if (inflight) {
      if (!force) return inflight
      // A payment can finish after an ordinary fetch began. Coalesce forced consumers,
      // but ensure they await a fresh request made after the older one completes.
      if (!forcedRefresh) {
        const generation = epoch
        forcedRefresh = inflight.then(() => {
          if (epoch !== generation) return
          forcedRefresh = null
          return refresh(true)
        })
      }
      return forcedRefresh
    }
    if (!force && updatedAt.value !== null && !error.value && Date.now() - updatedAt.value < CUSTOMER_SUMMARY_TTL_MS) {
      return Promise.resolve()
    }
    const generation = epoch
    const controller = new AbortController()
    request = controller
    loading.value = true
    error.value = null
    const pending = (async () => {
      try {
        const result = await usageAPI.getDashboardStats({ signal: controller.signal })
        if (epoch !== generation || controller.signal.aborted) return
        stats.value = result
        updatedAt.value = Date.now()
      } catch {
        if (epoch === generation && !controller.signal.aborted) error.value = 'dashboard.summaryLoadError'
      } finally {
        if (epoch === generation) {
          loading.value = false
          inflight = null
          request = null
        }
      }
    })()
    inflight = pending
    return pending
  }
  return { stats, loading, error, updatedAt, refresh }
})

/** Call refresh on entry; use refresh(true) after recharge/redemption or explicit retry. */
export function useCustomerSummary() {
  const store = useCustomerSummaryStore()
  return { ...storeToRefs(store), refresh: store.refresh }
}
