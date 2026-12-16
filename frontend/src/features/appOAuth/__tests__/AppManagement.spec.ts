import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import AppManagement from '../AppManagement.vue'
import { blank } from '../appForm'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41 } }) }))
vi.mock('@/components/common/NewFeatureBadge.vue', () => ({ default: { template: '<span />' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/admin/operations/SmartOpsNav.vue', () => ({ default: { template: '<nav />' } }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('@/components/common/BaseDialog.vue', () => ({
  default: { props: { show: Boolean }, template: '<section v-if="show"><slot /><slot name="footer" /></section>' }
}))
vi.mock('@/components/icons/Icon.vue', () => ({ default: { template: '<i />' } }))
afterEach(() => { vi.restoreAllMocks(); vi.resetAllMocks() })

it('creates a disabled client and clears the one-time secret when dismissed', async () => {
  api.get.mockResolvedValue({ data: [] })
  api.post.mockResolvedValue({ data: { client_secret: 'fixture-only' } })
  const page = mount(AppManagement, { props: { admin: true } })
  await flushPromises()
  expect(page.get('h1').text()).toBe('apps.title')
  expect(page.get('header p').text()).toBe('apps.adminDescription')
  expect(page.get('header').element.nextElementSibling).toBe(page.get('nav').element)
  await page.get('header button').trigger('click')
  await page.get('[name=client_id]').setValue('editor')
  await page.get('[name=name]').setValue('Editor')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/admin/oauth-apps', expect.objectContaining({
    client_id: 'editor', name: 'Editor', status: 'disabled', consent_mode: 'confirm'
  }))
  expect(page.get('code').text()).toBe('fixture-only')
  await page.get('code + button').trigger('click')
  expect(page.text()).not.toContain('fixture-only')
})

async function createActive() {
  api.get.mockResolvedValue({ data: [] })
  const page = mount(AppManagement, { props: { admin: true } })
  await flushPromises()
  await page.get('header button').trigger('click')
  await page.get('[name=client_id]').setValue('editor')
  await page.get('[name=name]').setValue('Editor')
  await page.get('[name=status]').setValue(true)
  await page.get('[name=launch_url]').setValue('https://app.example.com')
  await page.get('#redirect_uris').setValue('https://app.example.com/callback')
  return page
}

it('removes both allowed and required permissions and returns to missing scopes', async () => {
  const page = await createActive()
  await page.findAll('nav button')[1].trigger('click')
  await page.get('[aria-label="profile apps.off"]').trigger('click')
  await page.findAll('nav button')[2].trigger('click')
  await page.get('form').trigger('submit')
  expect(page.get('[role="alert"]').text()).toBe('apps.scope_required')
  expect(api.post).not.toHaveBeenCalled()
  await page.get('[aria-label="email apps.optional"]').trigger('click')
  api.post.mockResolvedValue({ data: { client_secret: 'fixture' } })
  await page.get('form').trigger('submit')
  expect(api.post).toHaveBeenCalledWith('/admin/oauth-apps', expect.objectContaining({
    allowed_scopes: ['email'], required_scopes: []
  }))
})

it('requires an allowed parent origin for embedded apps', async () => {
  const page = await createActive()
  await page.get('[data-mode=iframe]').trigger('click')
  await page.get('#allowed_parent_origins').setValue('  \n')
  await page.get('form').trigger('submit')
  expect(page.get('[role="alert"]').text()).toBe('apps.parent_origin_required')
  await page.get('#allowed_parent_origins').setValue('https://app.example.com')
  await page.get('form').trigger('submit')
  expect(page.get('[role="alert"]').text()).toBe('apps.allowed_parent_origins_help')
  await page.get('#redirect_uris').setValue('https://another.example.com/callback')
  await page.get('form').trigger('submit')
  expect(page.get('[role="alert"]').text()).toBe('apps.sameOrigin')
  await page.get('#allowed_parent_origins').setValue('https://console.example.com')
  await page.get('#redirect_uris').setValue('https://app.example.com/callback')
  api.post.mockResolvedValue({ data: { client_secret: 'fixture' } })
  await page.get('form').trigger('submit')
  expect(api.post).toHaveBeenCalledWith('/admin/oauth-apps', expect.objectContaining({
    display_mode: 'iframe', allowed_parent_origins: ['https://console.example.com']
  }))
  expect(api.post).toHaveBeenCalledTimes(1)
})

it('returns to billing when activating model access without a group', async () => {
  const page = await createActive()
  await page.findAll('nav button')[1].trigger('click')
  await page.get('[aria-label="models:read apps.required"]').trigger('click')
  await page.get('form').trigger('submit')
  expect(page.get('[role=alert]').text()).toBe('apps.chooseGroup')
  expect(api.post).not.toHaveBeenCalled()
})

it('generates a valid client ID without overwriting it on tab changes', async () => {
  api.get.mockResolvedValue({ data: [] })
  const page = mount(AppManagement, { props: { admin: true } })
  await flushPromises()
  await page.get('header button').trigger('click')
  await page.get('#oauth-client-id + button').trigger('click')
  const id = page.get<HTMLInputElement>('#oauth-client-id').element.value
  expect(id).toMatch(/^app_[0-9a-f]{20}$/)
  await page.findAll('nav button')[1].trigger('click')
  await page.findAll('nav button')[0].trigger('click')
  expect(page.get<HTMLInputElement>('#oauth-client-id').element.value).toBe(id)
  expect(page.find('#oauth-client-id + button').exists()).toBe(false)
})

it('edits an existing client without changing its ID or losing settings between tabs', async () => {
  const app = { ...blank(), client_id: 'test', name: 'Editor', allowed_scopes: ['models:read'], status: 'active',
    launch_url: 'https://example.com', redirect_uris: ['https://example.com/callback'] }
  api.get.mockResolvedValueOnce({ data: [{ app }] }).mockResolvedValueOnce({ data: [{ id: 7, name: 'Team' }] })
    .mockResolvedValueOnce({ data: { models: ['alpha'] } }).mockResolvedValue({ data: [] })
  const page = mount(AppManagement, { props: { admin: true } })
  await flushPromises()
  await page.get('[title="common.edit"]').trigger('click')
  await flushPromises()
  expect(page.get('[name=client_id]').attributes()).toHaveProperty('disabled')
  await page.findAll('nav button')[2].trigger('click')
  await page.get('select').setValue('7')
  await flushPromises()
  expect(page.get('datalist option').attributes('value')).toBe('alpha')
  await page.get('[name=model]').setValue('alpha')
  await page.get('textarea').setValue('beta')
  await page.get('form').trigger('submit')
  expect(page.get('[role=alert]').text()).toBe('apps.invalidModel')
  await page.get('textarea').setValue('alpha\nbeta')
  await page.findAll('nav button')[0].trigger('click')
  await page.get('form').trigger('submit')
  expect(api.put).toHaveBeenCalledWith('/admin/oauth-apps/test', expect.objectContaining({
    group_id: 7, default_model: 'alpha', allowed_models: ['alpha', 'beta']
  }))
})

it.each([false, true])('only sends the icon when other settings are untouched (mixed=%s)', async mixed => {
  const app = { ...blank(), client_id: 'test', name: 'Editor', icon: 'builtin:chat:#2563eb', allowed_models: [' alpha '] }
  api.get.mockResolvedValueOnce({ data: [{ app }] }).mockResolvedValue({ data: [] })
  const page = mount(AppManagement, { props: { admin: true } })
  await flushPromises()
  await page.get('[title="common.edit"]').trigger('click')
  await page.get('[title="common.remove"]').trigger('click')
  if (mixed) await page.get('[name=name]').setValue('Notes')
  expect(page.text()).toContain(mixed ? 'apps.change' : 'apps.iconSafe')
  await page.get('form').trigger('submit')
  expect(api.put).toHaveBeenCalledWith(mixed ? '/admin/oauth-apps/test' : '/admin/oauth-apps/test/icon',
    mixed ? expect.objectContaining({ name: 'Notes', icon: '' }) : { icon: '' })
})

it('shows the key suffix and revokes only the selected user grant', async () => {
  api.get.mockResolvedValueOnce({ data: [{
    id: 9, name: 'Editor', icon: 'https://example.com/icon.png', user_id: 1, scope: 'profile', key_name: 'Editor-1', key_last4: 'abcd'
  }] }).mockResolvedValueOnce({ data: [] })
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  const page = mount(AppManagement)
  await flushPromises()
  expect(page.get('h1').text()).toBe('apps.grants')
  expect(page.find('nav').exists()).toBe(false)
  expect(page.text()).toContain('****abcd')
  expect(page.get('article img').attributes('src')).toBe('https://example.com/icon.png')
  await page.get('article button').trigger('click')
  await flushPromises()
  expect(api.delete).toHaveBeenCalledWith('/user/app-grants/9')
  expect(page.find('article').exists()).toBe(false)
})
