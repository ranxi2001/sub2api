import { computed } from 'vue'
import { useSiteColorMode, useSiteTheme } from './useSiteTheme'
import { paletteHex, type PaletteColorRef, type PaletteKind, type PaletteName } from '@/theme/palettes'
import { chartPaletteHex } from '@/theme/chartPalette'

/** Canvas cannot resolve CSS variables. Derive its colors from the same theme state. */
export function useThemeChartColors() {
  const { renderedTheme } = useSiteTheme()
  const { isDark } = useSiteColorMode()
  return computed(() => {
    const theme = renderedTheme.value
    const primaryIsBlack = theme.theme_primary === 'black'
    const primary: PaletteColorRef = theme.theme_primary === 'black' ? theme.theme_neutral : theme.theme_primary
    const primaryKind: PaletteKind = primaryIsBlack ? 'neutral' : 'primary'
    const color = (name: PaletteColorRef, kind: PaletteKind = 'primary') => chartPaletteHex(name, isDark.value, kind)
    // At least 12 distinct colors, including when primary is already in the list.
    const alternatives: PaletteName[] = ['blue', 'teal', 'orange', 'violet', 'rose', 'cyan', 'amber', 'indigo', 'emerald', 'pink', 'sky', 'lime']
    const primaryColor = color(primary, primaryKind)
    const series = [
      primaryColor,
      ...alternatives
        .filter(name => name !== primary)
        .map(name => color(name))
        .filter(hex => hex.toLowerCase() !== primaryColor.toLowerCase())
    ]
    return {
      primary: primaryColor,
      series,
      // Metric identity stays stable when the visitor changes the site accent.
      tokens: {
        input: color('blue'),
        output: color('orange'),
        cacheCreation: color('rose'),
        cacheRead: color('teal'),
        cacheHitRate: color('violet')
      },
      text: paletteHex(theme.theme_neutral, isDark.value ? 300 : 600, 'neutral'),
      grid: `${paletteHex(theme.theme_neutral, isDark.value ? 700 : 200, 'neutral')}80`
    }
  })
}
