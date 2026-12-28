import { describe, expect, it } from 'vitest'
import { maskKey, parseKeyFile, parseKeyLines } from '../providerKeyLines'

const A = 'sk-aaaaaaaaaaaaaaaa1111', B = 'sk-bbbbbbbbbbbbbbbb2222'

describe('pasted account lines', () => {
  it.each([
    [`主力号, ${A}, 200`, '主力号'],
    [`主力号，${A}，200`, '主力号'],
    [`主力号\t${A}\t200`, '主力号'],
    [`主力号 ${A} 200`, '主力号'],
    [`Team A, ${A}`, 'Team A'],
    [A, '']
  ])('reads %j', (text, name) => {
    expect(parseKeyLines(text)).toEqual([{ line: 1, name, key: A, platform: '', group: '' }])
  })
  it('accepts keys without the sk- prefix', () => {
    expect(parseKeyLines('x, AIzaSyFixtureFixtureFixture')[0]).toMatchObject({ name: 'x', key: 'AIzaSyFixtureFixtureFixture' })
  })
  it('prefers the sk- part when the name is also long', () => {
    expect(parseKeyLines(`a-very-long-account-name, ${A}`)[0]).toMatchObject({ name: 'a-very-long-account-name', key: A })
  })
  it('points at the line to fix and keeps original line numbers', () => {
    const rows = parseKeyLines(`${A}\n\nno key here\nx, ${B}, 0\nx, ${B}, 1.5\ny, ${A}\nz, ${B}, 3, 4`)
    expect(rows.map(r => [r.line, r.error, r.duplicateOf])).toEqual([
      [1, undefined, undefined], [3, 'noKey', undefined], [4, undefined, undefined],
      [5, 'duplicate', 4], [6, 'duplicate', 1], [7, 'duplicate', 4]
    ])
  })
  it('uses headers and preserves quoted cells', () => {
    expect(parseKeyLines(`\uFEFF平台,分组,名称,Key\nopenai,pro,"Team, A",${A}`)).toEqual([
      { line: 2, name: 'Team, A', key: A, platform: 'openai', group: 'pro' }
    ])
  })
  it('accepts the same key on explicitly different platforms', () => {
    const rows = parseKeyLines(`name,key,platform\nMain,${A},openai\nClaude,${A},anthropic\nAgain,${A},openai`)
    expect(rows.map(row => row.error)).toEqual([undefined, undefined, 'duplicate'])
  })
  it('reads strings and objects from a JSON file', () => {
    expect(parseKeyFile(JSON.stringify([A, { name: 'Backup', api_key: B, platform: 'anthropic', group: 'pro' }]), 'keys.json'))
      .toEqual([{ line: 1, name: '', key: A, platform: '', group: '' }, { line: 2, name: 'Backup', key: B, platform: 'anthropic', group: 'pro' }])
  })
  it('never shows a whole key', () => {
    expect(maskKey(A)).toBe('sk-aaa…1111')
    expect(maskKey('sk-short')).not.toContain('short')
  })
})
