import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { defineComponent, h, onUnmounted } from 'vue'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter, RouterView, type Router } from 'vue-router'
import VersionBadge from '../VersionBadge.vue'
import en from '@/i18n/locales/en/misc'
import type { UpdateResult, UpdateStatus, VersionInfo } from '@/api/admin/system'

const http = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), isAdmin: true }))
vi.mock('@/api/client', () => ({ apiClient: http }))
vi.mock('@/api/auth', () => ({ getPublicSettings: vi.fn() }))
vi.mock('@/i18n', () => ({ i18n: { global: { t: (key: string) => key } } }))
vi.mock('@/stores', async () => {
  const { useAppStore } = await import('@/stores/app')
  return { useAppStore, useAuthStore: () => ({ isAdmin: http.isAdmin }) }
})

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

const idle: UpdateStatus = { version: '1.0.0', operation: '', in_progress: false, restart_required: false }
const pending: UpdateStatus = { ...idle, operation: 'update', restart_required: true }
const release: VersionInfo = {
  current_version: '1.0.0', latest_version: '2.0.0', has_update: true,
  build_type: 'release', cached: false
}
let status: UpdateStatus
let version: VersionInfo
let wrappers: VueWrapper[]

beforeEach(() => {
  vi.resetAllMocks()
  sessionStorage.clear()
  http.isAdmin = true
  status = { ...idle }
  version = { ...release }
  wrappers = []
  http.get.mockImplementation(async (url: string) => {
    if (url.endsWith('/check-updates')) return { data: { ...version } }
    if (url.endsWith('/rollback-versions')) return { data: { versions: [{ version: '0.9.0', published_at: '', html_url: '' }] } }
    if (url.endsWith('/version')) return { data: { ...status } }
    throw new Error(`Unexpected GET ${url}`)
  })
  http.post.mockResolvedValue({ data: { need_restart: true } })
})

afterEach(() => {
  wrappers.forEach(wrapper => wrapper.unmount())
  vi.useRealTimers()
})

function dispose(wrapper: VueWrapper) {
  wrapper.unmount()
  wrappers = wrappers.filter(item => item !== wrapper)
}

async function mountedPage() {
  const unmounted = vi.fn()
  // Two different route components each own a real VersionBadge, just as the
  // page-owned AppLayout/AppSidebar does in production. No badge/store stubs.
  const page = (name: string) => defineComponent({
    name,
    setup() {
      onUnmounted(() => unmounted(name))
      return () => h('main', [h('h1', name), h(VersionBadge)])
    }
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/a', component: page('PageA') }, { path: '/b', component: page('PageB') }]
  })
  await router.push('/a')
  await router.isReady()
  const wrapper = mount(defineComponent({ setup: () => () => h(RouterView) }), {
    global: {
      plugins: [createPinia(), router, createI18n({ legacy: false, locale: 'en', messages: { en } })]
    }
  })
  wrappers.push(wrapper)
  await flushPromises()
  await openBadge(wrapper)
  return { wrapper, router, unmounted }
}

async function openBadge(wrapper: VueWrapper) {
  await wrapper.getComponent(VersionBadge).find('button').trigger('click')
}
function button(wrapper: VueWrapper, label: string) {
  const found = wrapper.findAll('button').find(item => item.text() === label)
  expect(found, `button ${label}`).toBeDefined()
  return found!
}
async function click(wrapper: VueWrapper, label: string) {
  await button(wrapper, label).trigger('click')
  await flushPromises()
}
async function navigate(wrapper: VueWrapper, router: Router, path: string) {
  const oldBadge = wrapper.getComponent(VersionBadge).vm
  await router.push(path)
  await flushPromises()
  expect(wrapper.getComponent(VersionBadge).vm).not.toBe(oldBadge)
  await openBadge(wrapper)
}
function posts(path: string) {
  return http.post.mock.calls.filter(call => call[0] === `/admin/system/${path}`)
}
function noAutomaticMutations() {
  expect(posts('rollback')).toHaveLength(0)
  expect(posts('restart')).toHaveLength(0)
}
async function startRollback(wrapper: VueWrapper) {
  await click(wrapper, 'Version Rollback')
  await click(wrapper, 'v0.9.0')
  await click(wrapper, 'Roll back to v0.9.0')
}

describe('VersionBadge routed installation lifecycle', () => {
  it('recovers from an initial read failure without inventing an unknown installation', async () => {
    const normalGet = http.get.getMockImplementation()!
    let failStatus = true
    http.get.mockImplementation((url: string) => {
      if (url.endsWith('/version') && failStatus) {
        failStatus = false
        return Promise.reject({ status: 0, code: 'ERR_NETWORK' })
      }
      return normalGet(url)
    })
    const { wrapper, router } = await mountedPage()
    expect(wrapper.text()).not.toContain('Installation outcome unknown')
    expect(wrapper.text()).not.toContain('Update Now')
    expect(sessionStorage.getItem('system-update-recovery')).toBeNull()
    expect(http.post).not.toHaveBeenCalled()
    await click(wrapper, 'Check status')
    expect(button(wrapper, 'Update Now').attributes('disabled')).toBeUndefined()
    await navigate(wrapper, router, '/b')
    expect(button(wrapper, 'Update Now').attributes('disabled')).toBeUndefined()
    dispose(wrapper)
    const reloaded = await mountedPage()
    expect(button(reloaded.wrapper, 'Update Now').attributes('disabled')).toBeUndefined()
    expect(sessionStorage.getItem('system-update-recovery')).toBeNull()
    expect(http.post).not.toHaveBeenCalled()
    await click(reloaded.wrapper, 'Update Now')
    expect(posts('update')).toHaveLength(1)
    expect(reloaded.wrapper.text()).toContain('Service restart required')
  })

  it('delivers a deferred update to the new page, sends exactly one POST, and retains pending restart through navigation and refresh', async () => {
    const update = deferred<{ data: UpdateResult }>()
    http.post.mockReturnValueOnce(update.promise)
    const { wrapper, router, unmounted } = await mountedPage()
    const updateButton = button(wrapper, 'Update Now')
    // Two events in the same render tick exercise the store guard as well as UI.
    await Promise.all([updateButton.trigger('click'), updateButton.trigger('click')])
    expect(posts('update')).toHaveLength(1)
    await navigate(wrapper, router, '/b')
    expect(unmounted).toHaveBeenCalledWith('PageA')
    expect(wrapper.text()).toContain('Updating...')
    expect(wrapper.text()).not.toContain('Update Now')
    update.resolve({ data: { message: 'installed', need_restart: true } })
    await flushPromises()
    expect(wrapper.text()).toContain('Service restart required')
    await navigate(wrapper, router, '/a')
    await wrapper.get('button[title="Refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Service restart required')
    expect(posts('update')).toHaveLength(1)
    noAutomaticMutations()
  })

  it.each(['update', 'rollback'] as const)('recovers %s pending restart after a reload using only GET', async operation => {
    status = { ...pending, operation }
    const first = await mountedPage()
    expect(first.wrapper.text()).toContain('Service restart required')
    dispose(first.wrapper)
    const reloaded = await mountedPage() // New Pinia and router: no in-memory state.
    expect(reloaded.wrapper.text()).toContain('Service restart required')
    expect(http.get).toHaveBeenCalledWith('/admin/system/version')
    expect(http.post).not.toHaveBeenCalled()
  })

  it('recovers an in-progress rollback on reload and polls read-only until restart is required', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    status = { ...idle, operation: 'rollback', in_progress: true }
    const { wrapper } = await mountedPage()
    expect(wrapper.text()).toContain('Rolling back...')
    status = { ...pending, operation: 'rollback' }
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()
    expect(wrapper.text()).toContain('Service restart required')
    expect(http.post).not.toHaveBeenCalled()
  })

  it.each(['idle', 'legacy'] as const)('ignores an old %s status GET and release response that arrive after update success', async shape => {
    const { wrapper } = await mountedPage()
    const oldStatus = deferred<{ data: UpdateStatus }>()
    const oldVersion = deferred<{ data: VersionInfo }>()
    http.get.mockImplementationOnce(() => oldVersion.promise).mockImplementationOnce(() => oldStatus.promise)
    await wrapper.get('button[title="Refresh"]').trigger('click')
    await click(wrapper, 'Update Now')
    expect(wrapper.text()).toContain('Service restart required')
    oldStatus.resolve({ data: shape === 'idle' ? { ...idle } : { version: '1.0.0' } })
    oldVersion.resolve({ data: { ...release } })
    await flushPromises()
    expect(wrapper.text()).toContain('Service restart required')
    expect(posts('update')).toHaveLength(1)
  })

  it('does not let an old GET unlock an update while its POST is pending', async () => {
    const { wrapper } = await mountedPage()
    const read = deferred<{ data: UpdateStatus }>()
    const update = deferred<{ data: UpdateResult }>()
    http.get.mockImplementationOnce(async () => ({ data: release })).mockImplementationOnce(() => read.promise)
    await wrapper.get('button[title="Refresh"]').trigger('click')
    http.post.mockReturnValueOnce(update.promise)
    await click(wrapper, 'Update Now')
    read.resolve({ data: idle })
    await flushPromises()
    expect(wrapper.text()).toContain('Updating...')
    expect(wrapper.text()).not.toContain('Update Now')
    update.resolve({ data: { message: 'done', need_restart: true } })
    await flushPromises()
    expect(wrapper.text()).toContain('Service restart required')
    expect(posts('update')).toHaveLength(1)
  })

  it('supports a legacy server without treating missing fields as false, including reload', async () => {
    status = { version: '1.0.0' }
    const { wrapper, router } = await mountedPage()
    await click(wrapper, 'Update Now')
    await navigate(wrapper, router, '/b')
    await wrapper.get('button[title="Refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Service restart required')
    dispose(wrapper)
    const reloaded = await mountedPage()
    expect(reloaded.wrapper.text()).toContain('Service restart required')
    expect(posts('update')).toHaveLength(1)
  })

  it.each(['update', 'rollback'] as const)('maps the full structured 409 for %s to pending restart', async operation => {
    if (operation === 'rollback') version.has_update = false
    http.post.mockRejectedValueOnce({
      status: 409, code: 409, reason: 'SYSTEM_RESTART_REQUIRED',
      message: 'an update or rollback is already installed; restart the service before another update or rollback'
    })
    const { wrapper } = await mountedPage()
    if (operation === 'update') await click(wrapper, 'Update Now')
    else await startRollback(wrapper)
    expect(wrapper.text()).toContain('Service restart required')
    expect(wrapper.text()).not.toContain('Update Failed')
    expect(wrapper.text()).not.toContain('Rollback Failed')
    expect(posts(operation)).toHaveLength(1)
    expect(posts('restart')).toHaveLength(0)
  })

  it.each(['update', 'rollback'] as const)('keeps a disconnected %s unknown through navigation/reload and only checks status', async operation => {
    if (operation === 'rollback') version.has_update = false
    http.post.mockRejectedValueOnce({ status: 0, code: 'ERR_NETWORK', message: 'connection lost' })
    const { wrapper, router } = await mountedPage()
    if (operation === 'update') await click(wrapper, 'Update Now')
    else await startRollback(wrapper)
    expect(wrapper.text()).toContain('Installation outcome unknown')
    await navigate(wrapper, router, '/b')
    await click(wrapper, 'Check status')
    expect(wrapper.text()).toContain('Installation outcome unknown')
    expect(posts(operation)).toHaveLength(1)
    dispose(wrapper)
    const reloaded = await mountedPage()
    expect(reloaded.wrapper.text()).toContain('Installation outcome unknown')
    status = { ...pending, operation }
    await click(reloaded.wrapper, 'Check status')
    expect(reloaded.wrapper.text()).toContain('Service restart required')
    expect(posts(operation)).toHaveLength(1)
    expect(posts('restart')).toHaveLength(0)
  })

  it('recovers a lost update response by a read-only GET without a second POST', async () => {
    http.post.mockImplementationOnce(async () => {
      status = { ...pending }
      throw { status: 504, message: 'gateway timeout' }
    })
    const { wrapper } = await mountedPage()
    await click(wrapper, 'Update Now')
    expect(wrapper.text()).toContain('Service restart required')
    expect(posts('update')).toHaveLength(1)
    noAutomaticMutations()
  })

  it('treats a busy operation as read-only recovery, not as an installed update', async () => {
    http.post.mockImplementationOnce(async () => {
      status = { ...idle, operation: 'rollback', in_progress: true }
      throw { status: 409, reason: 'SYSTEM_OPERATION_BUSY', message: 'busy' }
    })
    const { wrapper } = await mountedPage()
    await click(wrapper, 'Update Now')
    expect(wrapper.text()).toContain('Rolling back...')
    expect(wrapper.text()).not.toContain('Service restart required')
    expect(posts('update')).toHaveLength(1)
    noAutomaticMutations()
  })

  it('keeps unknown outcomes conservative when status checks fail or the backend is legacy', async () => {
    const { wrapper } = await mountedPage()
    http.get.mockRejectedValueOnce({ status: 0 })
    http.post.mockRejectedValueOnce({ status: 0 })
    await click(wrapper, 'Update Now')
    expect(wrapper.text()).toContain('Installation outcome unknown')
    status = { version: '1.0.0' }
    await click(wrapper, 'Check status')
    expect(wrapper.text()).toContain('Installation outcome unknown')
    expect(posts('update')).toHaveLength(1)
  })

  it.each(['update', 'rollback'] as const)('shows a real %s failure and requires read-only reconciliation before another manual attempt', async operation => {
    if (operation === 'rollback') version.has_update = false
    http.post.mockRejectedValueOnce({ status: 500, code: 500, message: 'checksum mismatch' })
    const { wrapper } = await mountedPage()
    if (operation === 'update') await click(wrapper, 'Update Now')
    else await startRollback(wrapper)
    expect(wrapper.text()).toContain(operation === 'update' ? 'Update Failed' : 'Rollback Failed')
    expect(wrapper.text()).toContain('checksum mismatch')
    expect(wrapper.text()).not.toContain('Service restart required')
    expect(posts(operation)).toHaveLength(1)
    await click(wrapper, 'Check status')
    expect(posts(operation)).toHaveLength(1)
    expect(posts('restart')).toHaveLength(0)
  })

  it('delivers a deferred rollback after the old routed component unmounts and prevents a second POST', async () => {
    version.has_update = false
    const result = deferred<{ data: UpdateResult }>()
    http.post.mockReturnValueOnce(result.promise)
    const { wrapper, router, unmounted } = await mountedPage()
    await click(wrapper, 'Version Rollback')
    await click(wrapper, 'v0.9.0')
    const confirm = button(wrapper, 'Roll back to v0.9.0')
    await Promise.all([confirm.trigger('click'), confirm.trigger('click')])
    await navigate(wrapper, router, '/b')
    expect(unmounted).toHaveBeenCalledWith('PageA')
    expect(wrapper.text()).toContain('Rolling back...')
    result.resolve({ data: { message: 'rolled back', need_restart: true } })
    await flushPromises()
    expect(wrapper.text()).toContain('Service restart required')
    expect(posts('rollback')).toHaveLength(1)
    expect(posts('rollback')[0][1]).toEqual({ version: '0.9.0' })
    expect(posts('update')).toHaveLength(0)
    expect(posts('restart')).toHaveLength(0)
  })

  it.each([
    { status: 403, code: 403, message: 'permission denied' },
    { status: 409, reason: 'SYSTEM_OPERATION_BUSY', message: 'busy' },
    { status: 500, code: 500, message: 'restart failed' }
  ])('does not claim restart success on rejection/failure ($status)', async failure => {
    status = { ...pending }
    http.post.mockRejectedValueOnce(failure)
    const { wrapper, router } = await mountedPage()
    expect(http.post).not.toHaveBeenCalled()
    await click(wrapper, 'Restart Now')
    await navigate(wrapper, router, '/b')
    expect(wrapper.text()).toContain('Restart request failed:')
    expect(wrapper.text()).toContain(failure.message)
    expect(wrapper.text()).toContain('Service restart required')
    expect(wrapper.text()).not.toContain('Restart request accepted')
    expect(posts('restart')).toHaveLength(1)
  })

  it('keeps an ambiguous restart result unknown and blocks repeated clicks', async () => {
    status = { ...pending }
    http.post.mockRejectedValueOnce({ status: 0, message: 'connection lost' })
    const { wrapper } = await mountedPage()
    await click(wrapper, 'Restart Now')
    expect(wrapper.text()).toContain('Restart outcome unknown')
    expect(button(wrapper, 'Restart Now').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).not.toContain('Restart request accepted')
    expect(posts('restart')).toHaveLength(1)
  })

  it('requires an explicit restart click and only reports acceptance after the response across navigation', async () => {
    status = { ...pending }
    const result = deferred<{ data: { message: string } }>()
    http.post.mockReturnValueOnce(result.promise)
    const { wrapper, router } = await mountedPage()
    expect(http.post).not.toHaveBeenCalled()
    const restart = button(wrapper, 'Restart Now')
    await Promise.all([restart.trigger('click'), restart.trigger('click')])
    await navigate(wrapper, router, '/b')
    expect(wrapper.text()).not.toContain('Restart request accepted')
    result.resolve({ data: { message: 'scheduled' } })
    await flushPromises()
    expect(wrapper.text()).toContain('Restart request accepted. This does not confirm the service has restarted.')
    expect(wrapper.text()).toContain('Service restart required')
    expect(posts('restart')).toHaveLength(1)
  })

  it('clears pending restart on a full reload only when the server explicitly reports idle', async () => {
    sessionStorage.setItem('system-update-recovery', 'restart_required')
    const { wrapper } = await mountedPage()
    expect(wrapper.text()).not.toContain('Service restart required')
    expect(wrapper.text()).toContain('Update Now')
    expect(http.post).not.toHaveBeenCalled()
  })

  it('does not fetch privileged status or send mutations for a non-admin', async () => {
    http.isAdmin = false
    const router = createRouter({ history: createMemoryHistory(), routes: [] })
    const wrapper = mount(VersionBadge, { global: { plugins: [createPinia(), router, createI18n({ legacy: false, locale: 'en', messages: { en } })] } })
    wrappers.push(wrapper)
    await flushPromises()
    expect(wrapper.find('button').exists()).toBe(false)
    expect(http.get).not.toHaveBeenCalled()
    expect(http.post).not.toHaveBeenCalled()
  })
})
