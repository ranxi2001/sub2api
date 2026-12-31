import { describe, expect, it } from 'vitest'
import {
  CHROMATIC_PALETTE_NAMES,
  NEUTRAL_PALETTE_NAMES,
  PALETTES,
  PALETTE_SHADES,
  hexToHsl,
  hslToHex,
  isHexColor,
  normalizeHexColor,
  oklchToRgb,
  paletteHex,
  paletteRgbChannels,
  paletteScale,
  wcagContrastRatio,
  type HexColor
} from '../palettes'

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
    expect(paletteHex('wisteria', 700)).toBe('#685aa6')
    expect(oklchToRgb('oklch(100% 0 none)')).toEqual([255, 255, 255])
    expect(oklchToRgb('oklch(0% 0 none)')).toEqual([0, 0, 0])
  })

  it('refuses anything that is not a palette oklch() value', () => {
    expect(() => oklchToRgb('red')).toThrow()
    expect(() => oklchToRgb('oklch(50% 0.1 20) ; color: red')).toThrow()
  })

  it('validates and normalizes strict 6-digit hex colors', () => {
    expect(isHexColor('#685aa6')).toBe(true)
    expect(isHexColor('#685AA6')).toBe(true)
    expect(normalizeHexColor('#685AA6')).toBe('#685aa6')
    for (const bad of ['#fff', '#12345678', '#gggggg', '685aa6', ' #685aa6', '#685aa6;color:red', 'rgb(1,2,3)', null, 123]) {
      expect(isHexColor(bad), String(bad)).toBe(false)
      expect(normalizeHexColor(bad), String(bad)).toBeNull()
    }
    expect(() => paletteScale('#fff' as HexColor)).toThrow()
  })

  it('generates monotonic, WCAG-readable 11-shade primary and neutral scales for arbitrary hex colors', () => {
    const seeds: HexColor[] = [
      '#685aa6', '#f2b6c6', '#ffff00', '#00ff00', '#00ffff', '#0000ff', '#ff0000',
      '#000000', '#ffffff', '#808080', '#facc15', '#c9a86c', '#5f7a6a', '#1e1b4b'
    ]
    // Preserves the exact picked seed at shade 700 when it already clears WCAG AA on white.
    expect(paletteHex('#685aa6', 700, 'primary')).toBe('#685aa6')
    // Same hex produces distinct primary vs neutral scales so backgrounds stay low-chroma.
    expect(paletteHex('#685aa6', 700, 'primary')).not.toBe(paletteHex('#685aa6', 700, 'neutral'))

    for (const seed of seeds) {
      for (const kind of ['primary', 'neutral'] as const) {
        const scale = paletteScale(seed, kind)
        expect(scale).toHaveLength(PALETTE_SHADES.length)
        const lightness = scale.map((color) => Number(/^oklch\(([\d.]+)%/.exec(color)?.[1]))
        lightness.slice(1).forEach((value, i) => expect(value, `${kind} ${seed}-${PALETTE_SHADES[i + 1]}`).toBeLessThan(lightness[i]))
      }
      expect(wcagContrastRatio(paletteHex(seed, 700, 'primary'), '#ffffff'), `${seed} light btn`).toBeGreaterThanOrEqual(4.5)
      expect(wcagContrastRatio(paletteHex(seed, 400, 'primary'), paletteHex('slate', 900)), `${seed} dark accent`).toBeGreaterThanOrEqual(4.5)
      expect(wcagContrastRatio(paletteHex(seed, 900, 'neutral'), paletteHex(seed, 50, 'neutral')), `${seed} neutral light text`).toBeGreaterThanOrEqual(12)
      expect(wcagContrastRatio(paletteHex(seed, 100, 'neutral'), paletteHex(seed, 950, 'neutral')), `${seed} neutral dark text`).toBeGreaterThanOrEqual(12)
    }
  })

  it('round-trips hex <-> hsl conversions cleanly', () => {
    const [h, s, l] = hexToHsl('#685aa6')
    expect(h).toBeGreaterThan(240)
    expect(h).toBeLessThan(260)
    expect(s).toBeGreaterThan(25)
    expect(l).toBeGreaterThan(45)
    expect(hslToHex(0, 0, 50)).toBe('#808080')
    expect(hslToHex(0, 100, 50)).toBe('#ff0000')
  })
})

// Text/action contrast is a product invariant, independent of the CSS generator.
describe('preset contrast', () => {
  it.each([
    'orange', 'teal', 'blue', 'violet', 'neutral',
    'wisteria', 'coral', 'crimson', 'terracotta', 'gold', 'sage', 'mint', 'cobalt'
  ] as const)('%s primary action and dark accent remain readable', (palette) => {
    expect(wcagContrastRatio(paletteHex(palette, 700), '#ffffff')).toBeGreaterThanOrEqual(4.5)
    expect(wcagContrastRatio(paletteHex(palette, 400), paletteHex('slate', 900))).toBeGreaterThanOrEqual(4.5)
  })
})
