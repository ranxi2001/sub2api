import { describe, expect, it } from 'vitest'
import { maskKey, parseKeyLines } from '../providerKeyLines'

const A = 'sk-aaaaaaaaaaaaaaaa1111', B = 'sk-bbbbbbbbbbbbbbbb2222'

describe('pasted account lines', () => {
  it.each([
    [`主力号, ${A}, 200`, '主力号', 200],
    [`主力号，${A}，200`, '主力号', 200],
    [`主力号\t${A}\t200`, '主力号', 200],
    [`主力号 ${A} 200`, '主力号', 200],
    [`Team A, ${A}`, 'Team A', null],
    [A, '', null]
  ])('reads %j', (text, name, concurrency) => {
    expect(parseKeyLines(text)).toEqual([{ line: 1, name, key: A, concurrency }])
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
      [1, undefined, undefined], [3, 'noKey', undefined], [4, 'badConcurrency', undefined],
      [5, 'duplicate', 4], [6, 'duplicate', 1], [7, 'duplicate', 4]
    ])
  })
  it('never shows a whole key', () => {
    expect(maskKey(A)).toBe('sk-aaa…1111')
    expect(maskKey('sk-short')).not.toContain('short')
  })
})
