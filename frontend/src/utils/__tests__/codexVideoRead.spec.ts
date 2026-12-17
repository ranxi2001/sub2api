import { describe, expect, it } from 'vitest'
import { accountVideoReadMode, isDirectVideoOAuth, writeVideoReadMode } from '../codexVideoRead'

describe('video_read configuration', () => {
  it('honors false and explicit null before older account overrides', () => {
    const old = { codex_video_read_bridge_enabled: true, openai: { codex_video_read_bridge: true } }
    expect(accountVideoReadMode(old)).toBe('enabled')
    expect(accountVideoReadMode({ ...old, codex_video_read_bridge: false })).toBe('disabled')
    expect(accountVideoReadMode({ ...old, codex_video_read_bridge: null })).toBe('inherit')
    expect(accountVideoReadMode({ openai: { codex_video_read_bridge_enabled: false } })).toBe('disabled')
  })

  it('clears only the bridge override without modifying source objects or independent audio settings', () => {
    const nested = { codex_video_read_bridge: true, keep: 42 }
    const extra = { openai: nested, codex_video_read_audio: true, codex_video_read_bridge_enabled: false }
    writeVideoReadMode(extra, 'inherit')
    expect(extra).toEqual({ openai: { keep: 42 }, codex_video_read_audio: true })
    expect(nested.codex_video_read_bridge).toBe(true)
  })

  it('rejects shadow, managed, indirect and non-OAuth accounts during bulk selection', () => {
    const oauth = { platform: 'openai', type: 'oauth' } as const
    expect(isDirectVideoOAuth(oauth)).toBe(true)
    expect(isDirectVideoOAuth({ ...oauth, parent_account_id: 2 })).toBe(false)
    expect(isDirectVideoOAuth({ ...oauth, type: 'apikey' })).toBe(false)
    expect(isDirectVideoOAuth({ ...oauth, platform: 'anthropic' })).toBe(false)
    for (const field of ['openai_connections_managed', 'openai_siwc', 'openai_excel_bps',
      'openai_prism_browser', 'openai_passthrough', 'openai_oauth_passthrough']) {
      expect(isDirectVideoOAuth({ ...oauth, extra: { [field]: true } })).toBe(false)
    }
  })
})
