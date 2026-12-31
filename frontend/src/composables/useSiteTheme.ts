import { computed, readonly, ref } from 'vue'
import {
  CHROMATIC_PALETTE_NAMES,
  NEUTRAL_PALETTE_NAMES,
  PALETTE_SHADES,
  normalizeHexColor,
  paletteHex,
  paletteRgbChannels,
  type HexColor,
  type NeutralPaletteName,
  type PaletteColorRef,
  type PaletteKind,
} from '@/theme/palettes'

export const THEME_PRIMARY_OPTIONS = ['black', ...CHROMATIC_PALETTE_NAMES] as const
export const THEME_NEUTRAL_OPTIONS = NEUTRAL_PALETTE_NAMES
export const THEME_RADIUS_OPTIONS = [0, 0.125, 0.25, 0.375, 0.5] as const
export const THEME_FONT_OPTIONS = [
  'system',
  'public-sans',
  'inter',
  'plus-jakarta-sans',
  'ibm-plex-sans',
  'noto-sans-sc',
  'pingfang',
  'harmonyos-sans',
  'misans',
  'noto-serif-sc',
  'lxgw-wenkai',
  'jetbrains-mono'
] as const
export const THEME_MODE_OPTIONS = ['system', 'light', 'dark'] as const

export type ThemePrimaryPreset = (typeof THEME_PRIMARY_OPTIONS)[number]
export type ThemePrimary = ThemePrimaryPreset | HexColor
export type ThemeNeutral = NeutralPaletteName | HexColor
export type ThemeRadius = (typeof THEME_RADIUS_OPTIONS)[number]
export type ThemeFont = (typeof THEME_FONT_OPTIONS)[number]
export type ThemeMode = (typeof THEME_MODE_OPTIONS)[number]

/** Same field names as the public settings and /admin/settings/theme responses. */
export interface SiteThemeSettings {
  theme_primary: ThemePrimary
  theme_neutral: ThemeNeutral
  theme_radius: ThemeRadius
  theme_font: ThemeFont
  theme_default_mode: ThemeMode
}

export const DEFAULT_SITE_THEME: Readonly<SiteThemeSettings> = Object.freeze({
  theme_primary: 'teal',
  theme_neutral: 'slate',
  theme_radius: 0.375,
  theme_font: 'system',
  theme_default_mode: 'system'
})

// Same fallbacks as tailwind.config.js, ending in PingFang SC / Microsoft YaHei / sans-serif.
const SYSTEM_FONT_STACK = "system-ui, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, 'Helvetica Neue', Arial, 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', sans-serif"

/**
 * Local font-family stacks only; nothing is downloaded (Google Fonts is blocked
 * for mainland China visitors). Visitors without an optional font installed
 * fall back cleanly to the platform CJK / serif / monospace stack. No external
 * font requests are made.
 */
export const THEME_FONT_STACKS: Readonly<Record<ThemeFont, string | null>> = {
  system: null,
  'public-sans': `'Public Sans', ${SYSTEM_FONT_STACK}`,
  inter: `'Inter', ${SYSTEM_FONT_STACK}`,
  'plus-jakarta-sans': `'Plus Jakarta Sans', ${SYSTEM_FONT_STACK}`,
  'ibm-plex-sans': `'IBM Plex Sans', 'IBM Plex Sans SC', ${SYSTEM_FONT_STACK}`,
  'noto-sans-sc': `'Noto Sans SC', 'Source Han Sans SC', 'Source Han Sans CN', ${SYSTEM_FONT_STACK}`,
  pingfang: `'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei UI', 'Microsoft YaHei', ${SYSTEM_FONT_STACK}`,
  'harmonyos-sans': `'HarmonyOS Sans SC', 'HarmonyOS Sans', 'PingFang SC', 'Microsoft YaHei', ${SYSTEM_FONT_STACK}`,
  misans: `'MiSans', 'MiSans VF', 'PingFang SC', 'Microsoft YaHei', ${SYSTEM_FONT_STACK}`,
  'noto-serif-sc': `'Noto Serif SC', 'Source Han Serif SC', 'Source Han Serif CN', 'Songti SC', 'STSong', 'SimSun', Georgia, serif`,
  'lxgw-wenkai': `'LXGW WenKai', 'LXGW WenKai Screen', 'LXGW WenKai Lite', 'Kaiti SC', 'STKaiti', 'KaiTi', serif`,
  'jetbrains-mono': `'JetBrains Mono', 'Cascadia Code', 'Fira Code', 'SF Mono', ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, 'PingFang SC', 'Microsoft YaHei', monospace`
}

export const SITE_THEME_STYLE_ID = 'site-theme-vars'

function pick<T extends string | number>(options: readonly T[], value: unknown, fallback: T): T {
  const index = options.indexOf(value as T)
  return index >= 0 ? options[index] : fallback
}

function pickColor<T extends string>(options: readonly T[], value: unknown, fallback: T): T | HexColor {
  const index = options.indexOf(value as T)
  if (index >= 0) return options[index]
  return normalizeHexColor(value) ?? fallback
}

/** Keeps allowlisted values and canonical `#rrggbb` custom colors; anything else becomes the default. */
export function normalizeSiteTheme(input: unknown): SiteThemeSettings {
  const source = (input !== null && typeof input === 'object' ? input : {}) as Record<string, unknown>
  return {
    theme_primary: pickColor(THEME_PRIMARY_OPTIONS, source.theme_primary, DEFAULT_SITE_THEME.theme_primary as ThemePrimaryPreset),
    theme_neutral: pickColor(THEME_NEUTRAL_OPTIONS, source.theme_neutral, DEFAULT_SITE_THEME.theme_neutral as NeutralPaletteName),
    theme_radius: pick(THEME_RADIUS_OPTIONS, source.theme_radius, DEFAULT_SITE_THEME.theme_radius),
    theme_font: pick(THEME_FONT_OPTIONS, source.theme_font, DEFAULT_SITE_THEME.theme_font),
    theme_default_mode: pick(THEME_MODE_OPTIONS, source.theme_default_mode, DEFAULT_SITE_THEME.theme_default_mode)
  }
}

type Vars = Record<string, string>
function rule(selector: string, vars: Vars): string {
  return `${selector}{${Object.entries(vars).map(([name, value]) => `${name}:${value};`).join('')}}`
}
function scale(prefix: string, palette: PaletteColorRef, kind: PaletteKind): Vars {
  return Object.fromEntries(PALETTE_SHADES.map(shade => [`${prefix}-${shade}`, paletteRgbChannels(palette, shade, kind)]))
}

/** Tailwind v3 utilities and the imported dashboard share the same palette. */
export function buildSiteThemeCss(input: unknown): string {
  const theme = normalizeSiteTheme(input)
  const primaryIsBlack = theme.theme_primary === 'black'
  const primary: PaletteColorRef = theme.theme_primary === 'black' ? theme.theme_neutral : theme.theme_primary
  const primaryKind: PaletteKind = primaryIsBlack ? 'neutral' : 'primary'
  const neutral = theme.theme_neutral
  const common: Vars = {
    ...scale('--c-primary', primary, primaryKind), ...scale('--c-neutral', neutral, 'neutral'),
    '--ui-radius': `${theme.theme_radius}rem`,
    '--font-sans': THEME_FONT_STACKS[theme.theme_font] ?? SYSTEM_FONT_STACK,
    ...Object.fromEntries(PALETTE_SHADES.map(shade => [`--ui-color-neutral-${shade}`, paletteHex(neutral, shade, 'neutral')])),
  }
  const rules = [false, true].map(dark => {
    const accent = paletteHex(primary, dark ? 400 : 700, primaryKind)
    return rule(dark ? 'html:root.dark' : 'html:root:not(.dark)', {
      ...common,
      '--ui-primary': accent,
      '--signal-text': paletteHex(neutral, dark ? 100 : 900, 'neutral'),
      '--signal-muted': paletteHex(neutral, dark ? 400 : 600, 'neutral'),
      '--signal-line': paletteHex(neutral, dark ? 700 : 200, 'neutral'),
      '--signal-bg': paletteHex(neutral, dark ? 950 : 50, 'neutral'),
      '--signal-surface': dark ? paletteHex(neutral, 900, 'neutral') : '#ffffff',
      '--signal-accent': accent,
      '--signal-command': paletteHex(primary, 700, primaryKind),
      '--signal-command-hover': paletteHex(primary, 800, primaryKind),
      '--signal-command-text': '#ffffff',
      '--signal-nav-active': `rgb(${paletteRgbChannels(primary, dark ? 400 : 600, primaryKind)} / 0.12)`,
      '--signal-nav-active-text': accent,
      '--signal-hero-mark': accent,
      '--chart-primary': accent,
    })
  })
  return rules.join('\n')
}
const appliedTheme = ref<SiteThemeSettings>({ ...DEFAULT_SITE_THEME })
const renderedTheme = ref<SiteThemeSettings>({ ...DEFAULT_SITE_THEME })

function writeTheme(theme: SiteThemeSettings): void {
  if (typeof document === 'undefined') return
  let style = document.getElementById(SITE_THEME_STYLE_ID)
  if (!(style instanceof HTMLStyleElement)) {
    style?.remove()
    style = document.createElement('style')
    style.id = SITE_THEME_STYLE_ID
    document.head.appendChild(style)
  }
  renderedTheme.value = theme
  style.textContent = buildSiteThemeCss(theme)
}

/** The visitor's own choice, kept in localStorage "theme"; null means none yet. */
function savedVisitorMode(): ThemeMode | null {
  try {
    const saved = localStorage.getItem('theme')
    return saved === 'light' || saved === 'dark' || saved === 'system' ? saved : null
  } catch {
    return null
  }
}

const DARK_QUERY = '(prefers-color-scheme: dark)'

function systemPrefersDark(): boolean {
  return typeof window !== 'undefined' && typeof window.matchMedia === 'function' && window.matchMedia(DARK_QUERY).matches
}

function modeIsDark(mode: ThemeMode): boolean {
  return mode === 'system' ? systemPrefersDark() : mode === 'dark'
}

/**
 * A visitor's own choice (localStorage "theme": light, dark or system) wins over
 * the site default mode; "system" follows the operating system.
 */
export function resolveSiteThemeDark(theme: SiteThemeSettings): boolean {
  return modeIsDark(savedVisitorMode() ?? theme.theme_default_mode)
}

// Mirror of the real `dark` class on <html>, so toggles show the mode actually in
// force, whoever set it (startup, a preview, or a page with its own toggle).
const htmlDark = ref(typeof document !== 'undefined' && document.documentElement.classList.contains('dark'))
const visitorMode = ref<ThemeMode | null>(savedVisitorMode())
let colorModeWatched = false

function setDark(dark: boolean): void {
  if (typeof document === 'undefined') return
  document.documentElement.classList.toggle('dark', dark)
  htmlDark.value = dark
}

function watchColorMode(): void {
  if (colorModeWatched || typeof document === 'undefined') return
  colorModeWatched = true
  const root = document.documentElement
  htmlDark.value = root.classList.contains('dark')
  if (typeof MutationObserver === 'function') {
    new MutationObserver(() => {
      htmlDark.value = root.classList.contains('dark')
    }).observe(root, { attributes: true, attributeFilter: ['class'] })
  }
  // With "system" in force, follow the OS switching between light and dark.
  const query = typeof window.matchMedia === 'function' ? window.matchMedia(DARK_QUERY) : null
  query?.addEventListener?.('change', () => {
    if ((visitorMode.value ?? appliedTheme.value.theme_default_mode) === 'system') setDark(systemPrefersDark())
  })
}

export interface ApplySiteThemeOptions {
  /**
   * Also set the html.dark class: the visitor's saved choice, else theme_default_mode.
   * Use at startup and when the site default mode changes, not for every refresh.
   */
  colorMode?: boolean
}

/** Applies and remembers the site theme, e.g. from appStore.cachedPublicSettings. */
export function applySiteTheme(input: unknown, options: ApplySiteThemeOptions = {}): SiteThemeSettings {
  const theme = normalizeSiteTheme(input)
  appliedTheme.value = theme
  writeTheme(visitorTheme(theme))
  if (options.colorMode) {
    watchColorMode()
    visitorMode.value = savedVisitorMode()
    setDark(resolveSiteThemeDark(theme))
  }
  return theme
}

/** Live preview: writes the CSS without changing the remembered theme. */
export function previewSiteTheme(input: unknown): SiteThemeSettings {
  const theme = normalizeSiteTheme(input)
  writeTheme(theme)
  return theme
}

/** Live preview of a default mode, ignoring the visitor's saved toggle. */
export function previewSiteThemeMode(mode: unknown): void {
  setDark(modeIsDark(pick(THEME_MODE_OPTIONS, mode, DEFAULT_SITE_THEME.theme_default_mode)))
}

/** Undoes previews by re-applying the remembered theme. */
export function restoreSiteTheme(options: ApplySiteThemeOptions = {}): SiteThemeSettings {
  return applySiteTheme(appliedTheme.value, options)
}

export function useSiteTheme() {
  return {
    theme: readonly(appliedTheme),
    renderedTheme: readonly(renderedTheme),
    effectiveTheme: computed(() => visitorTheme(appliedTheme.value)),
    preset: readonly(visitorPreset),
    setPreset: setThemePreset,
    apply: applySiteTheme,
    preview: previewSiteTheme,
    previewMode: previewSiteThemeMode,
    restore: restoreSiteTheme
  }
}

/** Saves the visitor's light / dark / system choice and applies it at once. */
export function setColorModePreference(mode: ThemeMode | null): void {
  const next = mode === null ? null : pick(THEME_MODE_OPTIONS, mode, DEFAULT_SITE_THEME.theme_default_mode)
  try {
    if (next === null) localStorage.removeItem('theme')
    else localStorage.setItem('theme', next)
  } catch {
    // Private mode: the choice still applies to this page.
  }
  visitorMode.value = next
  setDark(modeIsDark(next ?? appliedTheme.value.theme_default_mode))
}

/** Flips whatever mode is in force now (read from <html>) and saves the result. */
export function toggleColorMode(): void {
  const dark = typeof document !== 'undefined' && document.documentElement.classList.contains('dark')
  setColorModePreference(dark ? 'light' : 'dark')
}

/**
 * Visitor color mode for toggles and menus. `isDark` follows the real `dark` class
 * on <html>; `preference` is the saved choice, or the site default when none.
 */
export function useSiteColorMode() {
  watchColorMode()
  // Pages with their own toggle write localStorage directly; pick that up here.
  visitorMode.value = savedVisitorMode()
  return {
    isDark: readonly(htmlDark),
    override: readonly(visitorMode),
    preference: computed<ThemeMode>(() => visitorMode.value ?? appliedTheme.value.theme_default_mode),
    setPreference: setColorModePreference,
    toggle: toggleColorMode
  }
}

// A preset is a visitor override; the administrator's settings remain independent.
export const THEME_PRESETS = [
  { id: 'orange', primary: 'orange', neutral: 'stone', zh: '暖橙', en: 'Warm orange' },
  { id: 'teal', primary: 'teal', neutral: 'slate', zh: '青绿', en: 'Teal' },
  { id: 'blue', primary: 'blue', neutral: 'slate', zh: '海蓝', en: 'Ocean blue' },
  { id: 'violet', primary: 'violet', neutral: 'zinc', zh: '柔紫', en: 'Soft violet' },
  { id: 'wisteria', primary: 'wisteria', neutral: 'mist', zh: '月华浅堇', en: 'Wisteria' },
  { id: 'sage', primary: 'sage', neutral: 'olive', zh: '鼠尾草', en: 'Sage' },
  { id: 'sakura', primary: 'sakura', neutral: 'mauve', zh: '樱花', en: 'Sakura' },
  { id: 'graphite', primary: 'black', neutral: 'neutral', zh: '石墨', en: 'Graphite' },
] as const
export type ThemePreset = typeof THEME_PRESETS[number]['id']
function readPreset(): ThemePreset | null {
  try {
    const value = localStorage.getItem('site-theme-preset')
    return THEME_PRESETS.find(p => p.id === value)?.id ?? null
  } catch { return null }
}
const visitorPreset = ref<ThemePreset | null>(readPreset())
export function presetTheme(id: string, base: SiteThemeSettings): SiteThemeSettings {
  const preset = THEME_PRESETS.find(p => p.id === id)
  return preset ? { ...base, theme_primary: preset.primary, theme_neutral: preset.neutral } : base
}
function visitorTheme(base: SiteThemeSettings): SiteThemeSettings {
  return visitorPreset.value ? presetTheme(visitorPreset.value, base) : base
}
export function setThemePreset(id: string | null): void {
  visitorPreset.value = THEME_PRESETS.find(p => p.id === id)?.id ?? null
  try {
    if (visitorPreset.value) localStorage.setItem('site-theme-preset', visitorPreset.value)
    else localStorage.removeItem('site-theme-preset')
  } catch { /* The current tab still applies preferences when storage is unavailable. */ }
  writeTheme(visitorTheme(appliedTheme.value))
}
if (typeof window !== 'undefined') {
  window.addEventListener('storage', event => {
    if (event.key === 'site-theme-preset' || event.key === null) {
      visitorPreset.value = readPreset()
      writeTheme(visitorTheme(appliedTheme.value))
    }
    if (event.key === 'theme' || event.key === null) {
      visitorMode.value = savedVisitorMode()
      setDark(resolveSiteThemeDark(appliedTheme.value))
    }
  })
}
