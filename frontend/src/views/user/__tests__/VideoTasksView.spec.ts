import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createPinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import VideoTasksView from '../VideoTasksView.vue'
import { videoTasksAPI, type VideoTask } from '@/api/videoTasks'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'

vi.mock('@/api/videoTasks', () => ({ videoTasksAPI: { list: vi.fn(), get: vi.fn(), keys: vi.fn(), media: vi.fn() } }))
let wrapper: ReturnType<typeof mount> | undefined
const task: VideoTask = {
  id: '1489f9a5-08cb-408e-9549-5ca9a0842ee0', task_id: 'video_1489f9a5-08cb-408e-9549-5ca9a0842ee0',
  api_key_id: 17, api_key_name: 'Studio', model: 'fixture-video', protocol: 'openai_video_create', endpoint: '/v1/videos',
  status: 'completed', prompt_summary: 'Ocean ***', requested_resolution: '1280x720', requested_duration_seconds: 8,
  resolution: null, created_at: '2026-12-01T10:00:00Z', refreshed_at: '2026-12-03T10:00:00Z', output_count: 2, generation_duration_ms: null,
  video_duration_seconds: 8, actual_cost: null, settlement_status: 'unknown', refund_status: 'unknown', refresh_error: '',
  outputs: [{ id: 'a', availability: 'unverified' }, { id: 'b', availability: 'unverified' }]
}
beforeEach(() => {
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
  vi.mocked(videoTasksAPI.list).mockReset().mockResolvedValue({ items: [task], total: 1, page: 1, page_size: 20, pages: 1 })
  vi.mocked(videoTasksAPI.get).mockReset().mockResolvedValue({ ...task, precharged_amount: '2.50000000', refund_amount: '2.50000000', settlement_status: 'released', refund_status: 'refunded' })
  vi.mocked(videoTasksAPI.keys).mockReset().mockResolvedValue([{ id: 17, name: 'Studio' }])
})
afterEach(() => { wrapper?.unmount(); wrapper = undefined; document.body.innerHTML = ''; vi.restoreAllMocks() })
describe('video task page', () => {
  for (const locale of ['en', 'zh']) {
    it(`renders ${locale} filters, unknown costs and a player for every output`, async () => {
      wrapper = mount(VideoTasksView, { attachTo: document.body, global: {
        plugins: [createPinia(), createI18n({ legacy: false, locale, messages: { en, zh } })],
        stubs: { AppLayout: { template: '<main><slot /></main>' }, VideoTaskOutput: { props: ['output'], template: '<section data-testid="real-output-slot">{{ output.id }}</section>' } }
      } })
      await flushPromises()
      expect(wrapper.text()).toContain('Studio')
      expect(wrapper.text()).toContain(locale === 'en' ? 'Unknown' : '未知')
      expect(wrapper.text()).not.toContain('$0')
      await wrapper.get('[data-testid="filter-model"]').setValue('another-model')
      await wrapper.get('form').trigger('submit'); await flushPromises()
      expect(vi.mocked(videoTasksAPI.list).mock.calls.at(-1)![0].model).toBe('another-model')
      await wrapper.get('[data-testid="task-detail"]').trigger('click'); await flushPromises()
      expect(document.querySelectorAll('[data-testid="real-output-slot"]')).toHaveLength(2)
      const detail = document.querySelector('[data-testid="video-task-detail"]')!.textContent!
      expect(detail).toContain('/v1/videos')
      expect(detail).toContain('$2.50000000 USD')
      expect(detail).toContain(locale === 'en' ? 'Refunded' : '已退款')
      const fields = [...document.querySelectorAll('[data-testid="video-task-detail"] dl > div')]
      const generation = fields.find(field => field.querySelector('dt')?.textContent === (locale === 'en' ? 'Total generation time' : '总生成耗时'))!
      const video = fields.find(field => field.querySelector('dt')?.textContent === (locale === 'en' ? 'Video duration' : '视频时长'))!
      expect(generation.querySelector('dd')!.textContent).toBe(locale === 'en' ? 'Unknown' : '未知')
      expect(video.querySelector('dd')!.textContent).toBe('8 s')
      expect(detail).not.toContain('https://')
      expect(wrapper.text()).not.toContain('videoTasks.')
    })
  }
})
