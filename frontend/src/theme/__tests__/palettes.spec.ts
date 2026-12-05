import { describe, expect, it } from 'vitest'
import { CHROMATIC_PALETTE_NAMES, NEUTRAL_PALETTE_NAMES, PALETTES, PALETTE_SHADES, oklchToRgb, paletteHex, paletteRgbChannels } from '../palettes'

describe('site theme palettes', () => {
  it('has every allowlisted palette with 11 shades that get darker', () => {
    const names = [...CHROMATIC_PALETTE_NAMES, ...NEUTRAL_PALETTE_NAMES]
    expect(Object.keys(PALETTES).sort()).toEqual([...names].sort())
    for (const name of names) {
      const scale = PALETTES[name]
      expect(scale).toHaveLength(PALETTE_SHADES.length)
      const lightness = scale.map((color) => Number(/^oklch\(([\d.]+)%/.exec(color)?.[1]))
      lightness.slice(1).forEach((value, i) => expect(value, `${name}-${PALETTE_SHADES[i + 1]}`).toBeLessThan(lightness[i]))
      for (const color of scale) {
        expect(oklchToRgb(color).every((channel) => Number.isInteger(channel) && channel >= 0 && channel <= 255)).toBe(true)
      }
    }
  })

  it('converts to the sRGB values the legacy tokens use', () => {
    expect(paletteHex('neutral', 900)).toBe('#171717')
    expect(paletteHex('neutral', 200)).toBe('#e5e5e5')
    expect(paletteRgbChannels('neutral', 500)).toBe('115 115 115')
    expect(paletteHex('sakura', 400)).toBe('#f2b6c6')
    expect(oklchToRgb('oklch(100% 0 none)')).toEqual([255, 255, 255])
    expect(oklchToRgb('oklch(0% 0 none)')).toEqual([0, 0, 0])
  })

  it('refuses anything that is not a palette oklch() value', () => {
    expect(() => oklchToRgb('red')).toThrow()
    expect(() => oklchToRgb('oklch(50% 0.1 20) ; color: red')).toThrow()
  })
})

// Text/action contrast is a product invariant, independent of the CSS generator.
describe('preset contrast', () => {
  function luminance(hex: string) {
    const channels = hex.slice(1).match(/.{2}/g)!.map(value => {
      const channel = parseInt(value, 16) / 255
      return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4
    })
    return channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722
  }
  function contrast(a: string, b: string) {
    const values = [luminance(a), luminance(b)].sort((a, b) => b - a)
    return (values[0] + 0.05) / (values[1] + 0.05)
  }
  it.each(['orange', 'teal', 'blue', 'violet', 'neutral'] as const)('%s primary action and dark accent remain readable', palette => {
    expect(contrast(paletteHex(palette, 700), '#ffffff')).toBeGreaterThanOrEqual(4.5)
    expect(contrast(paletteHex(palette, 400), paletteHex('slate', 900))).toBeGreaterThanOrEqual(4.5)
  })
})
