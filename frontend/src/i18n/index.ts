import { createI18n } from 'vue-i18n'
import { createLocaleScopeLoader, type LocaleScope } from './scopes'

type LocaleCode = 'en' | 'zh'

type LocaleMessages = Record<string, any>

const LOCALE_KEY = 'sub2api_locale'
const DEFAULT_LOCALE: LocaleCode = 'en'

const scopeLoaders = {
  core: { en: () => import('./locales/en/core'), zh: () => import('./locales/zh/core') },
  console: { en: () => import('./locales/en/console'), zh: () => import('./locales/zh/console') },
  admin: { en: () => import('./locales/en/adminLazy'), zh: () => import('./locales/zh/adminLazy') },
  supplier: { en: () => import('./locales/en/supplier'), zh: () => import('./locales/zh/supplier') }
}

function isLocaleCode(value: string): value is LocaleCode {
  return value === 'en' || value === 'zh'
}

function getDefaultLocale(): LocaleCode {
  const saved = localStorage.getItem(LOCALE_KEY)
  if (saved && isLocaleCode(saved)) {
    return saved
  }

  const browserLang = navigator.language.toLowerCase()
  if (browserLang.startsWith('zh')) {
    return 'zh'
  }

  return DEFAULT_LOCALE
}

export const i18n = createI18n({
  legacy: false,
  locale: getDefaultLocale(),
  fallbackLocale: DEFAULT_LOCALE,
  messages: {},
  // 禁用 HTML 消息警告 - 引导步骤使用富文本内容（driver.js 支持 HTML）
  // 这些内容是内部定义的，不存在 XSS 风险
  warnHtmlMessage: false
})

const scopeLoader = createLocaleScopeLoader(async (locale, scope) => {
  const module = await scopeLoaders[scope][locale]()
  i18n.global.mergeLocaleMessage(locale, module.default as LocaleMessages)
})

export async function loadLocaleScopes(scopes: LocaleScope[], locale = getLocale()): Promise<void> {
  await scopeLoader.ensure(locale, scopes)
}

// Preserve the full-catalogue API for isolated components and existing integrations.
export async function loadLocaleMessages(locale: LocaleCode): Promise<void> {
  await loadLocaleScopes(['core', 'console', 'admin'], locale)
}

let localeSelection = 0

export async function initI18n(scopes: LocaleScope[] = ['core', 'console', 'admin']): Promise<void> {
  const current = getLocale()
  await loadLocaleScopes(scopes, current)
  document.documentElement.setAttribute('lang', current)
}

export async function setLocale(locale: string): Promise<void> {
  if (!isLocaleCode(locale)) {
    return
  }

  const selection = ++localeSelection
  await scopeLoader.ensureActive(locale)
  if (selection !== localeSelection) return
  i18n.global.locale.value = locale
  localStorage.setItem(LOCALE_KEY, locale)
  document.documentElement.setAttribute('lang', locale)

  // 同步更新浏览器页签标题，使其跟随语言切换
  const { resolveRouteDocumentTitle } = await import('@/router/title')
  const { default: router } = await import('@/router')
  const { useAppStore } = await import('@/stores/app')
  const { useAuthStore } = await import('@/stores/auth')
  const { useAdminSettingsStore } = await import('@/stores/adminSettings')
  const route = router.currentRoute.value
  const appStore = useAppStore()
  const authStore = useAuthStore()
  const adminSettingsStore = useAdminSettingsStore()
  const customMenuItems = [
    ...(appStore.cachedPublicSettings?.custom_menu_items ?? []),
    ...(authStore.isAdmin ? adminSettingsStore.customMenuItems : []),
  ]
  document.title = resolveRouteDocumentTitle(route, appStore.siteName, customMenuItems)
}

export function getLocale(): LocaleCode {
  const current = i18n.global.locale.value
  return isLocaleCode(current) ? current : DEFAULT_LOCALE
}

export const availableLocales = [
  { code: 'en', name: 'English', flag: '🇺🇸' },
  { code: 'zh', name: '中文', flag: '🇨🇳' }
] as const

export default i18n
