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
    expect(colors.value.primary).toBe('#f97316')
    setColorModePreference('dark')
    expect(colors.value.primary).toBe('#fb923c')
    expect(colors.value.text).toBe(paletteHex('stone', 300, 'neutral'))
    expect(new Set(colors.value.series).size).toBe(colors.value.series.length)
  })

  it('derives distinct chart colors when the site uses custom hex primary and neutral colors', () => {
    const colors = useThemeChartColors()
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_primary: '#685aa6', theme_neutral: '#685aa6' }, { colorMode: true })
    setColorModePreference('light')
    expect(colors.value.primary).toBe(paletteHex('#685aa6', 600, 'primary'))
    expect(colors.value.text).toBe(paletteHex('#685aa6', 600, 'neutral'))
    expect(new Set(colors.value.series).size).toBe(colors.value.series.length)

    setColorModePreference('dark')
    expect(colors.value.primary).toBe(paletteHex('#685aa6', 400, 'primary'))
    expect(colors.value.text).toBe(paletteHex('#685aa6', 300, 'neutral'))
    expect(new Set(colors.value.series).size).toBe(colors.value.series.length)
  })
})
