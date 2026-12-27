import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  DOWNLOAD_VARIANTS,
  detectClientArchAsync,
  detectClientOs,
  fetchLatestGithubRelease,
  orderVariants,
  resolvePreferredVariant
} from '../connectHubDownloads'

afterEach(() => vi.unstubAllGlobals())

describe('Connection hub downloads', () => {
  it.each([
    ['codex', 'win', 'arm', 'winarm'],
    ['codex', 'mac', 'x64', 'mac'],
    ['magpie', 'linux', 'arm', 'linuxarm'],
    ['magpie', 'mac', 'arm', 'macarm'],
    ['ccswitch', 'win', 'x64', 'win'],
    ['ccswitch', 'mac', 'arm', 'mac']
  ] as const)('puts %s for %s/%s first', (target, os, arch, id) => {
    const preferred = resolvePreferredVariant(target, os, arch)
    expect(preferred?.id).toBe(id)
    expect(orderVariants(target, preferred?.id, os)[0].id).toBe(id)
  })

  it('does not label guessed packages as local on mobile or unknown architectures', () => {
    vi.stubGlobal('navigator', { userAgent: 'Mozilla Android Linux Mobile' })
    expect(detectClientOs()).toBe('mobile')
    expect(resolvePreferredVariant('codex', 'mobile', 'arm')).toBeUndefined()
    expect(resolvePreferredVariant('codex', 'mac', '')).toBeUndefined()
  })

  it('uses architecture hints when available', async () => {
    vi.stubGlobal('navigator', { userAgentData: { getHighEntropyValues: async () => ({ architecture: 'arm' }) } })
    expect(await detectClientArchAsync()).toBe('arm')
  })

  it.each([['', 'portable'], ['-arm64', 'portablearm']])('matches only the right portable archive %s', (arch, id) => {
    const name = 'CC-Switch-v4.0.63-Windows' + arch + '-Portable.zip'
    expect(DOWNLOAD_VARIANTS.ccswitch.filter(v => v.patterns.some(p => p.test(name))).map(v => v.id)).toEqual([id])
  })

  it('requests public metadata without credentials and binds URLs to the repository, tag and filename', async () => {
    const base = 'https://github.com/Wangnov/codex-app-mirror/releases/'
    const name = 'Codex-mac-arm64.dmg'
    const good = { name, size: 1024, browser_download_url: base + 'download/v1/' + name }
    const fetch = vi.fn().mockResolvedValue({ ok: true, json: async () => ({
      tag_name: 'v1', published_at: '2026-12-24', html_url: base + 'tag/v1',
      assets: [good, { ...good, browser_download_url: 'https://example.invalid/' + name },
        { ...good, browser_download_url: base + 'download/v1/other.exe' }]
    }) })
    vi.stubGlobal('fetch', fetch)
    expect((await fetchLatestGithubRelease('codex')).data?.assets).toEqual([good])
    expect(fetch).toHaveBeenCalledWith('https://api.github.com/repos/Wangnov/codex-app-mirror/releases/latest',
      expect.objectContaining({ credentials: 'omit', referrerPolicy: 'no-referrer', redirect: 'error' }))
  })

  it('does not retry the fallback repository after unmount', async () => {
    const controller = new AbortController()
    const fetch = vi.fn().mockImplementation(async () => {
      controller.abort()
      return { ok: false, status: 403 }
    })
    vi.stubGlobal('fetch', fetch)
    await fetchLatestGithubRelease('magpie', controller.signal)
    expect(fetch).toHaveBeenCalledTimes(1)
  })
})
