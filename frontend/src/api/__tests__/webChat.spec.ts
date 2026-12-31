import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import axios from 'axios'
import type { ApiKey } from '@/types'
import { canChat, openChat } from '../webChat'
import { apiClient } from '../client'

vi.mock('../client', () => ({ apiClient: { post: vi.fn() } }))

describe('web chat', () => {
  beforeEach(() => {
    localStorage.setItem('auth_user', JSON.stringify({ id: 7 }))
    localStorage.setItem('auth_token', 'site-session')
  })

  afterEach(() => {
    localStorage.clear()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    vi.clearAllMocks()
  })

  it('only sends the selected key ID, keeping credentials out of navigation', async () => {
    const assign = vi.fn()
    vi.stubGlobal('window', { location: { assign } })
    vi.mocked(apiClient.post).mockResolvedValue({ data: { token: 'webui-session' } })
    await openChat(22)
    expect(apiClient.post).toHaveBeenCalledWith('/web-chat/session', { key_id: 22 })
    expect(localStorage.getItem('token')).toBe('webui-session')
    expect(assign).toHaveBeenCalledWith('/chat/')
  })

  it('opens the workspace without picking a key for a general entry', async () => {
    const assign = vi.fn()
    vi.stubGlobal('window', { location: { assign } })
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

  it.each(['logout', 'switch', 'missing profile', 'invalid profile'] as const)(
    'discards a late workspace response after %s',
    async (event) => {
      const assign = vi.fn()
      vi.stubGlobal('window', { location: { assign } })
      vi.mocked(apiClient.post).mockResolvedValue({ data: { token: 'late-session' } })
      const pending = openChat(22)

      if (event === 'logout') localStorage.removeItem('auth_token')
      if (event === 'switch') localStorage.setItem('auth_user', JSON.stringify({ id: 8 }))
      if (event === 'missing profile') localStorage.removeItem('auth_user')
      if (event === 'invalid profile') localStorage.setItem('auth_user', '{')
      localStorage.setItem('token', 'current-workspace')

      await expect(pending).rejects.toThrow()
      expect(localStorage.getItem('token')).toBe('current-workspace')
      expect(assign).not.toHaveBeenCalled()
    }
  )

  it('accepts a normal access token rotation for the original account', async () => {
    const assign = vi.fn()
    vi.stubGlobal('window', { location: { assign } })
    vi.mocked(apiClient.post).mockResolvedValue({ data: { token: 'workspace' } })
    const pending = openChat()
    localStorage.setItem('auth_token', 'rotated-session')
    await pending
    expect(localStorage.getItem('token')).toBe('workspace')
    expect(assign).toHaveBeenCalledWith('/chat/')
  })

  it('does not start a workspace without an identifiable account', async () => {
    localStorage.removeItem('auth_user')
    await expect(openChat()).rejects.toThrow()
    expect(apiClient.post).not.toHaveBeenCalled()
  })

  it('renews a short remaining login before requesting the workspace grant', async () => {
    const assign = vi.fn()
    vi.stubGlobal('window', { location: { assign }, setTimeout })
    localStorage.setItem('refresh_token', 'old')
    localStorage.setItem('token_expires_at', String(Date.now() + 180000))
    const refresh = vi.spyOn(axios, 'post').mockResolvedValue({
      data: { code: 0, data: { access_token: 'fresh', refresh_token: 'next', expires_in: 3600 } }
    })
    vi.mocked(apiClient.post).mockImplementationOnce(async () => {
      expect(localStorage.getItem('auth_token')).toBe('fresh')
      return { data: { token: 'workspace' } }
    })
    await openChat()
    expect(refresh).toHaveBeenCalledTimes(1)
    expect(assign).toHaveBeenCalledWith('/chat/')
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
