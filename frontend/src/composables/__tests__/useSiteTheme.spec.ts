import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  DEFAULT_SITE_THEME,
  SITE_THEME_STYLE_ID,
  THEME_FONT_OPTIONS,
  applySiteTheme,
  buildSiteThemeCss,
  normalizeSiteTheme,
  previewSiteTheme,
  previewSiteThemeMode,
  restoreSiteTheme,
  toggleColorMode,
  useSiteColorMode,
  useSiteTheme,
  setThemePreset,
  THEME_PRESETS,
  presetTheme
} from '../useSiteTheme'
import { paletteHex, paletteRgbChannels } from '@/theme/palettes'

function css(): string {
  return document.getElementById(SITE_THEME_STYLE_ID)?.textContent ?? ''
}

/** One rule of the generated stylesheet, from its selector to its closing brace. */
function block(out: string, selector: string): string {
  const start = out.indexOf(selector)
  expect(start, selector).toBeGreaterThanOrEqual(0)
  return out.slice(start, out.indexOf('}', start) + 1)
}

/** Nothing may be fetched for fonts: no <link>, @import or url() anywhere. */
function expectNoFontDownload(out: string) {
  expect(document.querySelectorAll('link')).toHaveLength(0)
  for (const fragment of ['googleapis', 'gstatic', '@import', 'url(', '@font-face']) {
    expect(out).not.toContain(fragment)
  }
}

function prefersDark(matches: boolean) {
  vi.spyOn(window, 'matchMedia').mockImplementation((query: string) => ({ matches, media: query }) as MediaQueryList)
}

describe('useSiteTheme', () => {
  beforeEach(() => {
    localStorage.clear()
    document.documentElement.classList.remove('dark')
    setThemePreset(null)
    applySiteTheme(DEFAULT_SITE_THEME)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    document.getElementById(SITE_THEME_STYLE_ID)?.remove()
  })

  it('defaults to teal and supplies surfaces, controls and chart colors in both modes', () => {
    expect(DEFAULT_SITE_THEME.theme_primary).toBe('teal')
    for (const preset of THEME_PRESETS) {
      const out = buildSiteThemeCss(presetTheme(preset.id, { ...DEFAULT_SITE_THEME }))
      const primary = preset.primary === 'black' ? preset.neutral : preset.primary
      for (const dark of [false, true]) {
        const rule = block(out, dark ? 'html:root.dark{' : 'html:root:not(.dark){')
        expect(rule).toContain(`--chart-primary:${paletteHex(primary, dark ? 400 : 700)};`)
        expect(rule).toContain(`--c-primary-600:${paletteRgbChannels(primary, 600)};`)
        expect(rule).toContain(`--signal-bg:${paletteHex(preset.neutral, dark ? 950 : 50)};`)
        expect(rule).toContain('--signal-command-text:#ffffff;')
      }
      expectNoFontDownload(out)
    }
  })

  it('uses local fonts only across all font options and clears a previous font/radius override', () => {
    for (const font of THEME_FONT_OPTIONS) {
      const out = buildSiteThemeCss({ ...DEFAULT_SITE_THEME, theme_font: font })
      expectNoFontDownload(out)
    }
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_radius: 0, theme_font: 'inter' })
    expect(css()).toContain('--ui-radius:0rem;')
    expect(css()).toContain("--font-sans:'Inter', system-ui")
    expectNoFontDownload(css())
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_font: 'lxgw-wenkai' })
    expect(css()).toContain("--font-sans:'LXGW WenKai'")
    expectNoFontDownload(css())
    applySiteTheme(DEFAULT_SITE_THEME)
    expect(css()).toContain('--ui-radius:0.375rem;')
    expect(css()).not.toContain("--font-sans:'Inter'")
    expect(document.querySelectorAll(`#${SITE_THEME_STYLE_ID}`)).toHaveLength(1)
  })

  it('supports canonical custom #rrggbb primary and neutral colors while keeping their scales distinct', () => {
    const normalized = normalizeSiteTheme({ theme_primary: '#685AA6', theme_neutral: '#685AA6', theme_font: 'harmonyos-sans' })
    expect(normalized.theme_primary).toBe('#685aa6')
    expect(normalized.theme_neutral).toBe('#685aa6')
    expect(normalized.theme_font).toBe('harmonyos-sans')

    const out = buildSiteThemeCss(normalized)
    const lightRule = block(out, 'html:root:not(.dark){')
    const darkRule = block(out, 'html:root.dark{')
    expect(lightRule).toContain(`--ui-primary:${paletteHex('#685aa6', 700, 'primary')};`)
    expect(darkRule).toContain(`--ui-primary:${paletteHex('#685aa6', 400, 'primary')};`)
    expect(lightRule).toContain(`--signal-bg:${paletteHex('#685aa6', 50, 'neutral')};`)
    expect(darkRule).toContain(`--signal-bg:${paletteHex('#685aa6', 950, 'neutral')};`)
    expect(paletteHex('#685aa6', 700, 'primary')).not.toBe(paletteHex('#685aa6', 700, 'neutral'))
    expectNoFontDownload(out)
  })

  it('keeps visitor presets independent from site settings and restores the latest default', () => {
    const state = useSiteTheme()
    setThemePreset('orange')
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_primary: 'blue' })
    expect(state.theme.value.theme_primary).toBe('blue')
    expect(state.effectiveTheme.value.theme_primary).toBe('orange')
    expect(localStorage.getItem('site-theme-preset')).toBe('orange')
    previewSiteTheme({ ...DEFAULT_SITE_THEME, theme_primary: 'violet' })
    restoreSiteTheme()
    expect(css()).toContain(paletteHex('orange', 700))
    setThemePreset(null)
    expect(css()).toContain(paletteHex('blue', 700))
    expect(localStorage.getItem('site-theme-preset')).toBeNull()
    setThemePreset('invalid')
    expect(state.effectiveTheme.value.theme_primary).toBe('blue')
  })

  it('syncs cross-tab presets and invalid saved values fall back to the site', () => {
    localStorage.setItem('site-theme-preset', 'violet')
    window.dispatchEvent(new StorageEvent('storage', { key: 'site-theme-preset' }))
    expect(useSiteTheme().preset.value).toBe('violet')
    localStorage.setItem('site-theme-preset', 'invalid')
    window.dispatchEvent(new StorageEvent('storage', { key: 'site-theme-preset' }))
    expect(useSiteTheme().preset.value).toBeNull()
  })

  it('never writes a value outside the allowlist or valid 6-digit hex colors', () => {
    const hostile = {
      theme_primary: 'red;}body{display:none',
      theme_neutral: 'url(javascript:alert(1))',
      theme_radius: '0.5',
      theme_font: 'https://evil.example/font.css',
      theme_default_mode: 'dark;color:red'
    }
    expect(normalizeSiteTheme(hostile)).toEqual(DEFAULT_SITE_THEME)
    expect(normalizeSiteTheme({ theme_primary: '#fff', theme_neutral: '#123456;color:red' })).toEqual(DEFAULT_SITE_THEME)
    expect(normalizeSiteTheme({ theme_radius: 99 }).theme_radius).toBe(0.375)
    expect(normalizeSiteTheme(null)).toEqual(DEFAULT_SITE_THEME)
    expect(normalizeSiteTheme('green')).toEqual(DEFAULT_SITE_THEME)
    applySiteTheme(hostile)
    const out = css()
    for (const fragment of ['display:none', 'javascript', 'evil.example', 'color:red']) {
      expect(out).not.toContain(fragment)
    }
    expectNoFontDownload(out)
  })

  it('previews without changing the remembered theme, and restore puts it back', () => {
    const { theme } = useSiteTheme()
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_primary: 'green' })
    previewSiteTheme({ ...DEFAULT_SITE_THEME, theme_primary: 'violet' })
    expect(css()).toContain(paletteHex('violet', 700))
    expect(theme.value.theme_primary).toBe('green')
    restoreSiteTheme()
    expect(css()).toContain(paletteHex('green', 700))
    expect(css()).not.toContain(paletteHex('violet', 700))
  })

  it('applies the default mode at startup unless the visitor chose light or dark', () => {
    prefersDark(false)
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_default_mode: 'dark' }, { colorMode: true })
    expect(document.documentElement.classList.contains('dark')).toBe(true)

    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_default_mode: 'system' }, { colorMode: true })
    expect(document.documentElement.classList.contains('dark')).toBe(false)

    localStorage.setItem('theme', 'light')
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_default_mode: 'dark' }, { colorMode: true })
    expect(document.documentElement.classList.contains('dark')).toBe(false)

    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_default_mode: 'dark' })
    expect(document.documentElement.classList.contains('dark')).toBe(false)

    previewSiteThemeMode('dark')
    expect(document.documentElement.classList.contains('dark')).toBe(true)
    previewSiteThemeMode('nonsense')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
  })

  it('lets a visitor choose light, dark or system; system follows the OS over the site default', () => {
    prefersDark(false)
    const mode = useSiteColorMode()
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_default_mode: 'dark' }, { colorMode: true })
    expect(mode.preference.value).toBe('dark')
    expect(mode.isDark.value).toBe(true)

    mode.setPreference('system')
    expect(localStorage.getItem('theme')).toBe('system')
    expect(mode.preference.value).toBe('system')
    expect(document.documentElement.classList.contains('dark')).toBe(false)
    expect(mode.isDark.value).toBe(false)
    // A reload keeps following the OS, not the dark site default.
    applySiteTheme({ ...DEFAULT_SITE_THEME, theme_default_mode: 'dark' }, { colorMode: true })
    expect(document.documentElement.classList.contains('dark')).toBe(false)

    mode.setPreference('dark')
    expect(localStorage.getItem('theme')).toBe('dark')
    expect(mode.isDark.value).toBe(true)
  })

  it('toggles from the mode actually on <html> and mirrors class changes made elsewhere', async () => {
    const mode = useSiteColorMode()
    document.documentElement.classList.add('dark')
    await Promise.resolve()
    expect(mode.isDark.value).toBe(true)

    toggleColorMode()
    expect(document.documentElement.classList.contains('dark')).toBe(false)
    expect(localStorage.getItem('theme')).toBe('light')
    expect(mode.isDark.value).toBe(false)

    // Another page's own toggle writes the class and localStorage directly.
    document.documentElement.classList.add('dark')
    localStorage.setItem('theme', 'dark')
    await Promise.resolve()
    expect(mode.isDark.value).toBe(true)
    expect(useSiteColorMode().preference.value).toBe('dark')
  })
})
