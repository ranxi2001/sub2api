export const GEMINI_UPSTREAM_PROTOCOLS = ['gemini', 'chat_completions', 'responses', 'anthropic'] as const
export type GeminiUpstreamProtocol = typeof GEMINI_UPSTREAM_PROTOCOLS[number] | 'adaptive'
export type GeminiProtocolURLs = Record<typeof GEMINI_UPSTREAM_PROTOCOLS[number], string>

export function emptyGeminiProtocolURLs(): GeminiProtocolURLs {
  return { gemini: '', chat_completions: '', responses: '', anthropic: '' }
}

export function readGeminiUpstreamProtocol(credentials: Record<string, unknown>) {
  const raw = credentials.api_protocol
  const protocol: GeminiUpstreamProtocol = raw === 'adaptive' || GEMINI_UPSTREAM_PROTOCOLS.includes(raw as typeof GEMINI_UPSTREAM_PROTOCOLS[number])
    ? raw as GeminiUpstreamProtocol : 'gemini'
  const urls = emptyGeminiProtocolURLs()
  const stored = credentials.api_base_urls as Record<string, unknown> | undefined
  for (const key of GEMINI_UPSTREAM_PROTOCOLS) {
    if (typeof stored?.[key] === 'string') urls[key] = (stored[key] as string).trim()
  }
  return { protocol, urls }
}

export function applyGeminiUpstreamProtocol(credentials: Record<string, unknown>, protocol: GeminiUpstreamProtocol, urls: GeminiProtocolURLs, baseURL: string) {
  credentials.api_protocol = protocol
  if (protocol === 'adaptive') {
    credentials.api_base_urls = Object.fromEntries(GEMINI_UPSTREAM_PROTOCOLS
      .filter(key => urls[key].trim()).map(key => [key, urls[key].trim()]))
    // No stale default URL may silently enable a protocol that was left blank.
    delete credentials.base_url
  } else {
    delete credentials.api_base_urls
    credentials.base_url = baseURL.trim() || (protocol === 'gemini' ? 'https://generativelanguage.googleapis.com' : '')
  }
  if (protocol !== 'gemini') {
    delete credentials.explicit_cache_upstream
    delete credentials.explicit_cache_upstream_max_ttl_seconds
    delete credentials.tier_id
  }
}
