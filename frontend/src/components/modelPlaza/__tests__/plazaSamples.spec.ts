import { describe, expect, it } from 'vitest'
import type { PlazaAPI } from '@/api/modelPlaza'
import { apiPath, buildSample, isPlazaAPI, requestBody, requestUrl, sampleKey, sampleLanguages, siteRoot, type SampleRequest } from '../plazaSamples'

const apis: PlazaAPI[] = ['chat', 'responses', 'messages', 'gemini', 'images', 'image_edits', 'videos', 'seedance', 'embeddings', 'systemone']
const request = (api: PlazaAPI, extra: Partial<SampleRequest> = {}): SampleRequest => ({
  api, root: 'https://api.test', model: 'demo', platform: 'openai', stream: false, prompt: 'Hi', ...extra
})

describe('plaza request samples', () => {
  it('uses the site root whichever way the address is configured', () => {
    for (const configured of ['https://api.test', 'https://api.test/', 'https://api.test/v1', ' https://api.test/v1/ ', 'https://api.test/v1beta']) {
      expect(siteRoot(configured, 'https://page.test')).toBe('https://api.test')
    }
    expect(siteRoot('https://api.test/sub/v1', '')).toBe('https://api.test/sub')
    expect(siteRoot(undefined, 'https://page.test')).toBe('https://page.test')
  })

  it.each(apis)('writes a sample for %s in every language with a placeholder key', api => {
    for (const language of sampleLanguages) {
      const code = buildSample(language, request(api))
      expect(code).toContain('demo')
      expect(code).toContain('https://api.test')
      expect(code).toContain(sampleKey)
      expect(code).not.toMatch(/undefined|\[object|\{model\}/)
    }
    expect(buildSample('curl', request(api))).toContain(requestUrl(request(api)))
    expect(isPlazaAPI(api)).toBe(true)
  })

  it('streams where the API allows it', () => {
    expect(requestBody(request('chat', { stream: true })).stream).toBe(true)
    expect(requestBody(request('embeddings', { stream: true }))).not.toHaveProperty('stream')
    expect(requestBody(request('gemini', { stream: true }))).not.toHaveProperty('stream')
    expect(requestUrl(request('gemini', { stream: true }))).toBe('https://api.test/v1beta/models/demo:streamGenerateContent?alt=sse')
    expect(buildSample('curl', request('chat', { stream: true }))).toMatch(/^curl -N /)
    expect(buildSample('curl', request('images', { stream: true }))).not.toContain('-N')
  })

  it('asks Gemini for pictures and each video platform for its own fields', () => {
    expect(requestBody(request('gemini', { imageOutput: true }))).toMatchObject({ generationConfig: { responseModalities: ['TEXT', 'IMAGE'] } })
    expect(requestBody(request('videos', { platform: 'minimax' }))).toMatchObject({ seconds: '5', size: '1344x768' })
    expect(requestBody(request('videos', { platform: 'qwen' }))).toMatchObject({ seconds: 5, resolution: '720p' })
    expect(requestBody(request('videos', { platform: 'grok' }))).toMatchObject({ duration: 5 })
    expect(requestBody(request('videos'))).toMatchObject({ seconds: 5, size: '1280x720' })
    expect(buildSample('curl', request('videos'))).toContain('/v1/videos/TASK_ID')
  })

  it('pins the Gemini SDKs to the version that the gateway serves', () => {
    expect(buildSample('python', request('gemini'))).toContain('"api_version": "v1beta"')
    expect(buildSample('javascript', request('gemini'))).toContain("apiVersion: 'v1beta'")
  })

  it('escapes names and prompts for the shell and for code', () => {
    const odd = request('chat', { model: `it's-"x"`, prompt: "$(rm) `id` '" })
    const shell = buildSample('curl', odd)
    expect(shell).toContain(`it'\\''s-\\"x\\"`)
    // Everything after -d stays inside single quotes.
    expect(shell.split("-d ")[1].replace(/'\\''/g, '').match(/'/g)).toHaveLength(2)
    expect(buildSample('python', odd)).toContain(`model="it's-\\"x\\""`)
    expect(requestUrl(request('gemini', { model: 'a/b?c' }))).toContain('/a%2Fb%3Fc:generateContent')
  })

  it('names the path of each API', () => {
    expect(apis.map(apiPath).every(path => path.startsWith('/v1'))).toBe(true)
    expect(isPlazaAPI('toString')).toBe(false)
  })
})
