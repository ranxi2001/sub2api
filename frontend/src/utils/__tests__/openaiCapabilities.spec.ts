import { describe, expect, it } from 'vitest'
import { normalizeCapabilities, readCapabilities } from '../openaiCapabilities'

describe('OpenAI capabilities', () => {
  it('keeps the usual order and custom interfaces', () => {
    expect(normalizeCapabilities(['custom:b', 'videos', 'embeddings', 'custom:b', 'custom:a', 'unknown', 'custom:', 3])).toEqual(['embeddings', 'videos', 'custom:b', 'custom:a'])
    expect(normalizeCapabilities([])).toEqual(['chat_completions', 'embeddings'])
  })

  it('reads lists and maps of switches', () => {
    expect(readCapabilities(['custom:kling'])).toEqual(['custom:kling'])
    expect(readCapabilities({ embeddings: false, 'custom:kling': true, seedance: true })).toEqual(['seedance', 'custom:kling'])
    expect(readCapabilities(undefined)).toEqual(['chat_completions', 'embeddings'])
  })
})
