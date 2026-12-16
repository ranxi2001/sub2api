import apiClient from './client'
import { buildApiUrl } from './url'

export interface VideoOutput { id: string; availability: 'unverified' }
export interface VideoTask {
  id: string
  task_id: string
  api_key_id: number
  api_key_name: string
  model: string
  protocol: string
  endpoint: string
  status: string
  prompt_summary: string | null
  requested_resolution: string | null
  requested_duration_seconds: number | null
  resolution: string | null
  created_at: string
  refreshed_at: string | null
  output_count: number | null
  generation_duration_ms: number | null
  video_duration_seconds: number | null
  actual_cost: string | null
  precharged_amount?: string
  refund_amount?: string
  settlement_status: string
  refund_status: string
  refresh_error: string
  outputs: VideoOutput[]
}
export interface VideoTaskPage { items: VideoTask[]; total: number; page: number; page_size: number; pages: number }
export interface VideoTaskFilters {
  task_id: string; model: string; status: string; api_key_id: string
  created_after: string; created_before: string
}
export type VideoTaskQuery = Partial<VideoTaskFilters> & { page: number; page_size: number; refresh?: number }

export const videoTasksAPI = {
  async list(params: VideoTaskQuery, signal?: AbortSignal): Promise<VideoTaskPage> {
    return (await apiClient.get<VideoTaskPage>('/video-tasks', { params, signal })).data
  },
  async get(id: string, refresh: boolean, signal?: AbortSignal): Promise<VideoTask> {
    return (await apiClient.get<VideoTask>(`/video-tasks/${encodeURIComponent(id)}`, { params: { refresh: refresh ? 1 : 0 }, signal })).data
  },
  async keys(signal?: AbortSignal): Promise<{ id: number; name: string }[]> {
    return (await apiClient.get<{ id: number; name: string }[]>('/video-tasks/keys', { signal })).data
  },
  async media(id: string, output: string, signal: AbortSignal): Promise<Blob> {
    // Never assign an authenticated API endpoint to a video element or put a
    // credential into its URL. Refuse redirects before the browser can follow.
    const token = localStorage.getItem('auth_token')
    const response = await fetch(buildApiUrl(`/video-tasks/${encodeURIComponent(id)}/outputs/${encodeURIComponent(output)}/content`), {
      signal, redirect: 'error', credentials: 'same-origin',
      headers: { Authorization: `Bearer ${token || ''}`, Accept: 'video/*' }
    })
    const type = response.headers.get('Content-Type') || ''
    const max = 64 * 1024 * 1024
    if (!response.ok || !type.startsWith('video/') || Number(response.headers.get('Content-Length')) > max || !response.body) {
      await response.body?.cancel()
      throw new Error('Video media unavailable')
    }
    const reader = response.body.getReader()
    const chunks: Uint8Array[] = []
    let size = 0
    try {
      while (true) {
        const { done, value } = await reader.read()
        if (done) break
        size += value.byteLength
        if (size > max) { await reader.cancel(); throw new Error('Video exceeds the download limit') }
        chunks.push(value)
      }
    } finally { reader.releaseLock() }
    if (!size) throw new Error('Video media unavailable')
    return new Blob(chunks, { type })
  }
}
