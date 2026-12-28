// Adapted from kiss-kedaya/sub2api 672e62f2af972cd9aba3d645be4dd0aa8f72f729.
// This SPA has no Nuxt runtime or subsite scopes.
export type LocaleScope = 'core' | 'console' | 'admin' | 'supplier'
type LocaleCode = 'en' | 'zh'

const PUBLIC_CORE_PATHS = new Set([
  '/', '/home', '/login', '/register', '/forgot-password', '/reset-password',
  '/setup', '/auth/callback', '/auth/linuxdo/callback', '/auth/oidc/callback',
  '/auth/github/callback', '/auth/google/callback', '/auth/wechat/callback',
  '/terms', '/privacy'
])

export function resolveRouteLocaleScopes(path: string, authenticated: boolean, administrator: boolean): LocaleScope[] {
  if (path.startsWith('/supplier')) return ['core', 'console', 'admin', 'supplier']
  if (authenticated && administrator) return ['core', 'console', 'admin', 'supplier']
  if (path === '/register') return ['core', 'supplier']
  // Unknown/new routes default to the console catalogue, preserving future pages.
  if (authenticated || !PUBLIC_CORE_PATHS.has(path)) return ['core', 'console']
  return ['core']
}

export function createLocaleScopeLoader(load: (locale: LocaleCode, scope: LocaleScope) => Promise<void>) {
  const state = {
    loadedScopes: new Map<LocaleCode, Set<LocaleScope>>(),
    inflight: new Map<string, Promise<void>>()
  }
  const active = new Set<LocaleScope>(['core'])

  // Port of loadSingleScope from the source commit. The callback replaces
  // Nuxt's request-local composer and module table; caching/retry stays intact.
  async function loadSingleScope(
    locale: LocaleCode,
    scope: LocaleScope
  ): Promise<void> {
    let loadedForLocale = state.loadedScopes.get(locale)
    if (!loadedForLocale) {
      loadedForLocale = new Set()
      state.loadedScopes.set(locale, loadedForLocale)
    }
    if (loadedForLocale.has(scope)) return

    const inflightKey = `scope:${scope}:${locale}`
    const existing = state.inflight.get(inflightKey)
    if (existing) return existing

    const task = (async () => {
      await load(locale, scope)
      loadedForLocale!.add(scope)
    })()

    state.inflight.set(inflightKey, task)
    try {
      await task
    } finally {
      if (state.inflight.get(inflightKey) === task) {
        state.inflight.delete(inflightKey)
      }
    }
  }

  async function ensureActive(locale: LocaleCode): Promise<void> {
    // A navigation may add a scope while another language is loading. Do not
    // activate that language until the newly mounted page's messages are ready.
    do {
      await Promise.all([...active].map(scope => loadSingleScope(locale, scope)))
    } while ([...active].some(scope => !state.loadedScopes.get(locale)?.has(scope)))
  }

  return {
    ensureActive,
    async ensure(locale: LocaleCode, scopes: LocaleScope[]) {
      scopes.forEach(scope => active.add(scope))
      await ensureActive(locale)
    }
  }
}
