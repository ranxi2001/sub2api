import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { getVersion, performUpdate, rollback, restartService } from '@/api/admin/system'

type Operation = 'update' | 'rollback'
type Phase = 'idle' | 'running' | 'restart_required' | 'unknown' | 'failed'
type RestartState = 'idle' | 'requesting' | 'accepted' | 'unknown' | 'failed'
const recoveryKey = 'system-update-recovery'

function apiError(error: unknown) {
  const value = error as {
    status?: number; code?: string | number; reason?: string; message?: string
    response?: { status?: number; data?: { code?: string | number; reason?: string; message?: string } }
  }
  return {
    status: value?.status ?? value?.response?.status ?? 0,
    code: value?.code ?? value?.response?.data?.code,
    reason: value?.reason ?? value?.response?.data?.reason,
    message: value?.response?.data?.message || value?.message || ''
  }
}

function isDefiniteFailure(error: ReturnType<typeof apiError>) {
  // A timeout or a gateway error cannot tell us whether installation completed.
  return error.status >= 400 && ![408, 502, 503, 504].includes(error.status) &&
    (error.status < 500 || typeof error.code === 'number' || !!error.reason)
}

export const useSystemUpdateStore = defineStore('systemUpdate', () => {
  const phase = ref<Phase>('idle')
  const operation = ref<Operation | null>(null)
  const error = ref('')
  const ready = ref(false)
  const checking = ref(false)
  const localPending = ref(false)
  const restartState = ref<RestartState>('idle')
  const restartError = ref('')
  let revision = 0
  let statusRequest: Promise<void> | null = null
  let restored = false

  // A reload loses promises. Retain only a conservative marker, never credentials
  // or a command to replay. The server remains the authority for recovery.
  try {
    const saved = sessionStorage.getItem(recoveryKey)
    if (saved === 'restart_required' || saved === 'unknown') {
      phase.value = saved
      restored = true
    }
  } catch { /* Storage can be unavailable; in-memory single flight still works. */ }

  function remember() {
    try {
      if (phase.value === 'idle' || phase.value === 'failed') {
        sessionStorage.removeItem(recoveryKey)
      } else {
        sessionStorage.setItem(recoveryKey, phase.value === 'restart_required' ? phase.value : 'unknown')
      }
    } catch { /* Recovery still works through the read-only status endpoint. */ }
  }

  const canMutate = computed(() => ready.value && phase.value === 'idle' && !localPending.value)
  const needRestart = computed(() => phase.value === 'restart_required')
  const running = computed(() => phase.value === 'running')

  function reconcile(): Promise<void> {
    if (statusRequest) return statusRequest
    const startedAt = revision
    checking.value = true
    statusRequest = (async () => {
      let receivedStatus = false
      try {
        const status = await getVersion()
        receivedStatus = true
        // A read begun before a POST or its completion cannot erase newer state.
        if (startedAt !== revision || localPending.value) return
        const known = typeof status.in_progress === 'boolean' && typeof status.restart_required === 'boolean'
        if (!known) return // Legacy response: absence is not false.
        if (status.restart_required) {
          phase.value = 'restart_required'
        } else if (phase.value === 'restart_required' && !restored) {
          return // Keep a confirmed install sticky until a full page reload.
        } else if (status.in_progress) {
          phase.value = 'running'
        } else if (phase.value === 'unknown' || phase.value === 'running') {
          // Idle alone does not prove the outcome of a disconnected POST.
          phase.value = 'unknown'
        } else {
          phase.value = 'idle'
        }
        operation.value = status.operation === 'update' || status.operation === 'rollback' ? status.operation : null
        restored = false
        error.value = ''
        remember()
      } catch {
        // A failed read is not evidence that an installation was submitted.
        // Preserve real mutation/recovery uncertainty without inventing it.
      } finally {
        if (startedAt === revision) ready.value = receivedStatus || phase.value !== 'idle'
        checking.value = false
        statusRequest = null
      }
    })()
    return statusRequest
  }

  async function run(kind: Operation, version?: string) {
    if (!canMutate.value) return
    revision++
    restored = false
    localPending.value = true
    operation.value = kind
    phase.value = 'running'
    error.value = ''
    remember()
    try {
      const result = await (kind === 'update' ? performUpdate() : rollback(version))
      phase.value = result.need_restart === true ? 'restart_required'
        : result.already_up_to_date === true || result.need_restart === false ? 'idle' : 'unknown'
    } catch (cause) {
      const failure = apiError(cause)
      if (failure.status === 409 && failure.reason === 'SYSTEM_RESTART_REQUIRED') {
        phase.value = 'restart_required'
      } else {
        phase.value = isDefiniteFailure(failure) && failure.reason !== 'SYSTEM_OPERATION_BUSY' ? 'failed' : 'unknown'
        error.value = failure.message
      }
    } finally {
      revision++
      localPending.value = false
      remember()
    }
    // Only read after an ambiguous result. Never replay an update or rollback.
    if (phase.value === 'unknown') await reconcile()
  }

  async function restart() {
    if (!needRestart.value || ['requesting', 'accepted', 'unknown'].includes(restartState.value)) return
    revision++
    restartState.value = 'requesting'
    restartError.value = ''
    try {
      const receipt = await restartService()
      // An acknowledgement only means scheduled, not that restart succeeded.
      restartState.value = 'accepted'
      return receipt
    } catch (cause) {
      const failure = apiError(cause)
      restartState.value = isDefiniteFailure(failure) ? 'failed' : 'unknown'
      restartError.value = failure.message
    } finally {
      revision++
    }
  }

  return {
    phase, operation, error, ready, checking, localPending, restartState, restartError,
    canMutate, needRestart, running, reconcile, run, restart
  }
})
