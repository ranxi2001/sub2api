import { onScopeDispose, ref, shallowRef } from 'vue'

/** Latest request wins even when an adapter ignores AbortSignal. Errors retain valid data. */
export function useDashboardRequest<T>(fetcher: (signal: AbortSignal) => Promise<T>) {
  const data = shallowRef<T | null>(null)
  const loading = ref(false)
  const error = ref(false)
  let request: AbortController | null = null
  let disposed = false

  function reset() {
    request?.abort()
    request = null
    data.value = null
    loading.value = false
    error.value = false
  }

  async function load(clear = false) {
    if (disposed) return
    request?.abort()
    const current = new AbortController()
    request = current
    if (clear) data.value = null
    loading.value = true
    error.value = false
    try {
      const result = await fetcher(current.signal)
      if (!disposed && current === request && !current.signal.aborted) data.value = result
    } catch {
      if (!disposed && current === request && !current.signal.aborted) error.value = true
    } finally {
      if (!disposed && current === request) loading.value = false
    }
  }
  onScopeDispose(() => { disposed = true; reset() })
  return { data, loading, error, load, reset }
}
