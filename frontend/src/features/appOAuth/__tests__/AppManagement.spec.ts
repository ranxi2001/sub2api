import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import AppManagement from '../AppManagement.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: api }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('@/components/common/BaseDialog.vue', () => ({
  default: { props: ['show'], template: '<section v-if="show"><slot /></section>' }
}))
vi.mock('@/components/icons/Icon.vue', () => ({ default: { template: '<i />' } }))
afterEach(() => { vi.restoreAllMocks(); vi.resetAllMocks() })

it('creates a disabled client and clears the one-time secret when dismissed', async () => {
  api.get.mockResolvedValue({ data: [] })
  api.post.mockResolvedValue({ data: { client_secret: 'fixture-only' } })
  const page = mount(AppManagement, { props: { admin: true } })
  await flushPromises()
  await page.get('header button').trigger('click')
  const inputs = page.findAll('form input')
  await inputs[0].setValue('editor')
  await inputs[1].setValue('Editor')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(api.post).toHaveBeenCalledWith('/admin/oauth-apps', expect.objectContaining({
    client_id: 'editor', name: 'Editor', status: 'disabled', consent_mode: 'confirm'
  }))
  expect(page.get('code').text()).toBe('fixture-only')
  await page.get('code + button').trigger('click')
  expect(page.text()).not.toContain('fixture-only')
})

it('shows the key suffix and revokes only the selected user grant', async () => {
  api.get.mockResolvedValueOnce({ data: [{
    id: 9, name: 'Editor', user_id: 1, scope: 'profile', key_name: 'Editor-1', key_last4: 'abcd'
  }] }).mockResolvedValueOnce({ data: [] })
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  const page = mount(AppManagement)
  await flushPromises()
  expect(page.text()).toContain('****abcd')
  await page.get('article button').trigger('click')
  await flushPromises()
  expect(api.delete).toHaveBeenCalledWith('/user/app-grants/9')
  expect(page.find('article').exists()).toBe(false)
})
