import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import VideoTaskOutput from './VideoTaskOutput.vue'
import { videoTasksAPI } from '@/api/videoTasks'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/videoTasks', () => ({ videoTasksAPI: { media: vi.fn() } }))
beforeEach(() => {
  vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: vi.fn(() => 'blob:video-output'), revokeObjectURL: vi.fn() }))
  vi.mocked(videoTasksAPI.media).mockReset().mockResolvedValue(new Blob(['fixture'], { type: 'video/mp4' }))
})
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks() })

describe('per-output media', () => {
  it('plays and downloads the same authenticated blob without exposing a remote location', async () => {
    const wrapper = mount(VideoTaskOutput, { props: { taskId: 'task-one', output: { id: 'output-two', availability: 'unverified' }, index: 1, visible: true } })
    expect(videoTasksAPI.media).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="video-load"]').trigger('click'); await flushPromises()
    expect(videoTasksAPI.media).toHaveBeenCalledWith('task-one', 'output-two', expect.any(AbortSignal))
    expect(wrapper.get('video').attributes('src')).toBe('blob:video-output')
    expect(wrapper.get('a').attributes('href')).toBe(wrapper.get('video').attributes('src'))
    expect(wrapper.get('a').attributes('download')).toContain('output-two')
    await wrapper.setProps({ visible: false })
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:video-output')
    expect(wrapper.find('video').exists()).toBe(false)
    wrapper.unmount()
  })
  it('cancels pending media when hidden and ignores a late response', async () => {
    let finish!: (blob: Blob) => void
    vi.mocked(videoTasksAPI.media).mockImplementation(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mount(VideoTaskOutput, { props: { taskId: 'task-one', output: { id: 'output-one', availability: 'unverified' }, index: 0, visible: true } })
    const signal = vi.mocked(videoTasksAPI.media).mock.calls[0]![2]
    await wrapper.setProps({ visible: false })
    expect(signal.aborted).toBe(true)
    finish(new Blob(['late'], { type: 'video/mp4' })); await flushPromises()
    expect(URL.createObjectURL).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})
