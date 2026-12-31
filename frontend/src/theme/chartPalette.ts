import {
  isHexColor,
  paletteHex,
  type ChromaticPaletteName,
  type PaletteColorRef,
  type PaletteKind
} from './palettes'

// Clear categorical colors, independent of the darker button/text accents.
// Alternate cool and warm hues; each pair is [light mode, dark mode].
const CHART_PALETTE: Record<ChromaticPaletteName, readonly [string, string]> = {
  blue: ['#3b82f6', '#60a5fa'],
  teal: ['#14b8a6', '#2dd4bf'],
  violet: ['#8b5cf6', '#a78bfa'],
  amber: ['#f59e0b', '#fbbf24'],
  rose: ['#f43f5e', '#fb7185'],
  cyan: ['#06b6d4', '#22d3ee'],
  indigo: ['#6366f1', '#818cf8'],
  emerald: ['#10b981', '#34d399'],
  orange: ['#f97316', '#fb923c'],
  pink: ['#ec4899', '#f472b6'],
  sky: ['#0284c7', '#38bdf8'],
  lime: ['#84cc16', '#a3e635'],
  red: ['#ef4444', '#f87171'],
  yellow: ['#eab308', '#facc15'],
  green: ['#22c55e', '#4ade80'],
  purple: ['#a855f7', '#c084fc'],
  fuchsia: ['#d946ef', '#e879f9'],
  sakura: ['#db7093', '#f2b6c6'],
  wisteria: ['#7d6fc0', '#a89de8'],
  coral: ['#dc5d47', '#f5836d'],
  crimson: ['#ee3f5e', '#fe7885'],
  terracotta: ['#d17454', '#e59074'],
  gold: ['#ac8420', '#c7a355'],
  sage: ['#6c967f', '#8db39e'],
  mint: ['#0fa282', '#39c29f'],
  cobalt: ['#5082fd', '#7ea6fd']
}

export function chartPaletteHex(name: PaletteColorRef, dark: boolean, kind: PaletteKind = 'primary'): string {
  const pair = CHART_PALETTE[name as ChromaticPaletteName]
  if (pair) return pair[dark ? 1 : 0]
  if (isHexColor(name) && kind === 'primary') {
    return paletteHex(name, dark ? 400 : 600, 'primary')
  }
  return paletteHex(name, dark ? 400 : 700, kind)
}
