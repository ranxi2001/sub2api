import { getStoredUserID } from './tokenRefresh'

const terminal = new Set(['TOKEN_REVOKED', 'USER_INACTIVE', 'USER_NOT_FOUND', 'SESSION_BINDING_MISMATCH'])

export function sessionEnded(data: { code?: unknown; reason?: unknown }) {
  return [data.code, data.reason].some(value =>
    typeof value === 'string' && terminal.has(value.trim().toUpperCase())
  )
}

export function removeLoginState() {
  for (const key of ['auth_token', 'refresh_token', 'auth_user', 'token_expires_at', 'token', 'chat.workspace']) {
    localStorage.removeItem(key)
  }
}

// Timers can be suspended in a background tab. Read the committed browser state
// again on resume, without adopting another account's session in this store.
export function watchSessionResume(onResume: () => void) {
  const visible = () => {
    if (document.visibilityState === 'visible') onResume()
  }
  document.addEventListener('visibilitychange', visible)
  window.addEventListener('pageshow', onResume)
  window.addEventListener('online', onResume)
  return () => {
    document.removeEventListener('visibilitychange', visible)
    window.removeEventListener('pageshow', onResume)
    window.removeEventListener('online', onResume)
  }
}

export function storedLoginFor(userID?: number) {
  if (!userID || getStoredUserID() !== userID) return
  const access = localStorage.getItem('auth_token')
  const refresh = localStorage.getItem('refresh_token')
  const expiry = localStorage.getItem('token_expires_at')
  if (!access || !refresh || !expiry || !Number.isFinite(Number(expiry))) return
  return { access, refresh, expiresAt: Number(expiry) }
}
