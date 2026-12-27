import { describe, expect, it } from 'vitest'
import {
  API_FORMATS,
  UPSTREAM_ROUTE_TEMPLATES,
  buildUpstreamRoutes,
  emptyUpstreamRoute,
  findUpstreamRouteProblem,
  readUpstreamRoutes,
  resolveUpstreamRoute,
  shadowedFormats,
  supportsUpstreamRoutes
} from '../upstreamRoutes'

describe('upstream routes', () => {
  it('reads and writes the stored form without empty fields', () => {
    const stored = [
      { from: ['anthropic', 'gemini'], models: ['gpt-*', 'o3'], to: 'responses', url: '/custom', auth: 'api-key' },
      { to: 'same' }
    ]
    const rows = readUpstreamRoutes({ upstream_routes: stored })
    expect(rows[0].models).toBe('gpt-*, o3')
    expect(buildUpstreamRoutes(rows)).toEqual(stored)
    expect(readUpstreamRoutes(undefined)).toEqual([])
    expect(readUpstreamRoutes({ upstream_routes: 'broken' })).toEqual([])
  })

  it('accepts every separator between models and drops repeats', () => {
    expect(buildUpstreamRoutes([emptyUpstreamRoute({ models: ' a，b, a\nc ; ', url: '  ' })])).toEqual([{ models: ['a', 'b', 'c'], to: 'chat_completions' }])
  })

  it('reports conversions and addresses the server rejects', () => {
    expect(findUpstreamRouteProblem([emptyUpstreamRoute(), emptyUpstreamRoute({ from: ['anthropic'], to: 'openai_images' })])).toEqual({ index: 1, problem: 'conversion' })
    expect(findUpstreamRouteProblem([emptyUpstreamRoute({ from: ['gemini'], to: 'openai_images' })])).toBeNull()
    for (const url of ['v1/messages', '//host/path', 'ftp://host/a', 'https://user@host/a', 'https://{model}.host/a']) {
      expect(findUpstreamRouteProblem([emptyUpstreamRoute({ url })]), url).toEqual({ index: 0, problem: 'address' })
    }
    for (const url of ['/v1/chat', 'https://host/a?x={model}', 'http://10.0.0.1:8080/v1/messages', 'https://host']) {
      expect(findUpstreamRouteProblem([emptyUpstreamRoute({ url })]), url).toBeNull()
    }
  })

  it('shows the first general rule that can serve a format', () => {
    const rows = [
      emptyUpstreamRoute({ models: 'gpt-*', to: 'responses' }),
      emptyUpstreamRoute({ from: ['anthropic'], to: 'same' }),
      emptyUpstreamRoute({ to: 'chat_completions' })
    ]
    expect(API_FORMATS.map(format => resolveUpstreamRoute(rows, format)?.to)).toEqual(['chat_completions', 'chat_completions', 'anthropic', 'chat_completions', undefined])
    expect(resolveUpstreamRoute(rows, 'anthropic')).toEqual({ index: 1, to: 'anthropic' })
  })

  it('counts rules limited to a model once the model is known', () => {
    const rows = [emptyUpstreamRoute({ models: 'gpt-5.*, *image*', to: 'gemini' }), emptyUpstreamRoute({ to: 'chat_completions' })]
    expect(resolveUpstreamRoute(rows, 'responses', ' GPT-5.4 ')).toEqual({ index: 0, to: 'gemini' })
    expect(resolveUpstreamRoute(rows, 'responses', 'gpt-5x4')).toEqual({ index: 1, to: 'chat_completions' })
    expect(resolveUpstreamRoute(rows, 'openai_images', 'gemini-3-pro-image')).toEqual({ index: 0, to: 'gemini' })
    expect(resolveUpstreamRoute(rows, 'openai_images', 'gpt-4')).toBeNull()
    const images = [emptyUpstreamRoute({ from: ['gemini', 'openai_images'], models: '*image*', to: 'openai_images' })]
    expect(resolveUpstreamRoute(images, 'gemini', 'gemini-3-pro-image')).toEqual({ index: 0, to: 'openai_images' })
  })

  it('finds rules that an earlier general rule makes useless', () => {
    const general = emptyUpstreamRoute({ from: ['responses', 'gemini'], to: 'chat_completions' })
    const at = (row: Parameters<typeof emptyUpstreamRoute>[0]) => shadowedFormats([general, emptyUpstreamRoute(row)], 1)
    expect(at({ from: ['responses', 'anthropic'], models: 'gpt-*', to: 'same' })).toEqual(['responses'])
    expect(at({ to: 'chat_completions' }), 'a last resort for the remaining formats').toEqual([])
    expect(at({ from: ['gemini', 'openai_images'], models: '*image*, *banana*', to: 'gemini' }), 'pictures skip text conversions').toEqual([])
    expect(shadowedFormats([emptyUpstreamRoute({ models: 'gpt-*' }), general], 1)).toEqual([])
    expect(shadowedFormats([emptyUpstreamRoute({ to: 'same' }), emptyUpstreamRoute({ to: 'gemini' })], 1)).toEqual([...API_FORMATS])
    for (const build of Object.values(UPSTREAM_ROUTE_TEMPLATES)) {
      const rows = build()
      expect(rows.flatMap((_, index) => shadowedFormats(rows, index))).toEqual([])
    }
  })

  it('ships templates the server accepts', () => {
    for (const [name, build] of Object.entries(UPSTREAM_ROUTE_TEMPLATES)) {
      expect(findUpstreamRouteProblem(build()), name).toBeNull()
      expect(build()[0], 'rows are never shared').not.toBe(build()[0])
    }
  })

  it('applies to API key accounts of three platforms', () => {
    expect(supportsUpstreamRoutes('openai', 'apikey')).toBe(true)
    expect(supportsUpstreamRoutes('openai', 'oauth')).toBe(false)
    expect(supportsUpstreamRoutes('grok', 'apikey')).toBe(false)
  })
})
