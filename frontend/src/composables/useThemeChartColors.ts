import { computed } from 'vue'
import { useSiteColorMode, useSiteTheme } from './useSiteTheme'
import { paletteHex, type PaletteName } from '@/theme/palettes'

/** Canvas cannot resolve CSS variables. Derive its colors from the same theme state. */
export function useThemeChartColors() {
  const { renderedTheme } = useSiteTheme()
  const { isDark } = useSiteColorMode()
  return computed(() => {
    const theme = renderedTheme.value
    const primary = theme.theme_primary === 'black' ? theme.theme_neutral : theme.theme_primary
    const shade = isDark.value ? 400 : 700
    const alternatives: PaletteName[] = ['blue', 'emerald', 'amber', 'violet', 'cyan', 'rose', 'lime', 'indigo', 'stone', 'pink']
    const series = [primary, ...alternatives.filter(color => color !== primary)].map(color => paletteHex(color, shade))
    return {
      primary: series[0], series,
      text: paletteHex(theme.theme_neutral, isDark.value ? 200 : 700),
      grid: paletteHex(theme.theme_neutral, isDark.value ? 700 : 200)
    }
  })
}
