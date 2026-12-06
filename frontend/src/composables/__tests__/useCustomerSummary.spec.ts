import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { createPinia, disposePinia, setActivePinia, type Pinia } from 'pinia'
import { nextTick } from 'vue'
import { usageAPI, type UserDashboardStats } from '@/api/usage'
import { useCustomerSummary } from '../useCustomerSummary'
import { useAuthStore } from '@/stores/auth'

const logoutRequest = vi.hoisted(() => ({ wait: () => Promise.resolve() }))

vi.mock('@/api/usage', () => ({ usageAPI: { getDashboardStats: vi.fn() } }))
vi.mock('@/stores/auth', async () => {
  const { defineStore } = await import('pinia')
  const { computed, ref } = await import('vue')
  return { useAuthStore: defineStore('auth', () => {
  const user = ref<{ id: number; balance: number } | null>({ id: 1, balance: 10 })
  const isAuthenticated = computed(() => !!user.value)
  async function logout() { await logoutRequest.wait(); user.value = null }
  return { user, isAuthenticated, logout }
}) }
})
const snapshot = (cost: number) => ({ today_actual_cost: cost } as UserDashboardStats)
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}
let pinia: Pinia
beforeEach(() => { pinia = createPinia(); setActivePinia(pinia); vi.resetAllMocks(); vi.useFakeTimers() })
afterEach(() => { disposePinia(pinia); vi.useRealTimers() })

describe('shared customer summary', () => {
  it('shares concurrent consumers and respects TTL, including a zero expense', async () => {
    const pending = deferred<UserDashboardStats>()
    vi.mocked(usageAPI.getDashboardStats).mockReturnValueOnce(pending.promise).mockResolvedValue(snapshot(2))
    const first = useCustomerSummary(), second = useCustomerSummary()
    const a = first.refresh(), b = second.refresh()
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(1)
    pending.resolve(snapshot(0)); await Promise.all([a, b])
    expect(second.stats.value?.today_actual_cost).toBe(0)
    await second.refresh()
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(1)
    vi.advanceTimersByTime(60_001); await first.refresh()
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(2)
    expect(second.stats.value?.today_actual_cost).toBe(2)
  })

  it('clears synchronously on A → B → A and ignores the original A response', async () => {
    const old = deferred<UserDashboardStats>(), current = deferred<UserDashboardStats>()
    vi.mocked(usageAPI.getDashboardStats).mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const summary = useCustomerSummary(), auth = useAuthStore()
    const a = summary.refresh()
    const signal = vi.mocked(usageAPI.getDashboardStats).mock.calls[0][0]?.signal
    auth.user = { id: 2, balance: 20 } as typeof auth.user
    expect(summary.stats.value).toBeNull(); expect(summary.loading.value).toBe(false)
    expect(signal?.aborted).toBe(true)
    auth.user = { id: 1, balance: 10 } as typeof auth.user
    const b = summary.refresh()
    old.resolve(snapshot(99)); await a
    expect(summary.stats.value).toBeNull(); expect(summary.loading.value).toBe(true)
    current.resolve(snapshot(3)); await b
    expect(summary.stats.value?.today_actual_cost).toBe(3)
    await auth.logout()
    expect(summary.stats.value).toBeNull(); expect(summary.updatedAt.value).toBeNull()
  })

  it('preserves a successful snapshot on failure and retries instead of caching errors', async () => {
    vi.mocked(usageAPI.getDashboardStats).mockResolvedValueOnce(snapshot(5)).mockRejectedValueOnce(new Error('offline')).mockResolvedValue(snapshot(6))
    const summary = useCustomerSummary()
    await summary.refresh(); const timestamp = summary.updatedAt.value
    await summary.refresh(true)
    expect(summary.stats.value?.today_actual_cost).toBe(5)
    expect(summary.updatedAt.value).toBe(timestamp); expect(summary.error.value).toBeTruthy()
    await summary.refresh()
    expect(summary.error.value).toBeNull(); expect(summary.stats.value?.today_actual_cost).toBe(6)
  })

  it('coalesces forced refreshes after an in-flight pre-payment snapshot', async () => {
    const old = deferred<UserDashboardStats>()
    vi.mocked(usageAPI.getDashboardStats).mockReturnValueOnce(old.promise).mockResolvedValue(snapshot(7))
    const summary = useCustomerSummary()
    const first = summary.refresh(), forced = summary.refresh(true), alsoForced = summary.refresh(true)
    old.resolve(snapshot(1)); await Promise.all([first, forced, alsoForced])
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(2)
    expect(summary.stats.value?.today_actual_cost).toBe(7)
  })

  it('refreshes an active snapshot when redemption changes the shared balance', async () => {
    vi.mocked(usageAPI.getDashboardStats).mockResolvedValue(snapshot(8))
    const summary = useCustomerSummary(); await summary.refresh()
    useAuthStore().user!.balance = 30
    await nextTick(); await summary.refresh()
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(2)
  })

  it('does not interpret another user balance as a payment refresh', async () => {
    const pending = deferred<UserDashboardStats>()
    vi.mocked(usageAPI.getDashboardStats).mockResolvedValueOnce(snapshot(1)).mockReturnValueOnce(pending.promise)
    const summary = useCustomerSummary(); await summary.refresh()
    useAuthStore().user = { id: 2, balance: 100 } as ReturnType<typeof useAuthStore>['user']
    const load = summary.refresh()
    await nextTick()
    pending.resolve(snapshot(2)); await load
    await nextTick()
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(2)
    expect(summary.stats.value?.today_actual_cost).toBe(2)
  })

  it('blocks refresh throughout asynchronous logout revocation', async () => {
    const revocation = deferred<void>()
    logoutRequest.wait = () => revocation.promise
    vi.mocked(usageAPI.getDashboardStats).mockResolvedValue(snapshot(4))
    const summary = useCustomerSummary(), auth = useAuthStore()
    await summary.refresh()
    const exiting = auth.logout()
    expect(auth.isAuthenticated).toBe(true)
    expect(summary.stats.value).toBeNull()
    await summary.refresh(true)
    await summary.refresh()
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(1)
    expect(summary.stats.value).toBeNull()
    revocation.resolve(); await exiting
    auth.user = { id: 2, balance: 20 } as typeof auth.user
    await summary.refresh()
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(2)
    logoutRequest.wait = () => Promise.resolve()
  })

  it('does not leak data between Pinia instances or start polling on its own', async () => {
    vi.mocked(usageAPI.getDashboardStats).mockResolvedValue(snapshot(9))
    await useCustomerSummary().refresh()
    const other = createPinia(); setActivePinia(other)
    expect(useCustomerSummary().stats.value).toBeNull()
    vi.advanceTimersByTime(120_000)
    expect(usageAPI.getDashboardStats).toHaveBeenCalledTimes(1)
    disposePinia(other)
  })
})
