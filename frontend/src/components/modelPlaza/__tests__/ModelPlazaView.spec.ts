import { afterEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/dashboard'
import ModelPlazaView from '@/views/ModelPlazaView.vue'
import ModelPlazaContent from '../ModelPlazaContent.vue'

enableAutoUnmount(afterEach)
const { getModelPlaza, fetchPublicSettings } = vi.hoisted(() => ({
  getModelPlaza: vi.fn(),
  fetchPublicSettings: vi.fn()
}))
const app = reactive({ cachedPublicSettings: {} as { model_plaza_mode?: string }, fetchPublicSettings })
const route = reactive<{ query: Record<string, string>; hash: string }>({ query: { embedded: '' }, hash: '' })
const auth = reactive({ isAuthenticated: false })

vi.mock('@/api/modelPlaza', () => ({ getModelPlaza }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
const router = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn() }))
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => router }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<section><slot /></section>' } }))
vi.mock('@/components/modelPlaza/PlazaNavBar.vue', () => ({ default: { template: '<nav />' } }))
vi.mock('@/components/modelPlaza/PlazaCatalog.vue', () => ({ __esModule: true, default: { template: '<div data-catalog />' } }))
vi.mock('@/components/modelPlaza/PlazaGroupSection.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/components/modelPlaza/PlazaFilterBar.vue', () => ({ default: { template: '<div data-classic />' } }))

describe('ModelPlazaView', () => {
  it('keeps the page state in the address and only adds a history step when a model opens', async () => {
    route.query = { embedded: '1', ref: 'x', group: '3', sort: 'name' }
    getModelPlaza.mockResolvedValueOnce({ mode: 'v2', groups: [], description: '' })
    const wrapper = mount(ModelPlazaView, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })]
    } })
    await flushPromises()
    const content = wrapper.getComponent(ModelPlazaContent)
    expect(content.props('query')).toEqual({ group: '3', sort: 'name' })
    content.vm.$emit('update:query', { group: '4' })
    expect(router.replace).toHaveBeenLastCalledWith({ query: { embedded: '1', ref: 'x', group: '4' }, hash: '' })
    content.vm.$emit('update:query', { model: 'openai/a' })
    expect(router.push).toHaveBeenLastCalledWith({ query: { embedded: '1', ref: 'x', model: 'openai/a' }, hash: '' })
    route.query = { embedded: '1', model: 'openai/a' }
    content.vm.$emit('update:query', { model: 'openai/a', tab: 'usage' })
    content.vm.$emit('update:query', {})
    expect(router.push).toHaveBeenCalledTimes(1)
    expect(router.replace).toHaveBeenLastCalledWith({ query: { embedded: '1' }, hash: '' })
    route.query = { embedded: '' }
  })

  it('prefers the mode returned with the data over stale public settings', async () => {
    app.cachedPublicSettings = { model_plaza_mode: 'v1' }
    getModelPlaza.mockResolvedValueOnce({ mode: 'v2', groups: [], description: '' })
    const wrapper = mount(ModelPlazaView, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })]
    } })
    await flushPromises()
    expect(wrapper.find('[data-catalog]').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('官方')
  })

  it.each([
    { embedded: '', login: false, inApp: false },
    { embedded: '1', login: false, inApp: false },
    { embedded: '1', login: true, inApp: true }
  ])('shares the site mode across layouts ($embedded / $login)', async ({ embedded, login, inApp }) => {
    route.query.embedded = embedded
    auth.isAuthenticated = login
    app.cachedPublicSettings = {}
    getModelPlaza.mockReset().mockResolvedValue({
      groups: [{ id: 1, platform: 'openai', name: 'Empty', rate_multiplier: 1, models: [] }],
      description: '**Notice**<script>alert(1)</script>'
    })
    const wrapper = mount(ModelPlazaView, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })]
    } })
    await flushPromises()
    expect(wrapper.getComponent(ModelPlazaContent).props('embedded')).toBe(inApp)
    expect(wrapper.find('nav').exists()).toBe(!inApp)
    expect(wrapper.find('[data-classic]').exists()).toBe(true)
    expect(wrapper.text()).toContain('官方参考价')

    app.cachedPublicSettings.model_plaza_mode = 'v2'
    await flushPromises()
    expect(wrapper.find('[data-catalog]').exists()).toBe(true)
    expect(wrapper.find('[data-classic]').exists()).toBe(false)
    expect(wrapper.find('h1').exists()).toBe(!inApp)
    expect(wrapper.text()).not.toContain('官方')
    expect(wrapper.text()).toContain('共 0 个模型，覆盖 0 个分组')
    expect(wrapper.get('strong').text()).toBe('Notice')
    expect(wrapper.find('script').exists()).toBe(false)

    app.cachedPublicSettings.model_plaza_mode = 'v3'
    await flushPromises()
    expect(wrapper.find('[data-classic]').exists()).toBe(true)
    expect(getModelPlaza).toHaveBeenCalledTimes(1)
  })
})
