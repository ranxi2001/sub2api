import { getStoredUserID, refreshAuthTokens } from './tokenRefresh'
import { removeLoginState, storedLoginFor, watchSessionResume } from './sessionLifecycle'

const grantKey = 'chat.workspace'
const renewalLock = 'sub2api-web-chat-renew'
const pending = 'chat.pendingLogout'
const prefix = 'builtin:'
type Grant = { owner: number; key_id: number; revision: string; logout_ref?: string; chain?: string; publishing?: boolean; expires: number }
type Session = Omit<Grant, 'expires'> & { token: string }
type Route = { model: string; group_id: number; key_id: number; revision: string; rate_multiplier?: number }
type Option = Omit<Route, 'model' | 'revision'> & { models: string[] }

export function storeWorkspace(data: Session, chain = data.revision) {
  const { owner, key_id, revision, logout_ref } = data
  const stored = { owner, key_id, revision, logout_ref, chain, expires: Date.now() + 1200000 }
  // Chrome can deliver separate storage updates even after releasing a Web Lock.
  // Publish a commit marker last, including when the bearer did not change.
  if (chain !== revision) localStorage.setItem(grantKey, JSON.stringify({ ...stored, publishing: true }))
  localStorage.setItem('token', data.token)
  localStorage.setItem(grantKey, JSON.stringify(stored))
}

export async function flushWorkspaceLogout(request = fetch) {
  const queued = localStorage.getItem(pending)
  if (!queued?.startsWith(prefix)) return true
  try {
    const res = await request('/api/v1/web-chat/device-logout', {
      method: 'POST', credentials: 'same-origin', redirect: 'error', signal: AbortSignal.timeout(6000),
      headers: { 'X-Chat-Logout-Ref': queued.slice(prefix.length) }
    })
    if (![204, 409].includes(res.status)) return false
    if (localStorage.getItem(pending) === queued) localStorage.removeItem(pending)
    return true
  } catch { return false }
}

export function workspace(request: typeof fetch) {
  let grant: Grant = JSON.parse(localStorage.getItem(grantKey) || '{}')
  const owner = grant.owner
  let token = localStorage.getItem('token')
  let access = localStorage.getItem('auth_token')
  const extended = !!grant.logout_ref
  let renewing: Promise<void> | undefined

  // Follow a renewal only within the original handoff. A fresh login, even for
  // the same account and key, must invalidate this tab.
  const chain = grant.chain ?? grant.revision
  function publishing() {
    const stored: Grant = JSON.parse(localStorage.getItem(grantKey) || '{}')
    return extended && stored.publishing && stored.chain === chain && stored.owner === owner &&
      stored.key_id === grant.key_id && owner === getStoredUserID()
  }
  function current() {
    const stored: Grant = JSON.parse(localStorage.getItem(grantKey) || '{}')
    if (stored.publishing) return false
    if (extended && token && owner === getStoredUserID() && stored.owner === owner &&
        stored.key_id === grant.key_id && stored.chain === chain && stored.logout_ref &&
        stored.revision !== grant.revision && stored.revision) {
      grant = stored
      token = localStorage.getItem('token')
      access = localStorage.getItem('auth_token')
    }
    return !!owner && owner === getStoredUserID() && !!localStorage.getItem('auth_token') &&
      !!token && token === localStorage.getItem('token') &&
      grant.revision === stored.revision
  }
  function discard() {
    if (grant.revision === JSON.parse(localStorage.getItem(grantKey) || '{}').revision) {
      localStorage.removeItem(grantKey)
      if (token === localStorage.getItem('token')) localStorage.removeItem('token')
    }
    token = null
  }
  function check() {
    if (!current()) {
      discard()
      throw new Error('Workspace changed')
    }
  }
  async function renew(force = false) {
    check()
    const login = storedLoginFor(owner)
    if (!login) throw new Error('Login required')
    if (login.expiresAt <= Date.now() + 60000) {
      try { await refreshAuthTokens({ failedAccessToken: login.access }) }
      catch (error: any) {
        if (error?.response?.status === 401 && current()) discard()
        throw error
      }
    }
    check()
    const site = localStorage.getItem('auth_token')
    if (!force && grant.expires > Date.now() + 60000 && access === site) return
    const res = await request('/api/v1/web-chat/session', {
      method: 'POST', credentials: 'same-origin', redirect: 'error', signal: AbortSignal.timeout(15000),
      headers: { Authorization: 'Bearer ' + site, 'Content-Type': 'application/json', 'X-Chat-Renew': grant.logout_ref! },
      body: JSON.stringify(grant.key_id ? { key_id: grant.key_id } : {})
    })
    if ([401, 403, 409].includes(res.status)) discard()
    if (!res.ok) throw new Error('Workspace unavailable')
    const { data } = await res.json()
    check()
    if (!data?.token || !data.logout_ref || !data.revision || data.owner !== owner || data.key_id !== grant.key_id) {
      discard()
      throw new Error('Workspace identity mismatch')
    }
    storeWorkspace(data, chain)
    grant = JSON.parse(localStorage.getItem(grantKey)!)
    token = data.token
    access = site
  }
  function renewOnce(force = false) {
    if (renewing) return renewing
    const initial = grant.revision
    const run = async () => {
      // Never send with a partially replicated grant. A crashed writer must
      // fail closed instead of holding the renewal lock indefinitely.
      for (let i = 0; i < 100 && publishing(); i++) {
        await new Promise(resolve => setTimeout(resolve, 10))
      }
      check()
      if (initial === grant.revision) await renew(force)
    }
    // The HttpOnly grant cookie is shared by tabs. Serialize its rotation,
    // then re-read the peer result before sending another renewal.
    const task = navigator.locks
      ? navigator.locks.request(renewalLock, run)
      : run()
    return renewing = task.finally(() => { renewing = undefined })
  }
  async function ready() {
    if (!extended) check()
    if (!navigator.onLine) throw new Error('Offline')
    if (extended) await renewOnce()
    check()
  }
  async function options() {
    await ready()
    const read = () => request('/api/v1/web-chat/options', {
      headers: { Authorization: 'Bearer ' + token }, cache: 'no-store', signal: AbortSignal.timeout(10000)
    })
    const initial = grant.revision
    let res = await read()
    // A restarted bridge loses its in-process grants. Only this read may retry.
    if (extended && (res.status === 401 || res.status === 403)) {
      if (initial === grant.revision) await renewOnce(true)
      check()
      res = await read()
    }
    if (!res.ok) throw new Error('Workspace unavailable')
    const { data } = await res.json()
    check()
    if (data.revision !== grant.revision) throw new Error('Workspace changed')
    return data
  }
  async function preflight(route: Route | null) {
    if (!route) return false
    try {
      const data = await options()
      if (!data.choices.some((o: Option) => o.key_id === route.key_id && o.group_id === route.group_id &&
        o.models.includes(route.model) && o.rate_multiplier === route.rate_multiplier)) return false
      route.revision = data.revision
      return true
    } catch { return false }
  }
  async function logout() {
    if (!extended) return false
    if (current()) {
      localStorage.setItem(pending, prefix + grant.logout_ref)
      discard()
      removeLoginState()
      await flushWorkspaceLogout(request)
    }
    return true
  }
  async function start() {
    await flushWorkspaceLogout(request)
    window.addEventListener('online', () => { void flushWorkspaceLogout(request) })
    const checkStorage = () => {
      if (!publishing() && !current()) { discard(); location.replace('/keys') }
    }
    window.addEventListener('storage', () => {
      // A peer can observe the new grant before the matching token is written.
      // Read both only after the renewal transaction releases its lock.
      if (extended && navigator.locks) void navigator.locks.request(renewalLock, checkStorage)
      else checkStorage()
    })
    if (extended) {
      const resume = () => { void ready().catch(() => { if (!current()) location.replace('/keys') }) }
      watchSessionResume(resume)
      window.setInterval(resume, 60000)
    }
    await ready()
  }
  // Never replay a dispatched request. Renew before a write and replace only
  // the old workspace bearer captured by this invocation.
  async function send(input: RequestInfo | URL, init?: RequestInit) {
    const url = new URL(input instanceof Request ? input.url : String(input), location.href)
    if (url.origin !== location.origin || !url.pathname.startsWith('/chat/api/')) return request(input, init)
    const previous = token
    await ready()
    const headers = new Headers(init?.headers ?? (input instanceof Request ? input.headers : undefined))
    if (headers.get('authorization') === 'Bearer ' + previous) headers.set('authorization', 'Bearer ' + token)
    return request(input, { ...init, headers })
  }
  return { owner, extended, current, start, ready, send, options, preflight, logout }
}

export function draftKey(owner: number, chat: string | null, folder?: string | false) {
  if (!Number.isSafeInteger(owner) || owner <= 0) throw new Error('Missing draft owner')
  return 'chat-input:' + owner + ':' + (chat ? 'chat:' + chat : folder ? 'folder:' + folder : 'new')
}

let instance: ReturnType<typeof workspace> | undefined
export function getWorkspace() {
  return instance ??= workspace(window.fetch.bind(window))
}
