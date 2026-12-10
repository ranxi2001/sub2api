import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useVideoTasks } from '../useVideoTasks'
import { videoTasksAPI, type VideoTask } from '@/api/videoTasks'

vi.mock('@/api/videoTasks', () => ({ videoTasksAPI: { list: vi.fn(), get: vi.fn(), keys: vi.fn() } }))

const row = (id: string, status = 'in_progress') => ({ id, task_id: `video_${id}`, status, outputs: [] } as unknown as VideoTask)
const page = (id: string, status = 'in_progress') => ({ items: [row(id, status)], total: 1, page: 1, page_size: 20, pages: 1 })
let vm: ReturnType<typeof useVideoTasks>
let wrapper: ReturnType<typeof mount> | undefined
const install = () => {
  wrapper = mount(defineComponent({ setup() { vm = useVideoTasks(); return () => null } }))
}
beforeEach(() => {
  vi.useFakeTimers()
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
  vi.mocked(videoTasksAPI.list).mockReset().mockResolvedValue(page('a'))
  vi.mocked(videoTasksAPI.keys).mockReset().mockResolvedValue([])
})
afterEach(() => { wrapper?.unmount(); vi.useRealTimers(); vi.restoreAllMocks() })

describe('video task reads', () => {
  it('polls only visible pending work and stops on terminal state', async () => {
    install(); await flushPromises()
    expect(videoTasksAPI.list).toHaveBeenCalledTimes(1)
    vi.mocked(videoTasksAPI.list).mockResolvedValue(page('a', 'completed'))
    await vi.advanceTimersByTimeAsync(10_000); await flushPromises()
    expect(videoTasksAPI.list).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(videoTasksAPI.list).toHaveBeenCalledTimes(2)
  })
  it('aborts hidden/unmounted reads and never lets old filters replace new results', async () => {
    let resolveOld!: (value: ReturnType<typeof page>) => void
    vi.mocked(videoTasksAPI.list).mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    install()
    const oldSignal = vi.mocked(videoTasksAPI.list).mock.calls[0]![1]!
    vm.filters.model = 'new-model'
    await vm.search(); await flushPromises()
    resolveOld(page('stale')); await flushPromises()
    expect(vm.items.value[0]!.id).toBe('a')
    expect(oldSignal.aborted).toBe(true)
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    const before = vi.mocked(videoTasksAPI.list).mock.calls.length
    await vi.advanceTimersByTimeAsync(60_000)
    expect(videoTasksAPI.list).toHaveBeenCalledTimes(before)
    wrapper!.unmount(); wrapper = undefined
    expect(vi.getTimerCount()).toBe(0)
  })
  it('bounds automatic polling and permits a deliberate manual refresh', async () => {
    install(); await flushPromises()
    for (let i = 0; i < 65; i++) { await vi.advanceTimersByTimeAsync(10_000); await flushPromises() }
    expect(vm.pollingPaused.value).toBe(true)
    const before = vi.mocked(videoTasksAPI.list).mock.calls.length
    await vi.advanceTimersByTimeAsync(30_000)
    expect(videoTasksAPI.list).toHaveBeenCalledTimes(before)
    await vm.refresh(); await flushPromises()
    expect(videoTasksAPI.list).toHaveBeenCalledTimes(before + 1)
  })
})
