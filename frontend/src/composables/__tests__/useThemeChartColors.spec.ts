import { beforeEach, describe, expect, it } from 'vitest'
import { applySiteTheme, DEFAULT_SITE_THEME, setColorModePreference, setThemePreset } from '../useSiteTheme'
import { useThemeChartColors } from '../useThemeChartColors'
import { paletteHex } from '@/theme/palettes'

describe('canvas theme colors', () => {
  beforeEach(() => {
    localStorage.clear()
    setThemePreset(null)
    applySiteTheme(DEFAULT_SITE_THEME, { colorMode: true })
  })
  it('updates existing charts when the visitor changes palette and mode', () => {
    const colors = useThemeChartColors()
    setThemePreset('orange')
    setColorModePreference('light')
    expect(colors.value.primary).toBe(paletteHex('orange', 700))
    setColorModePreference('dark')
    expect(colors.value.primary).toBe(paletteHex('orange', 400))
    expect(colors.value.text).toBe(paletteHex('stone', 200))
    expect(new Set(colors.value.series).size).toBe(colors.value.series.length)
  })
})
