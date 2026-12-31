import { beforeEach, afterEach, it, expect, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '../auth'

const refresh = vi.hoisted(() => vi.fn())
vi.mock('@/api', () => ({
  authAPI: { refreshToken: refresh, getCurrentUser: async () => ({ data: { id: 7 } }), logout: async () => {} }
}))

beforeEach(() => {
  vi.useFakeTimers()
  setActivePinia(createPinia())
  localStorage.clear()
  localStorage.setItem('auth_user', '{"id":7}')
  localStorage.setItem('auth_token', 'old')
  localStorage.setItem('refresh_token', 'refresh')
  localStorage.setItem('token_expires_at', String(Date.now() + 180000))
  refresh.mockReset().mockImplementation(async () => {
    localStorage.setItem('auth_token', 'renewed')
    localStorage.setItem('refresh_token', 'rotated')
    localStorage.setItem('token_expires_at', String(Date.now() + 3600000))
    return { access_token: 'renewed', refresh_token: 'rotated', expires_in: 3600 }
  })
})
afterEach(() => {
  useAuthStore().$dispose()
  vi.restoreAllMocks()
  vi.useRealTimers()
  localStorage.clear()
})

it.each(['online', 'pageshow', 'visibilitychange'])('在 %s 唤醒时合并临期续期', async name => {
  const store = useAuthStore()
  store.checkAuth()
  const target = name === 'visibilitychange' ? document : window
  target.dispatchEvent(new Event(name))
  expect(refresh).not.toHaveBeenCalled()
  vi.setSystemTime(Date.now() + 120000)
  target.dispatchEvent(new Event(name))
  window.dispatchEvent(new Event('online'))
  await vi.advanceTimersByTimeAsync(0)
  expect(refresh).toHaveBeenCalledTimes(1)
  expect(store.token).toBe('renewed')
})

it('隐藏时不主动唤醒，其他账号的登录也不能被旧页面刷新', () => {
  useAuthStore().checkAuth()
  vi.setSystemTime(Date.now() + 210000)
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
  document.dispatchEvent(new Event('visibilitychange'))
  localStorage.setItem('auth_user', '{"id":8}')
  window.dispatchEvent(new Event('pageshow'))
  expect(refresh).not.toHaveBeenCalled()
})

it('退出清理工作台并取消唤醒', async () => {
  const store = useAuthStore()
  store.checkAuth()
  localStorage.setItem('token', 'workspace')
  await store.logout()
  vi.setSystemTime(Date.now() + 210000)
  window.dispatchEvent(new Event('online'))
  expect(refresh).not.toHaveBeenCalled()
  expect(localStorage.getItem('token')).toBeNull()
})
