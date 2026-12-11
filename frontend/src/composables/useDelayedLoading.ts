import { getCurrentScope, onScopeDispose, ref, watch, type Ref } from 'vue'

export interface UseDelayedLoadingOptions {
  delayMs?: number
  hasData?: Ref<boolean> | (() => boolean)
}

const DEFAULT_DELAY_MS = 180

function readBooleanSource(source?: Ref<boolean> | (() => boolean)): boolean {
  if (!source) return false
  return typeof source === 'function' ? Boolean(source()) : Boolean(source.value)
}

/**
 * Delays showing a skeleton/loading placeholder so fast loads (<180ms) never flash,
 * and suppresses loading indicators completely while cached or previously loaded data
 * is already rendered (`hasData` is true).
 */
export function useDelayedLoading(
  loading: Ref<boolean> | (() => boolean),
  options?: UseDelayedLoadingOptions
): Ref<boolean> {
  const rawDelay = options?.delayMs ?? DEFAULT_DELAY_MS
  const delayMs = Number.isFinite(rawDelay) ? Math.max(0, rawDelay) : DEFAULT_DELAY_MS
  const visible = ref(false)

  let timer: ReturnType<typeof setTimeout> | null = null

  const clearTimer = (): void => {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  watch(
    [() => readBooleanSource(loading), () => readBooleanSource(options?.hasData)],
    ([isLoading, hasData]) => {
      if (hasData || !isLoading) {
        clearTimer()
        visible.value = false
        return
      }

      if (visible.value || timer !== null) {
        return
      }

      if (delayMs === 0) {
        visible.value = true
        return
      }

      timer = setTimeout(() => {
        timer = null
        if (readBooleanSource(loading) && !readBooleanSource(options?.hasData)) {
          visible.value = true
        }
      }, delayMs)
    },
    { immediate: true, flush: 'sync' }
  )

  if (getCurrentScope()) {
    onScopeDispose(clearTimer)
  }

  return visible
}
