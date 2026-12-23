import { onScopeDispose, ref } from 'vue'

export function retryEmailCodeAfter(error: unknown): number {
  const value = Number((error as { metadata?: { retry_after?: string } })?.metadata?.retry_after)
  return Number.isSafeInteger(value) && value > 0 ? value : 0
}

export function useEmailCodeCooldown() {
  const seconds = ref(0)
  let timer: ReturnType<typeof setInterval> | undefined
  let disposed = false
  function clear() {
    if (timer !== undefined) clearInterval(timer)
    timer = undefined
    seconds.value = 0
  }
  function start(duration = 60) {
    if (disposed || duration <= 0) return
    clear()
    seconds.value = duration
    const until = Date.now() + duration * 1000
    timer = setInterval(() => {
      seconds.value = Math.max(0, Math.ceil((until - Date.now()) / 1000))
      if (!seconds.value) clear()
    }, 1000)
  }
  onScopeDispose(() => {
    disposed = true
    clear()
  })
  return { seconds, start }
}
