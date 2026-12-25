const KNOWN: Record<string, string> = {
  PROVIDER_VALIDATION: 'invalid',
  PROVIDER_REVISION: 'conflict',
  PROVIDER_NOT_FOUND: 'gone',
  PROVIDER_LOGIN_UNAVAILABLE: 'loginMissing',
  PROVIDER_LOGIN_FAILED: 'loginRejected',
  PROVIDER_TOKEN_EXPIRED: 'loginRejected',
  PROVIDER_TOKEN_RETIRED: 'loginRejected',
  PROVIDER_SCOPE_DENIED: 'scopeDenied',
  PROVIDER_KEY_NOT_FOUND: 'keyGone',
  PROVIDER_KEY_UNAVAILABLE: 'keyDisabled',
  PROVIDER_KEY_SECRET_UNAVAILABLE: 'keyHidden',
  ACCOUNT_NOT_FOUND: 'accountGone',
  PROVIDER_ACCOUNT_ELSEWHERE: 'keyElsewhere',
  MIXED_CHANNEL: 'mixedChannel'
}

/** Says what went wrong and what to do about it. */
export function providerErrorText(error: unknown, t: (key: string, values?: Record<string, unknown>) => string): string {
  const e = (error ?? {}) as { reason?: string; message?: string; status?: number; account_id?: number }
  const known = (e.reason && KNOWN[e.reason]) || (e.status === 409 ? 'conflict' : '')
  if (known) return t(`matureProviders.errors.${known}`, { detail: e.message ?? '', id: e.account_id ?? '' })
  if (e.reason === 'PROVIDER_REMOTE_FAILED' || e.reason === 'PROVIDER_KEY_LIST_TOO_LARGE') return t('matureProviders.errors.remote', { detail: e.message ?? '' })
  if (!e.status && !e.reason) return t('matureProviders.errors.network')
  if (e.status && e.status >= 500 && !e.reason) return t('matureProviders.errors.server', { status: e.status })
  return t('matureProviders.errors.other', { detail: e.message || e.status || '' })
}
