import { beforeEach, afterEach, describe, it, expect, vi } from 'vitest'
import axios from 'axios'
import { draftKey, storeWorkspace, workspace, flushWorkspaceLogout } from '../webChatSync'

const day = 86400000
const grant = { token: 'workspace', owner: 7, key_id: 42, logout_ref: 'ref', revision: 'first' }
const next = { ...grant, token: 'second', revision: 'renewed', logout_ref: 'new' }
const json = (data: unknown) => new Response(JSON.stringify({ data }))
describe('工作台会话与草稿', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    localStorage.clear()
    localStorage.setItem('auth_user', '{"id":7}')
    localStorage.setItem('auth_token', 'access')
    localStorage.setItem('refresh_token', 'refresh')
    localStorage.setItem('token_expires_at', String(Date.now() + day))
    storeWorkspace(grant)
  })
  afterEach(() => {
    localStorage.clear()
    vi.useRealTimers()
    vi.restoreAllMocks()
  })
  it('草稿按账号和对话隔离，离线预检原样保留输入和附件', async () => {
    expect(draftKey(7, 'abc')).not.toEqual(draftKey(8, 'abc'))
    expect(draftKey(7, 'abc')).not.toEqual(draftKey(7, null, 'abc'))
    expect(draftKey(7, 'abc')).not.toEqual(draftKey(7, 'def'))
    expect(() => draftKey(0, null)).toThrow()
    const request = vi.fn()
    vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false)
    expect(await workspace(request).preflight({ model: 'text', group_id: 8, key_id: 42, revision: 'first' })).toBe(false)
    expect(request).not.toHaveBeenCalled()
  })
  it.each([1, 27])('休眠 %i 天后只轮换一次主站凭证和工作台授权', async days => {
    const request = vi.fn(async () => json(next))
    const site = workspace(request)
    const refresh = vi.spyOn(axios, 'post').mockResolvedValue({ data: {
      code: 0, data: { access_token: 'rotated', refresh_token: 'rotated-refresh', expires_in: 86400 }
    } })
    vi.advanceTimersByTime(days * day)
    await Promise.all(Array.from({ length: 32 }, () => site.ready()))
    expect(refresh).toHaveBeenCalledTimes(1)
    expect(request).toHaveBeenCalledTimes(1)
    expect(request).toHaveBeenCalledWith('/api/v1/web-chat/session', expect.objectContaining({
      headers: expect.objectContaining({ Authorization: 'Bearer rotated', 'X-Chat-Renew': 'ref' }),
      body: '{"key_id":42}'
    }))
    expect(localStorage.getItem('token')).toBe('second')
  })
  it('20 分钟后续签并校验原分组和零倍率，不接受其他价格', async () => {
    const request = vi.fn().mockResolvedValueOnce(json(next))
    const site = workspace(request)
    vi.advanceTimersByTime(1200001)
    const route = { model: 'text', group_id: 8, key_id: 42, revision: 'first', rate_multiplier: 0 }
    for (const rate of [0, 1]) {
      request.mockResolvedValueOnce(json({ revision: 'renewed', choices: [{ ...route, rate_multiplier: rate, models: ['text'] }] }))
      expect(await site.preflight(route)).toBe(rate === 0)
    }
    expect(route.revision).toBe('renewed')
  })
  it('只读预检遇授权丢失只重试一次，拒绝无权分组', async () => {
    const request = vi.fn().mockResolvedValueOnce(new Response(null, { status: 403 }))
      .mockResolvedValueOnce(json(next)).mockResolvedValueOnce(json({ revision: 'renewed', choices: [] }))
    const site = workspace(request)
    const route = { model: 'text', group_id: 8, key_id: 42, revision: 'first', rate_multiplier: 0 }
    expect(await site.preflight(route)).toBe(false)
    expect(request.mock.calls.map(args => args[0])).toEqual([
      '/api/v1/web-chat/options', '/api/v1/web-chat/session', '/api/v1/web-chat/options'
    ])
    expect(route.revision).toBe('first')
  })
  it('跨标签串行续签，只采用同一工作台的续签结果', async () => {
    let tail = Promise.resolve()
    const locks = { request: (_name: string, run: () => Promise<void>) => (tail = tail.then(run)) }
    const original = Object.getOwnPropertyDescriptor(navigator, 'locks')
    Object.defineProperty(navigator, 'locks', { configurable: true, value: locks })
    try {
      const request = vi.fn(async () => json(next))
      const a = workspace(request)
      const b = workspace(request)
      vi.advanceTimersByTime(1200001)
      await Promise.all([a.ready(), b.ready()])
      expect(request).toHaveBeenCalledTimes(1)
      expect(a.current() && b.current()).toBe(true)
      storeWorkspace({ ...next, token: 'other', revision: 'new-login' })
      expect(a.current() || b.current()).toBe(false)
    } finally {
      if (original) Object.defineProperty(navigator, 'locks', original)
      else Reflect.deleteProperty(navigator, 'locks')
    }
  })
  it('存储事件等待另一标签写完授权和令牌才检查身份', async () => {
    const original = Object.getOwnPropertyDescriptor(navigator, 'locks')
    const locks = { request: (_name: string, run: () => unknown) => Promise.resolve().then(run) }
    Object.defineProperty(navigator, 'locks', { configurable: true, value: locks })
    const listen = vi.spyOn(window, 'addEventListener').mockImplementation(() => {})
    vi.spyOn(document, 'addEventListener').mockImplementation(() => {})
    try {
      const site = workspace(vi.fn())
      await site.start()
      const listener = listen.mock.calls.find(([type]) => type === 'storage')![1] as EventListener
      const stored = JSON.parse(localStorage.getItem('chat.workspace')!)
      localStorage.setItem('chat.workspace', JSON.stringify({ ...stored, revision: next.revision, publishing: true }))
      listener(new Event('storage'))
      await Promise.resolve()
      const ready = site.ready()
      await Promise.resolve()
      localStorage.setItem('token', next.token)
      listener(new Event('storage'))
      await Promise.resolve()
      localStorage.setItem('chat.workspace', JSON.stringify({ ...stored, revision: next.revision }))
      await vi.advanceTimersByTimeAsync(10)
      await ready
      expect(site.current()).toBe(true)
    } finally {
      if (original) Object.defineProperty(navigator, 'locks', original)
      else Reflect.deleteProperty(navigator, 'locks')
    }
  })
  it('默认模式不续签也不撤销主站', async () => {
    storeWorkspace({ ...grant, logout_ref: undefined })
    const request = vi.fn()
    const site = workspace(request)
    vi.advanceTimersByTime(day)
    await site.ready()
    expect(await site.logout()).toBe(false)
    expect(request).not.toHaveBeenCalled()
    expect(localStorage.getItem('auth_token')).toBe('access')
  })
  it('换号后丢弃迟到的授权并保留新账号', async () => {
    const site = workspace(async () => {
      localStorage.setItem('auth_user', '{"id":9}')
      storeWorkspace({ ...grant, owner: 9, revision: 'other', token: 'other' })
      return json(next)
    })
    vi.advanceTimersByTime(1200001)
    await expect(site.ready()).rejects.toThrow()
    expect(localStorage.getItem('token')).toBe('other')
  })
  it.each([204, 409])('离线退出保留引用，收到 %i 后清除且不清理后续登录', async status => {
    const request = vi.fn().mockRejectedValueOnce(new Error('offline'))
    await workspace(request).logout()
    expect(localStorage.getItem('auth_token')).toBeNull()
    expect(localStorage.getItem('chat.pendingLogout')).toBe('builtin:ref')
    localStorage.setItem('auth_token', 'new')
    request.mockResolvedValueOnce(new Response(null, { status }))
    expect(await flushWorkspaceLogout(request)).toBe(true)
    expect(localStorage.getItem('chat.pendingLogout')).toBeNull()
    expect(localStorage.getItem('auth_token')).toBe('new')
  })
  it.each(['chat/completions', 'v1/files/'])('写操作 %s 在 503 或超时后不重发', async path => {
    const request = vi.fn().mockResolvedValueOnce(new Response(null, { status: 503 })).mockRejectedValueOnce(new Error('timeout'))
    const site = workspace(request)
    const send = () => site.send('/chat/api/' + path, { method: 'POST' })
    expect((await send()).status).toBe(503)
    expect(request).toHaveBeenCalledTimes(1)
    await expect(send()).rejects.toThrow('timeout')
    expect(request).toHaveBeenCalledTimes(2)
  })
})
