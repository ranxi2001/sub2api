/**
 * Shared URL builder for iframe-embedded pages.
 * Keeps presentation and source context without disclosing login credentials.
 */

const EMBEDDED_USER_ID_QUERY_KEY = 'user_id'
const EMBEDDED_THEME_QUERY_KEY = 'theme'
const EMBEDDED_LANG_QUERY_KEY = 'lang'
const EMBEDDED_UI_MODE_QUERY_KEY = 'ui_mode'
const EMBEDDED_UI_MODE_VALUE = 'embedded'
const EMBEDDED_SRC_HOST_QUERY_KEY = 'src_host'
const EMBEDDED_SRC_QUERY_KEY = 'src_url'

export interface AppLaunch {
  client_id: string
  name: string
  icon?: string
  launch_url: string
  display_mode: 'iframe' | 'window'
  redirect_uris: string[]
  allowed_parent_origins: string[]
}

export const appFields = ['client_id', 'redirect_uri', 'state', 'response_type', 'scope', 'code_challenge', 'code_challenge_method'] as const

export function appAuthorizationRedirect(value: unknown) {
  return typeof value === 'string' && value.startsWith('/app-oauth/authorize?') ? value : undefined
}

// Use the token alone so tracking parameters and fragments never cross the auth flow.
export function teamInvitationPath(token: string) {
  return `/teams/invite/${encodeURIComponent(token)}`
}

// Only carry known in-app destinations through signup and email verification.
export function registrationRedirect(value: unknown) {
  if (typeof value === 'string' && /^\/teams\/invite\/tinv_[a-f0-9]{48}$/.test(value)) return value
  return appAuthorizationRedirect(value)
}

export function appRequest(input: unknown) {
  if (!input || typeof input !== 'object') return
  const fields = input as Record<string, unknown>
  if (Object.keys(fields).length !== appFields.length || !appFields.every(k => typeof fields[k] === 'string' && fields[k])) return
  if (fields.response_type !== 'code' || fields.code_challenge_method !== 'S256') return
  return fields as Record<typeof appFields[number], string>
}

export function allowsParent(app: AppLaunch) {
  return app.allowed_parent_origins?.some(origin => {
    try {
      return new URL(origin).origin === window.location.origin
    } catch {
      return false
    }
  })
}

export function fromEmbeddedApp(event: MessageEvent, frame: Window | null, app: AppLaunch) {
  let launchOrigin: string
  try {
    launchOrigin = new URL(app.launch_url).origin
  } catch {
    return
  }
  return !!frame && event.source === frame && app.display_mode === 'iframe' &&
    allowsParent(app) && event.origin === launchOrigin
}

export function embeddedRequest(event: MessageEvent, frame: Window | null, app: AppLaunch) {
  if (!fromEmbeddedApp(event, frame, app)) return
  const message = event.data
  if (!message || !['app.oauth.start', `${app.client_id}.oauth.start`].includes(message.type)) return
  const req = appRequest(message.request)
  if (req?.client_id === app.client_id && app.redirect_uris.includes(req.redirect_uri)) return req
}

export function buildEmbeddedUrl(
  baseUrl: string,
  userId?: number,
  theme: 'light' | 'dark' = 'light',
  lang?: string,
): string {
  if (!baseUrl) return baseUrl
  try {
    const url = new URL(baseUrl)
    if (userId) {
      url.searchParams.set(EMBEDDED_USER_ID_QUERY_KEY, String(userId))
    }
    // This key was previously reserved for the main application's bearer JWT.
    // Remove stale copies as well as stopping automatic credential injection.
    url.searchParams.delete('token')
    url.searchParams.set(EMBEDDED_THEME_QUERY_KEY, theme)
    if (lang) {
      url.searchParams.set(EMBEDDED_LANG_QUERY_KEY, lang)
    }
    url.searchParams.set(EMBEDDED_UI_MODE_QUERY_KEY, EMBEDDED_UI_MODE_VALUE)
    // Source tracking: let the embedded page know where it's being loaded from
    if (typeof window !== 'undefined') {
      url.searchParams.set(EMBEDDED_SRC_HOST_QUERY_KEY, window.location.origin)
      const sourceUrl = new URL(window.location.href)
      sourceUrl.search = ''
      sourceUrl.hash = ''
      url.searchParams.set(EMBEDDED_SRC_QUERY_KEY, sourceUrl.toString())
    }
    return url.toString()
  } catch {
    return baseUrl
  }
}

export function detectTheme(): 'light' | 'dark' {
  if (typeof document === 'undefined') return 'light'
  return document.documentElement.classList.contains('dark') ? 'dark' : 'light'
}
