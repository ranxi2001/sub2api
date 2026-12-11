import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { videoTasksAPI, type VideoTask, type VideoTaskFilters, type VideoTaskQuery } from '@/api/videoTasks'

export const isVideoTaskTerminal = (status: string) => ['completed', 'failed', 'cancelled'].includes(status)
const emptyFilters = (): VideoTaskFilters => ({ task_id: '', model: '', status: '', api_key_id: '', created_after: '', created_before: '' })

export function useVideoTasks() {
  const filters = reactive(emptyFilters())
  const items = ref<VideoTask[]>([])
  const selected = ref<VideoTask | null>(null)
  const keyOptions = ref<{ id: number; name: string }[]>([])
  const page = ref(1), pageSize = ref(20), total = ref(0)
  const loading = ref(false), detailLoading = ref(false), error = ref(false), detailError = ref(false)
  const invalidDates = ref(false), pollingPaused = ref(false), visible = ref(document.visibilityState === 'visible')
  let applied: Partial<VideoTaskFilters> = {}
  let timer: ReturnType<typeof setTimeout> | undefined
  let listController: AbortController | undefined, detailController: AbortController | undefined
  let optionsController: AbortController | undefined
  let generation = 0, detailGeneration = 0, polls = 0, disposed = false
  const pending = computed(() => items.value.some(task => !isVideoTaskTerminal(task.status)) || (selected.value && !isVideoTaskTerminal(selected.value.status)))

  function stopTimer() { if (timer !== undefined) clearTimeout(timer); timer = undefined }
  function schedule() {
    stopTimer()
    if (disposed || !visible.value || !pending.value || pollingPaused.value) return
    timer = setTimeout(() => { void load(true) }, 10_000)
  }
  async function readDetail(refresh: boolean) {
    if (!selected.value || !visible.value) return
    detailController?.abort()
    const controller = detailController = new AbortController()
    const current = ++detailGeneration
    const id = selected.value.id
    detailLoading.value = true
    detailError.value = false
    try {
      const task = await videoTasksAPI.get(id, refresh, controller.signal)
      if (!disposed && !controller.signal.aborted && current === detailGeneration && selected.value?.id === id) selected.value = task
    } catch {
      if (!controller.signal.aborted && current === detailGeneration) detailError.value = true
    } finally {
      if (current === detailGeneration) detailLoading.value = false
    }
  }
  async function load(automatic = false) {
    stopTimer()
    if (disposed || !visible.value || (automatic && !pending.value)) return
    if (automatic && ++polls >= 60) { pollingPaused.value = true; return }
    listController?.abort()
    const controller = listController = new AbortController()
    const current = ++generation
    loading.value = true; error.value = false
    try {
      const query: VideoTaskQuery = { ...applied, page: page.value, page_size: pageSize.value, refresh: 1 }
      const result = await videoTasksAPI.list(query, controller.signal)
      if (disposed || controller.signal.aborted || current !== generation) return
      const lastPage = Math.max(1, result.pages)
      if (page.value > lastPage) { page.value = lastPage; await load(automatic); return }
      items.value = result.items; total.value = result.total
      if (selected.value) await readDetail(!isVideoTaskTerminal(selected.value.status))
    } catch {
      if (!controller.signal.aborted && current === generation) error.value = true
    } finally {
      if (current === generation) { loading.value = false; schedule() }
    }
  }
  function close() { detailGeneration++; detailController?.abort(); selected.value = null; detailError.value = false; detailLoading.value = false; schedule() }
  async function open(task: VideoTask) { close(); selected.value = task; await readDetail(true); schedule() }
  async function search() {
    invalidDates.value = false
    const next: Partial<VideoTaskFilters> = {}
    for (const name of ['task_id', 'model', 'status', 'api_key_id'] as const) if (filters[name].trim()) next[name] = filters[name].trim()
    for (const name of ['created_after', 'created_before'] as const) {
      if (!filters[name]) continue
      const value = new Date(filters[name])
      if (Number.isNaN(value.getTime())) { invalidDates.value = true; return }
      next[name] = value.toISOString()
    }
    if (next.created_after && next.created_before && next.created_after >= next.created_before) { invalidDates.value = true; return }
    close(); applied = next; page.value = 1; polls = 0; pollingPaused.value = false
    await load()
  }
  async function reset() { Object.assign(filters, emptyFilters()); await search() }
  async function refresh() { polls = 0; pollingPaused.value = false; await load() }
  async function changePage(value: number) { close(); page.value = value; await refresh() }
  async function changePageSize(value: number) { pageSize.value = Math.min(100, value); await changePage(1) }
  function visibilityChanged() {
    visible.value = document.visibilityState === 'visible'
    stopTimer(); generation++; detailGeneration++
    listController?.abort(); detailController?.abort(); optionsController?.abort()
    loading.value = false; detailLoading.value = false
    if (visible.value) { void load(); if (!keyOptions.value.length) fetchKeys() }
  }
  function fetchKeys() {
    optionsController?.abort()
    const controller = optionsController = new AbortController()
    void videoTasksAPI.keys(controller.signal).then(value => { if (!disposed && !controller.signal.aborted) keyOptions.value = value }).catch(() => {})
  }
  onMounted(() => {
    document.addEventListener('visibilitychange', visibilityChanged)
    if (visible.value) fetchKeys()
    void load()
  })
  onUnmounted(() => {
    disposed = true; generation++; detailGeneration++; stopTimer()
    listController?.abort(); detailController?.abort(); optionsController?.abort()
    document.removeEventListener('visibilitychange', visibilityChanged)
  })
  return { filters, items, selected, keyOptions, page, pageSize, total, loading, detailLoading, error, detailError,
    invalidDates, pollingPaused, visible, search, reset, refresh, changePage, changePageSize, open, close,
    retryDetail: () => readDetail(true) }
}
