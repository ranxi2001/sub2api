import { afterEach, describe, expect, it, vi } from 'vitest'
import type { ApiKey } from '@/types'
import { canChat, openChat } from '../webChat'
import { apiClient } from '../client'

vi.mock('../client', () => ({ apiClient: { post: vi.fn() } }))

describe('web chat', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    vi.clearAllMocks()
  })

  it('only sends the selected key ID, keeping credentials out of navigation', async () => {
    const assign = vi.fn()
    const setItem = vi.fn()
    vi.stubGlobal('window', { location: { assign } })
    vi.stubGlobal('localStorage', { setItem })
    vi.mocked(apiClient.post).mockResolvedValue({ data: { token: 'webui-session' } })
    await openChat(22)
    expect(apiClient.post).toHaveBeenCalledWith('/web-chat/session', { key_id: 22 })
    expect(setItem).toHaveBeenCalledWith('token', 'webui-session')
    expect(assign).toHaveBeenCalledWith('/chat/')
  })

  it('opens the workspace without picking a key for a general entry', async () => {
    const assign = vi.fn()
    vi.stubGlobal('window', { location: { assign } })
    vi.stubGlobal('localStorage', { setItem: vi.fn() })
    vi.mocked(apiClient.post).mockResolvedValue({ data: { token: 'workspace' } })
    await openChat()
    expect(apiClient.post).toHaveBeenCalledWith('/web-chat/session', {})
    expect(assign).toHaveBeenCalledWith('/chat/')
  })

  it('does not navigate when sign-in fails', async () => {
    const assign = vi.fn()
    vi.stubGlobal('window', { location: { assign } })
    vi.mocked(apiClient.post).mockResolvedValue({ data: {} })
    await expect(openChat(21)).rejects.toThrow()
    expect(assign).not.toHaveBeenCalled()
  })

  it('excludes hidden, inactive, expired, exhausted and IP-restricted keys', () => {
    const valid = { key: 'fixture', group_id: 8, status: 'active' } as ApiKey
    expect(canChat(valid)).toBe(true)
    for (const patch of [{ key: '' }, { status: 'inactive' }, { expires_at: '2000-01-01' },
      { quota: 2, quota_used: 2 }, { ip_blacklist: ['localhost'] }, { group_id: null }, { pelican_self_test: true }]) {
      expect(canChat({ ...valid, ...patch } as ApiKey)).toBe(false)
    }
  })
})
