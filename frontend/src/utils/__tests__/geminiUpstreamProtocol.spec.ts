import { describe, expect, it } from 'vitest'
import { applyGeminiUpstreamProtocol, emptyGeminiProtocolURLs, readGeminiUpstreamProtocol } from '../geminiUpstreamProtocol'

describe('Gemini upstream configuration', () => {
  it('keeps legacy accounts native and preserves unrelated credentials', () => {
    expect(readGeminiUpstreamProtocol({}).protocol).toBe('gemini')
    const credentials: Record<string, unknown> = { api_key: 'fixture', model_mapping: { public: 'upstream' }, header_override: { 'x-fixture': 'yes' } }
    applyGeminiUpstreamProtocol(credentials, 'responses', emptyGeminiProtocolURLs(), 'https://relay.example/tenant')
    expect(credentials).toMatchObject({ api_protocol: 'responses', base_url: 'https://relay.example/tenant', api_key: 'fixture', model_mapping: { public: 'upstream' } })
  })
  it('round-trips separate addresses and removes stale native cache flags', () => {
    const credentials: Record<string, unknown> = { base_url: 'https://generativelanguage.googleapis.com', explicit_cache_upstream: true, explicit_cache_upstream_max_ttl_seconds: 3600, tier_id: 'paid' }
    const urls = { ...emptyGeminiProtocolURLs(), responses: ' https://response.example ', anthropic: 'https://message.example' }
    applyGeminiUpstreamProtocol(credentials, 'adaptive', urls, 'https://stale.example')
    expect(credentials).toEqual({ api_protocol: 'adaptive', api_base_urls: { responses: 'https://response.example', anthropic: 'https://message.example' } })
    expect(readGeminiUpstreamProtocol(credentials).urls).toEqual({ ...urls, responses: 'https://response.example' })
    applyGeminiUpstreamProtocol(credentials, 'gemini', urls, '')
    expect(credentials).toEqual({ api_protocol: 'gemini', base_url: 'https://generativelanguage.googleapis.com' })
  })
  it('does not substitute Google or OpenAI defaults for a missing compatible URL', () => {
    const credentials: Record<string, unknown> = {}
    applyGeminiUpstreamProtocol(credentials, 'chat_completions', emptyGeminiProtocolURLs(), '')
    expect(credentials.base_url).toBe('')
  })
})
