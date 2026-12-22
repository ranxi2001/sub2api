import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { appAuthorizationRedirect, appRequest, embeddedRequest } from '@/utils/embedded-url'
import AppAuthorization from '../AppAuthorization.vue'
import AppOAuthView from '../AppOAuthView.vue'
import { reactive } from 'vue'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('vue-router', () => ({ useRoute: () => route }))
vi.mock('../AppManagement.vue', () => ({ default: { template: '<div />' } }))

const app = {
  name: 'Editor', client_id: 'editor', launch_url: 'https://app.example/start',
  allowed_parent_origins: [window.location.origin], display_mode: 'iframe' as const,
  redirect_uris: ['https://app.example/callback']
}
const request = {
  client_id: 'editor', response_type: 'code', scope: 'profile', state: 'x',
  redirect_uri: app.redirect_uris[0], code_challenge_method: 'S256', code_challenge: 'a'.repeat(43)
}
const route = reactive({ name: 'AppOAuthAuthorize', fullPath: '/app-oauth/authorize?state=x', query: request })
function message(source: Window, origin = 'https://app.example', req = request) {
  return new MessageEvent('message', { source, origin, data: { type: 'app.oauth.start', request: req } })
}
describe('embedded OAuth', () => {
  it('only carries a local authorization transaction through registration', () => {
    const path = '/app-oauth/authorize?' + new URLSearchParams(request)
    expect(appAuthorizationRedirect(path)).toBe(path)
    expect(appAuthorizationRedirect('//other.example' + path)).toBeUndefined()
    expect(appAuthorizationRedirect('/login?redirect=' + path)).toBeUndefined()
  })
  beforeEach(() => {
    vi.resetAllMocks()
    api.get.mockResolvedValue({ data: app })
  })
  it('offers the exact launch URL on a window card without embedding it', async () => {
    api.get.mockResolvedValueOnce({ data: { ...app, display_mode: 'window', allowed_parent_origins: [] } })
    const wrapper = mount(AppAuthorization, { props: { client: 'editor' } })
    expect(wrapper.get('[role=status]').text()).toBe('apps.loading')
    await flushPromises()
    expect(wrapper.get('h1').text()).toBe(app.name)
    expect(wrapper.get('a').attributes()).toMatchObject({ href: app.launch_url, target: '_blank', rel: 'noopener noreferrer' })
    expect(wrapper.find('iframe').exists()).toBe(false)
    wrapper.unmount()
  })
  it.each([
    [{ ...app, allowed_parent_origins: [] }, 'embedError'],
    [{ ...app, client_id: 'other' }, 'app_not_found'],
    [null, 'app_disabled'], [null, 'app_not_found'], [null, 'requestError']
  ] as const)('reports configuration or request failures (%s, %s)', async (data, reason) => {
    if (data) api.get.mockResolvedValueOnce({ data })
    else api.get.mockRejectedValueOnce(reason === 'requestError' ? new Error('offline') : { reason })
    const wrapper = mount(AppAuthorization, { props: { client: 'editor' } })
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe(`apps.${reason}`)
    expect(wrapper.find('iframe').exists()).toBe(false)
    wrapper.unmount()
  })
  it.each([false, true])('expires only the active frame wait (callback=%s)', async callback => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    api.get.mockResolvedValueOnce({ data: { ...app, allowed_parent_origins: [window.location.origin + '/'] } })
    const wrapper = mount(AppAuthorization, { props: { client: 'editor' }, attachTo: document.body })
    try {
      await flushPromises()
      const source = (wrapper.get('iframe').element as HTMLIFrameElement).contentWindow!
      expect(wrapper.get('[role=status]').text()).toBe('apps.connecting')
      if (callback) {
        api.post.mockResolvedValueOnce({ data: { request_id: 'r', scope: 'profile', needs_confirmation: true } })
          .mockResolvedValueOnce({ data: { callback_url: `${request.redirect_uri}?state=x&code=ok` } })
        window.dispatchEvent(message(source))
        await flushPromises()
        await vi.advanceTimersByTimeAsync(30000)
        await wrapper.get('button.btn-primary').trigger('click')
        await flushPromises()
        expect(wrapper.get('[role=status]').text()).toBe('apps.entering')
      }
      await vi.advanceTimersByTimeAsync(14999)
      expect(wrapper.find('iframe').exists()).toBe(true)
      await vi.advanceTimersByTimeAsync(1)
      expect(wrapper.get('[role=alert]').text()).toBe('apps.launchTimeout')
      expect(wrapper.find('iframe').exists()).toBe(false)
      expect(wrapper.get('a').attributes('href')).toBe(app.launch_url)
      const reload = vi.fn()
      vi.stubGlobal('window', { location: { reload } })
      try {
        wrapper.get<HTMLButtonElement>('button').element.click()
        expect(reload).toHaveBeenCalledOnce()
      } finally {
        vi.unstubAllGlobals()
      }
      window.dispatchEvent(message(source))
      expect(api.post).toHaveBeenCalledTimes(callback ? 2 : 0)
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })
  it.each(['ready', 'failed'])('waits for the current app to report %s', async result => {
    const wrapper = mount(AppAuthorization, { props: { client: 'editor' }, attachTo: document.body })
    await flushPromises()
    const frame = wrapper.get<HTMLIFrameElement>('iframe')
    const source = frame.element.contentWindow!
    const origin = 'https://app.example'
    api.post.mockResolvedValueOnce({ data: { request_id: 'r', needs_confirmation: false } })
      .mockResolvedValueOnce({ data: { callback_url: `${request.redirect_uri}?state=x&code=ok` } })
    window.dispatchEvent(new MessageEvent('message', { source, origin,
      data: { type: 'app.oauth.start', request, wait_for_ready: true } }))
    await flushPromises()
    await frame.trigger('load')
    const data = { type: 'app.oauth.ready', client_id: 'editor', state: 'x' }
    for (const invalid of [{ source: window }, { origin: 'https://other.example' },
      { data: { ...data, state: 'old' } }, { data: { ...data, client_id: 'other' } }]) {
      window.dispatchEvent(new MessageEvent('message', { source: frame.element.contentWindow, origin, data, ...invalid }))
    }
    await flushPromises()
    expect(wrapper.get('[role=status]').text()).toBe('apps.entering')
    expect(frame.isVisible()).toBe(false)
    window.dispatchEvent(new MessageEvent('message', { source: frame.element.contentWindow, origin, data: { ...data, type: `app.oauth.${result}` } }))
    await flushPromises()
    if (result === 'ready') expect(frame.isVisible()).toBe(true)
    else expect(wrapper.get('[role=alert]').text()).toBe('apps.startupFailed')
    wrapper.unmount()
  })
  it('discards stale previews on query changes and clears consent across tabs', async () => {
    let resolvePreview!: (value: unknown) => void
    const delayed = new Promise(resolve => { resolvePreview = resolve })
    api.post.mockReturnValueOnce(delayed).mockResolvedValueOnce({
      data: { request_id: 'new', scope: 'profile', needs_confirmation: true, name: 'New preview', icon: 'https://example.com/notes.png' }
    })
    const wrapper = mount(AppOAuthView, { global: { mocks: { $t: (key: string) => key } } })
    route.query = { ...request, state: 'y' }
    route.fullPath = '/app-oauth/authorize?state=y'
    await flushPromises()
    resolvePreview({ data: { request_id: 'old', needs_confirmation: false } })
    await flushPromises()
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('New preview')
    expect(wrapper.get('img').attributes('src')).toBe('https://example.com/notes.png')
    window.dispatchEvent(new StorageEvent('storage', { key: 'auth_user', newValue: '{"id":2}' }))
    await flushPromises()
    expect(wrapper.text()).not.toContain('New preview')
    wrapper.unmount()
  })
  it('shows a group-specific failure when the subscription is unavailable', async () => {
    api.post.mockRejectedValueOnce({ reason: 'group_unavailable' })
    const wrapper = mount(AppAuthorization)
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toBe('apps.group_unavailable')
    wrapper.unmount()
  })
  it('rejects mismatched windows, origins, clients, callback paths and extra identity fields', () => {
    expect(embeddedRequest(message(window), window, app)).toEqual(request)
    expect(embeddedRequest(message(window), window, {
      ...app,
      allowed_parent_origins: [window.location.origin.replace(window.location.hostname, window.location.hostname.toUpperCase()) + '/']
    })).toEqual(request)
    expect(embeddedRequest(message(window), window, {
      ...app, launch_url: 'not a URL'
    })).toBeUndefined()
    expect(embeddedRequest(message(window), null, app)).toBeUndefined()
    expect(embeddedRequest(message(window), {} as Window, app)).toBeUndefined()
    expect(embeddedRequest(message(window, 'https://else.example'), window, app)).toBeUndefined()
    expect(embeddedRequest(message(window), window, { ...app, client_id: 'other' })).toBeUndefined()
    expect(embeddedRequest(message(window), window, { ...app, allowed_parent_origins: [] })).toBeUndefined()
    expect(embeddedRequest(message(window), window, { ...app, redirect_uris: [] })).toBeUndefined()
    expect(appRequest({ ...request, user_id: 2 })).toBeUndefined()
    expect(appRequest({ ...request, state: ['a', 'b'] })).toBeUndefined()
  })
  it.each([[true, true], [true, false], [false, true]])('handles confirmation=%s approval=%s and unloads on account change', async (confirm, approved) => {
    const wrapper = mount(AppAuthorization, { props: { client: app.client_id }, attachTo: document.body })
    await flushPromises()
    const frame = wrapper.get('iframe').element as HTMLIFrameElement
    expect(frame.src).toBe(app.launch_url)
    expect(wrapper.get('iframe').isVisible()).toBe(false)
    const target = `${request.redirect_uri}?state=x&${approved ? 'code=example' : 'error=access_denied'}`
    api.post.mockResolvedValueOnce({ data: { request_id: 'r', scope: 'profile', needs_confirmation: confirm } })
      .mockResolvedValueOnce({ data: { callback_url: target } })
    window.dispatchEvent(message(frame.contentWindow!))
    await flushPromises()
    if (confirm) {
      expect(api.post).toHaveBeenCalledTimes(1)
      await wrapper.get(approved ? 'button.btn-primary' : 'button.btn-secondary').trigger('click')
      await flushPromises()
    }
    expect(api.post).toHaveBeenLastCalledWith('/app-oauth/decision', { request_id: 'r', approved })
    expect(frame.src).toBe(target)
    await wrapper.get('iframe').trigger('load')
    expect(wrapper.get('iframe').isVisible()).toBe(true)
    window.dispatchEvent(new StorageEvent('storage', { key: 'auth_user', newValue: '{"id":2}' }))
    await flushPromises()
    expect(wrapper.find('iframe').exists()).toBe(false)
    wrapper.unmount()
  })
})
