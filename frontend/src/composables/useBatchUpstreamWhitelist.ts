import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { adminAPI } from '@/api/admin'

type State = 'pending' | 'submitted' | 'saved' | 'unchanged' | 'failed' | 'stopped'
export interface WhitelistRow {
  id: number
  state: State
  detail?: 'empty' | 'account_policy' | 'account_changed' | 'unverified_catalog' | 'unknown'
}

type Summary = Record<'saved' | 'unchanged' | 'failed' | 'stopped', number>

export function useBatchUpstreamWhitelist(
  scope: () => number | null,
  dialogOpen: () => boolean,
  selection: () => number[],
  onComplete: (summary: Summary, changed: boolean) => void
) {
  const ids = ref<number[]>([])
  const rows = ref<WhitelistRow[]>([])
  const busy = ref(false)
  const startedInDialog = ref(false)
  let session = 0
  let stopped = false

  function stop() {
    stopped = true
    for (const row of rows.value) {
      if (row.state === 'pending') row.state = 'stopped'
    }
  }

  function retire() {
    stop()
    session++
    rows.value = []
    ids.value = []
  }

  // Closing the dialog leaves submitted and queued work with the current accounts page.
  watch(scope, retire, { flush: 'sync' })
  onBeforeUnmount(retire)

  // A table reload must not replace the dialog's selection.
  watch([scope, dialogOpen], ([user, open]) => {
    ids.value = user != null && open ? [...selection()] : []
    startedInDialog.value = false
  }, { immediate: true })

  const visibleRows = computed(() => {
    const selected = new Set(ids.value)
    return rows.value.length === ids.value.length && rows.value.every(row => selected.has(row.id))
      ? rows.value
      : []
  })

  const valid = computed(() => ids.value.length > 0 &&
    ids.value.every(id => Number.isSafeInteger(id) && id > 0) && new Set(ids.value).size === ids.value.length)

  const canStart = computed(() => valid.value && !startedInDialog.value)

  async function run(retry: boolean, frozenBatch = false) {
    if (scope() == null || busy.value) return
    // The page's results entry retries the original batch, independent of table selection.
    if (frozenBatch) {
      if (!retry || !rows.value.length) return
    } else {
      if (!dialogOpen() || !valid.value) return
      if (retry ? !visibleRows.value.length : !canStart.value) return
    }
    if (!retry) {
      startedInDialog.value = true
      rows.value = ids.value.map(id => ({ id, state: 'pending' }))
    }
    const queue = rows.value.filter(row => row.state === (retry ? 'failed' : 'pending'))
    if (!queue.length) return
    for (const row of queue) {
      row.state = 'pending'
      row.detail = undefined
    }
    const current = session
    const adminId = scope()
    let next = 0
    stopped = false
    busy.value = true
    async function worker() {
      while (current === session && scope() === adminId && !stopped && next < queue.length) {
        const row = queue[next++]
        row.state = 'submitted'
        try {
          const result = await adminAPI.accounts.syncUpstreamModels(row.id, { apply: true, whitelist_only: true }, { timeout: 70000 })
          if (current !== session) continue
          if (result.applied && !result.skipped) {
            row.state = result.changed ? 'saved' : 'unchanged'
          } else {
            row.state = 'failed'
            const reason = result.skipped
            row.detail = reason === 'empty' || reason === 'account_policy' || reason === 'account_changed' || reason === 'unverified_catalog' ? reason : 'unknown'
          }
        } catch {
          if (current === session) {
            row.state = 'failed'
            row.detail = 'unknown'
          }
        }
      }
    }
    try {
      await Promise.all([worker(), worker()])
    } finally {
      busy.value = false
      if (current === session && scope() === adminId) {
        const summary: Summary = { saved: 0, unchanged: 0, failed: 0, stopped: 0 }
        for (const row of rows.value) {
          if (row.state !== 'pending' && row.state !== 'submitted') summary[row.state]++
        }
        onComplete(summary, queue.some(row => row.state === 'saved'))
      }
    }
  }
  return { rows: visibleRows, batchRows: rows, busy, canStart, stop, run, retryBatch: () => run(true, true) }
}
