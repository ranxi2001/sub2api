import { afterEach, describe, expect, it, vi } from 'vitest'
import { videoTasksAPI } from '../videoTasks'

afterEach(() => { localStorage.clear(); vi.unstubAllGlobals() })

describe('video media transport', () => {
  it('uses JWT headers, opaque paths and refuses redirects', async () => {
    localStorage.setItem('auth_token', 'synthetic-jwt')
    const fetch = vi.fn().mockResolvedValue(new Response('video', { headers: { 'Content-Type': 'video/mp4' } }))
    vi.stubGlobal('fetch', fetch)
    const blob = await videoTasksAPI.media('directory-id', 'output-id', new AbortController().signal)
    expect(blob.size).toBe(5)
    const [url, options] = fetch.mock.calls[0]!
    expect(url).toContain('/video-tasks/directory-id/outputs/output-id/content')
    expect(url).not.toContain('synthetic-jwt')
    expect(options.redirect).toBe('error')
    expect(options.headers.Authorization).toBe('Bearer synthetic-jwt')
  })
  it('rejects non-video responses and oversized declared lengths', async () => {
    const cases: Record<string, string>[] = [{ 'Content-Type': 'text/html' }, { 'Content-Type': 'video/mp4', 'Content-Length': String(65 * 1024 * 1024) }]
    for (const headers of cases) {
      vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('fixture', { headers })))
      await expect(videoTasksAPI.media('task', 'output', new AbortController().signal)).rejects.toThrow()
    }
  })
})
