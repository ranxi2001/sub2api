import { describe, expect, it } from 'vitest'
import type { Group, GroupPlatform } from '@/types'
import { buildMagpieImportLink } from '../magpieImport'

const endpointNames = ['chat', 'responses', 'anthropic', 'gemini']
const dashboardOrigin = 'https://dashboard.example'

function keyFor(platform: GroupPlatform, allowMessages = false) {
  return {
    id: 21,
    name: '开发密钥',
    key: 'sk-test-a+b&c=d%#',
    group_id: 9,
    group_ids: [9],
    group: { id: 9, platform, allow_messages_dispatch: allowMessages } as Group
  }
}

function parse(input: Parameters<typeof buildMagpieImportLink>[0]) {
  const result = buildMagpieImportLink(input)
  if (!('url' in result)) throw new Error(`No import link: ${result.error}`)
  const url = new URL(result.url)
  expect(url.protocol).toBe('magpie:')
  expect(url.host).toBe('import')
  return url.searchParams
}

const root = 'https://api.example/relay'
const openai = { chat: `${root}/v1`, responses: `${root}/v1` }
const compatible = { ...openai, anthropic: root }
const cases: Array<[GroupPlatform, boolean, Record<string, string>]> = [
  ['anthropic', false, { anthropic: root }],
  ['openai', false, openai],
  ['openai', true, compatible],
  ['gemini', false, { gemini: `${root}/v1beta` }],
  ['antigravity', false, { anthropic: `${root}/antigravity`, gemini: `${root}/antigravity/v1beta` }],
  ['grok', false, compatible],
  ['deepseek', false, compatible],
  ['opencode_go', false, compatible],
  ['command_code', false, compatible]
]

describe('Magpie import link', () => {
  it.each(cases)('sets endpoints for %s (Messages dispatch: %s)', (platform, allowMessages, expected) => {
    const row = keyFor(platform, allowMessages)
    const query = parse({ dashboardOrigin, baseUrl: `${root}/v1/`, siteName: '中转站', row })
    expect(Object.fromEntries([...query].filter(([k]) => endpointNames.includes(k)))).toEqual(expected)
    expect(query.get('name')).toBe(platform === 'openai' ? '中转站' : '开发密钥 · 中转站')
    expect(query.get('catalog')).toBe(platform === 'openai' ? 'openai' : null)
    expect(query.has('models')).toBe(false)
    expect(query.get('key')).toBe(row.key)
    expect(query.get('id')).toMatch(/^sub2api-[a-f0-9]{16}-21$/)
  })

  function multi(primary: GroupPlatform, ...others: GroupPlatform[]) {
    const groups = others.map((platform, i) => ({ ...keyFor(platform).group, id: 10 + i }))
    const row = { ...keyFor(primary), group_ids: [9, ...groups.map(g => g.id)] }
    return { dashboardOrigin, baseUrl: root, siteName: '中转站', row, groups }
  }

  it('uses the OpenAI catalog only for all-OpenAI groups', () => {
    const input = multi('openai', 'openai')
    input.groups[0].allow_messages_dispatch = true
    const query = parse(input)
    expect(query.get('catalog')).toBe('openai')
    expect(query.get('name')).toBe('中转站')
    expect(query.getAll('chat')).toEqual([openai.chat])
    expect(query.get('anthropic')).toBe(root)
  })

  it('keeps Messages from other groups when OpenAI dispatch is off', () => {
    const query = parse(multi('openai', 'anthropic', 'deepseek'))
    expect(query.has('catalog')).toBe(false)
    expect(query.get('name')).toBe('开发密钥 · 中转站')
    expect(Object.fromEntries([...query].filter(([k]) => endpointNames.includes(k)))).toEqual(compatible)
  })

  it('uses shared endpoints for mixed Antigravity groups', () => {
    const query = parse(multi('antigravity', 'openai', 'gemini', 'anthropic'))
    expect(Object.fromEntries([...query].filter(([k]) => endpointNames.includes(k)))).toEqual({
      ...compatible, gemini: `${root}/v1beta`
    })
    expect(query.has('catalog')).toBe(false)
  })

  it('keeps the dedicated route for multiple Antigravity groups', () => {
    const query = parse(multi('antigravity', 'antigravity'))
    expect(query.getAll('anthropic')).toEqual([`${root}/antigravity`])
    expect(query.getAll('gemini')).toEqual([`${root}/antigravity/v1beta`])
  })

  it('rejects a dedicated route with ordinary groups', () => {
    const input = multi('openai', 'antigravity')
    expect(buildMagpieImportLink({ ...input, baseUrl: `${root}/antigravity/v1beta` }))
      .toEqual({ error: 'incompatibleGroups' })
  })

  it('rejects unsupported secondary groups and malformed bindings even with metadata', () => {
    const input = multi('openai', 'gemini')
    const restricted = multi('openai', 'anthropic')
    restricted.groups[0].claude_code_only = true
    for (const invalid of [restricted, multi('openai', 'composite'), multi('openai', 'typesafe'),
      { ...input, row: { ...input.row, group_id: 10 } }, multi('openai', ...Array(20).fill('openai'))]) {
      expect(buildMagpieImportLink(invalid)).toEqual({ error: 'unsupportedGroup' })
    }
    for (const id of [0, -1, 1.5, Number.MAX_SAFE_INTEGER + 1, 9]) {
      input.groups[0].id = id
      input.row.group_ids = [9, id]
      expect(buildMagpieImportLink(input)).toEqual({ error: 'unsupportedGroup' })
    }
    input.row.group_ids = [10, 9]
    expect(buildMagpieImportLink(input)).toEqual({ error: 'unsupportedGroup' })
  })

  it('normalizes a dedicated Antigravity URL without adding its path twice', () => {
    const query = parse({ dashboardOrigin, baseUrl: `${root}/antigravity/v1beta/`, row: keyFor('antigravity') })
    expect(query.get('anthropic')).toBe(`${root}/antigravity`)
    expect(query.get('gemini')).toBe(`${root}/antigravity/v1beta`)
  })

  it('keeps provider IDs distinct by instance and row and stable across rename or rotation', () => {
    const row = keyFor('openai')
    const input = { dashboardOrigin, baseUrl: root, row }
    const id = parse(input).get('id')
    expect(parse({ ...input, row: { ...row, name: '新名字', key: 'sk-rotated' } }).get('id')).toBe(id)
    expect(parse({ ...input, row: { ...row, id: 22 } }).get('id')).not.toBe(id)
    expect(parse({ ...input, baseUrl: 'https://api.example/other' }).get('id')).not.toBe(id)
    expect(parse({ ...input, dashboardOrigin: 'https://other.example' }).get('id')).not.toBe(id)
  })

  it('uses the dashboard origin when there is no configured API address', () => {
    const query = parse({ dashboardOrigin, baseUrl: ' ', row: keyFor('openai') })
    expect(query.get('responses')).toBe(`${dashboardOrigin}/v1`)
  })

  it.each(['http://localhost:8484', 'http://127.0.0.1', 'http://192.168.1.50', 'http://relay.local', 'http://[::1]:8484', 'http://[fd12:3456::1]'])('allows local HTTP at %s', baseUrl => {
    const query = parse({ dashboardOrigin, baseUrl, row: keyFor('anthropic') })
    expect(query.get('anthropic')).toBe(baseUrl)
  })

  it.each([
    'http://api.example', 'http://10.example', 'http://172.32.0.1', 'http://[fe80::1]',
    'https://user:pass@api.example', 'https://a\tpi.example', `${root}?q=a`, `${root}?`, `${root}#section`,
    '//api.example', 'https:///api.example', 'javascript:void(0)'
  ])('rejects an invalid base at %s', baseUrl => {
    expect(buildMagpieImportLink({ dashboardOrigin, baseUrl, row: keyFor('openai') })).toEqual({ error: 'invalidBase' })
  })

  it.each([
    keyFor('typesafe'), keyFor('composite'), keyFor('unknown'),
    { ...keyFor('openai'), group_id: null, group: undefined },
    { ...keyFor('openai'), group_ids: [9, 10] },
    { ...keyFor('anthropic'), group: { ...keyFor('anthropic').group, claude_code_only: true } }
  ])('does not guess endpoints for an unsupported group', row => {
    expect(buildMagpieImportLink({ dashboardOrigin, row })).toEqual({ error: 'unsupportedGroup' })
  })

  it.each(['', ' \t', 'sk-test\nother', '密'.repeat(1400)])('rejects an empty, malformed or oversized key', key => {
    expect(buildMagpieImportLink({ dashboardOrigin, row: { ...keyFor('openai'), key } })).toEqual({ error: 'invalidKey' })
  })
})
