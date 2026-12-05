import { describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { useDashboardRequest } from '../useDashboardRequest'

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

describe('dashboard section lifecycle', () => {
  it('cancels previous filters and rejects late responses even if transport ignores abort', async () => {
    const a = deferred<string>(), b = deferred<string>()
    const fetch = vi.fn().mockReturnValueOnce(a.promise).mockReturnValueOnce(b.promise)
    const scope = effectScope(), section = scope.run(() => useDashboardRequest(fetch))!
    const old = section.load(), current = section.load(true)
    expect(fetch.mock.calls[0][0].aborted).toBe(true)
    a.resolve('old'); await old
    expect(section.data.value).toBeNull(); expect(section.loading.value).toBe(true)
    b.resolve('new'); await current
    expect(section.data.value).toBe('new'); scope.stop()
  })

  it('retains valid data on refresh failure, clears it on filter change, and retries', async () => {
    const fetch = vi.fn().mockResolvedValueOnce('valid').mockRejectedValueOnce(new Error('offline')).mockRejectedValueOnce(new Error('offline')).mockResolvedValue('recovered')
    const scope = effectScope(), section = scope.run(() => useDashboardRequest(fetch))!
    await section.load(); await section.load()
    expect(section.data.value).toBe('valid'); expect(section.error.value).toBe(true)
    await section.load(true)
    expect(section.data.value).toBeNull(); expect(section.error.value).toBe(true)
    await section.load()
    expect(section.data.value).toBe('recovered'); expect(section.error.value).toBe(false); scope.stop()
  })

  it('aborts and suppresses all writes after unmount', async () => {
    const pending = deferred<string>(), fetch = vi.fn().mockReturnValue(pending.promise)
    const scope = effectScope(), section = scope.run(() => useDashboardRequest(fetch))!
    const task = section.load(); scope.stop()
    expect(fetch.mock.calls[0][0].aborted).toBe(true)
    pending.resolve('secret'); await task; await section.load()
    expect(section.data.value).toBeNull(); expect(fetch).toHaveBeenCalledTimes(1)
  })
})
