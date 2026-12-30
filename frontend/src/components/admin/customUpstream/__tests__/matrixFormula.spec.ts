import { describe, expect, it } from 'vitest'
import { buildRows, buildExpression } from '../taskPriceMatrix'

const fields = [
  { key: 'mode', type: 'enum' as const, values: ['basic', 'pro'] },
  { key: 'audio', type: 'boolean' as const },
  { key: 'seconds', type: 'number' as const, unit: 'second' as const },
  { key: 'tokens', type: 'number' as const, unit: 'token' as const },
]
describe('task price matrix formula', () => {
  it('generates each condition and prices tokens per million', () => {
    const rows = buildRows(fields)
    expect(rows).toHaveLength(4)
    const prices = Object.fromEntries(rows.map((row, i) => [row.id, { base: '0.1', rates: { seconds: String(i + 1), tokens: '9.8' } }]))
    const expression = buildExpression(fields, rows, prices)
    expect(expression).toContain('u("mode") == "basic" && u("audio") == false ? tier("row_1", 0.1 + u("seconds") * 1 + u("tokens") * 9.8 / 1000000)')
    expect(expression).toContain('tier("row_4", 0.1 + u("seconds") * 4 + u("tokens") * 9.8 / 1000000)')
  })
  it('refuses incomplete, negative, invalid and oversized matrices', () => {
    const rows = buildRows(fields)
    expect(() => buildExpression(fields, rows, {})).toThrow()
    const prices = Object.fromEntries(rows.map(row => [row.id, { base: '-1', rates: { seconds: '1', tokens: '0' } }]))
    expect(() => buildExpression(fields, rows, prices)).toThrow()
    expect(() => buildRows([{ key: 'mode', type: 'enum', values: Array.from({ length: 65 }, (_, i) => String(i)) }])).toThrow()
    expect(() => buildRows([{ key: 'mode', type: 'enum', values: [] }])).toThrow()
  })
  it('keeps condition identity independent of field order', () => {
    expect(buildRows(fields).map(row => row.id).sort()).toEqual(buildRows([fields[1], fields[0], ...fields.slice(2)]).map(row => row.id).sort())
  })
})
