import { createApp, h } from 'vue'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter } from 'vue-router'
import { createI18n } from 'vue-i18n'
import Page from '__COMPONENT__'
import en from './src/i18n/locales/en/index.ts'
import zh from './src/i18n/locales/zh/index.ts'
import { useAppStore } from './src/stores/app.ts'
import { useAuthStore } from './src/stores/auth.ts'
import apiClient from './src/api/client.ts'
import './src/style.css'

const before = __BEFORE__
const locale = new URLSearchParams(location.search).get('lang') || 'en'
const pinia = createPinia()
const router = createRouter({ history: createMemoryHistory(), routes: __ROUTES__.map(path => ({ path, component: { render: () => null } })) })
await router.push('/usage')
await router.isReady()
const appStore = useAppStore(pinia)
appStore.$patch({ publicSettingsLoaded: true, siteName: 'Sub2API', cachedPublicSettings: { site_name: 'Sub2API', backend_mode_enabled: false, payment_enabled: false, subscription_enabled: false }, sidebarCollapsed: false })
useAuthStore(pinia).$patch({ token: 'synthetic-fixture-session', user: { id: 42, username: 'Fixture', email: 'fixture@example.com', role: 'user', status: 'active', balance: 1 } })
apiClient.defaults.adapter = async config => ({ data: { code: 0, data: config.url?.includes('unread') ? { unread_count: 0 } : { items: [], total: 0 } }, status: 200, statusText: 'OK', headers: {}, config })

if (!before) {
  const { videoTasksAPI } = await import('./src/api/videoTasks.ts')
  const one = {
    id: '1489f9a5-08cb-408e-9549-5ca9a0842ee0', task_id: 'video_1489f9a5-08cb-408e-9549-5ca9a0842ee0', api_key_id: 17, api_key_name: 'Studio',
    model: 'fixture-video', protocol: 'openai_video_create', endpoint: '/v1/videos', status: 'completed', prompt_summary: 'Ocean waves ***…',
    requested_resolution: '1280x720', requested_duration_seconds: 8, resolution: '1280x720', created_at: '2026-12-01T10:00:00Z', refreshed_at: '2026-12-01T10:00:22Z',
    output_count: 2, generation_duration_ms: 22000, video_duration_seconds: 8, actual_cost: '0.12345678', settlement_status: 'settled', refund_status: 'unknown', refresh_error: '',
    outputs: [{ id: 'fixture-output-one', availability: 'unverified' }, { id: 'fixture-output-two', availability: 'unverified' }]
  }
  const two = { ...one, id: '2789f9a5-08cb-408e-9549-5ca9a0842ee0', task_id: 'video_2789f9a5-08cb-408e-9549-5ca9a0842ee0', model: 'fixture-wan', status: 'in_progress', actual_cost: null, output_count: null, generation_duration_ms: null, video_duration_seconds: null, settlement_status: 'unknown', outputs: [] }
  const three = { ...two, id: '3789f9a5-08cb-408e-9549-5ca9a0842ee0', task_id: 'video_3789f9a5-08cb-408e-9549-5ca9a0842ee0', model: 'fixture-seedance', status: 'failed' }
  videoTasksAPI.list = async query => {
    const items = [one, two, three].filter(row => (!query.model || row.model === query.model) && (!query.status || row.status === query.status) && (!query.task_id || row.task_id === query.task_id))
    return { items, total: items.length, page: 1, page_size: 20, pages: 1 }
  }
  videoTasksAPI.get = async id => [one, two, three].find(row => row.id === id)
  videoTasksAPI.keys = async () => [{ id: 17, name: 'Studio' }]
  const videos = new Map()
  videoTasksAPI.media = async (_id, output, signal) => {
    if (signal.aborted) throw new DOMException('Aborted', 'AbortError')
    if (videos.has(output)) return videos.get(output)
    const canvas = document.createElement('canvas'); canvas.width = 640; canvas.height = 360
    const ctx = canvas.getContext('2d')
    const paint = () => { ctx.fillStyle = output.endsWith('one') ? '#125985' : '#6b3a80'; ctx.fillRect(0, 0, 640, 360); ctx.fillStyle = 'white'; ctx.font = '28px sans-serif'; ctx.fillText(output.endsWith('one') ? 'Synthetic output 1' : 'Synthetic output 2', 170, 185) }
    paint()
    const stream = canvas.captureStream(10)
    const recorder = new MediaRecorder(stream, { mimeType: 'video/webm' })
    const chunks = []
    const done = new Promise(resolve => { recorder.ondataavailable = event => chunks.push(event.data); recorder.onstop = () => resolve(new Blob(chunks, { type: 'video/webm' })) })
    recorder.start(); const timer = setInterval(paint, 100)
    await new Promise(resolve => setTimeout(resolve, 700)); recorder.stop(); clearInterval(timer)
    const blob = await done; stream.getTracks().forEach(track => track.stop()); videos.set(output, blob)
    return blob
  }
}

const app = createApp({ render: () => h(Page) })
app.use(pinia); app.use(router); app.use(createI18n({ legacy: false, locale, messages: { en, zh } }))
app.mount('#app')
window.__videoTaskFixtureReady = true
