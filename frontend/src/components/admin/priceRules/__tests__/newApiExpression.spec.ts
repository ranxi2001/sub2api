import { describe, expect, it } from 'vitest'
import { convertNewApiExpression as convert } from '../newApiExpression'
import { escapedPeakFormula, peakDraft, peakFormula } from './newApiExpressionFixtures'

describe('New API v1 draft conversion', () => {
  it('uses inclusive usage for unpriced modalities and the correct ledger units', () => {
    const text = convert('v1: tier("default", p * 2.5 + c * 10)')
    expect(text).toContain('label("default"')
    expect(text).toContain('out * 10')
    for (const key of ['p', 'img', 'ai', 'cr', 'ic', 'ac', 'cc', 'cc5m', 'cc30m', 'cc1h', 'cc12h']) {
      expect(text.split(/\W+/).filter(t => t === key)).toHaveLength(1)
    }
    expect(text).toContain('cc1h * 1.6')
    expect(text).toContain('cc12h * 2')
    expect(text).toContain('/ 1000000')
  })

  it('selects token partitions once across tiers, including explicit zero rates', () => {
    const text = convert('len <= 200000 ? tier("cr", p * 3 + c * 15) : tier("long", cr * 0 + cc * 5 + cc1h * 6 + cc12h * 9)')
    expect(text).toContain('choose(ctx <= 200000,')
    expect(text).toContain('label("cr", ((p + img + ai) * 3 + out * 15) / 1000000)')
    expect(text).toContain('(cr + ic + ac) * 0 + (cc + cc5m + cc30m) * 5 + cc1h * 6 + cc12h * 9')
    expect(convert('tier("cr", p * 3)')).toContain(' + cr + ')
  })

  it('maps all separated modalities to disjoint Sub2API counters', () => {
    const text = convert('tier("多模态", p + img + img_cr + ai + cr + cc + c + img_o + ao)')
    expect(text).toContain('p + img + ic + ai + (cr + ac)')
    expect(text).toContain(' + c + io + ao')
    expect(text).toContain('cc5m + cc30m + cc1h * 1.6 + cc12h * 2')
  })

  it('keeps fixed amounts and never applies a second million factor', () => {
    const text = convert('len <= 1 ? tier("free", fixed(0)) : len > 9 ? tier("paid", fixed(0.01)) : tier("normal", c * 9)')
    expect(text).toContain('label("free", 0 * requests)')
    expect(text).toContain('label("paid", 0.01 * requests)')
    expect(text.split('1000000')).toHaveLength(2)
    expect(text.match(/choose\(/g)).toHaveLength(2)
  })

  it('respects the configured time zone and operator precedence', () => {
    const text = convert('hour("Asia/Shanghai") < 9 && len > 10 ? tier("night", max(0, (p + c) * 1.2)) : tier("x", fixed(0))', 'Asia/Shanghai')
    expect(text).toContain('hour < 9 && ctx > 10')
    expect(text).toContain('max(0, ((')
    expect(() => convert('hour("UTC") < 9 ? tier("x", p) : tier("y", c)', 'Asia/Shanghai')).toThrow('timezone')
  })

  it.each([peakFormula, escapedPeakFormula])('converts pasted UTC peak and off-peak rates (%#)', source => {
    expect(convert(source, 'UTC')).toBe(peakDraft)
    expect(() => convert(source, 'Asia/Shanghai')).toThrow('timezone')
    expect(() => convert(source.replace('hour("UTC")', 'hour("Asia/Shanghai")'), 'UTC')).toThrow('timezone')
  })

  it('normalizes escaped multiplication tokens and preserves escapes inside tier labels', () => {
    expect(convert(String.raw`tier("label \\*", c \* 2)`)).toBe(String.raw`label("label \\*", (out * 2) / 1000000)`)
    expect(() => convert(String.raw`tier("invalid \*", c * 2)`)).toThrow()
    expect(() => convert(String.raw`tier("other operator", p \+ c)`)).toThrow()
    expect(() => convert(String.raw`tier("double escape", p \\* c)`)).toThrow()
  })

  it.each([
    '', 'v2: tier("n", p)', 'tier("n", u("seconds"))', 'tier("n", p) ||| rule("a",1)',
    'tier("n", p) * image_count', 'tier("n", 1/0)', 'tier("n", 1/c)', 'tier("", p)',
    'tier("n", fixed(-1))', 'tier("n", fixed(1 + 2))', 'tier("n", fixed(1) + p)',
    'tier("n", p > 1)', 'p ? tier("n", 1) : tier("f", 0)', 'tier("n", 1e999)',
    'tier("n", p + unknown)', 'tier("n", base)', 'tier("n", param("x"))',
    'tier("n", 0.01); fetch()', 'tier("n", p) /* ... */', 'tier("n", p',
    'tier("n", ' + '('.repeat(70) + 'p' + ')'.repeat(70) + ')',
    'tier("n", ' + 'p + '.repeat(140) + 'c)', ' '.repeat(9000) + 'tier("n", 1)'
  ])('refuses unsupported input without returning a partial quote (%#)', source => {
    expect(() => convert(source)).toThrow()
  })
})
