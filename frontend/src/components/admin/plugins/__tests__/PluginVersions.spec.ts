import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PluginVersions from '../PluginVersions.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useNewFeatureNoticeStore } from '@/stores/newFeatureNotices'

enableAutoUnmount(afterEach)

const { listVersions } = vi.hoisted(() => ({ listVersions: vi.fn() }))

vi.mock('@/api/admin', () => ({ adminAPI: { plugins: { listVersions } } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41 } }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string) => key }),
}))

const plugin = { id: 7, name: 'Test Transport', state: 'disabled' as const, bindings: [] }
const installedDate = '2026-01-01T12:00:00Z'
const current = { id: 0, version: '2.0.0', installed_at: installedDate, signature_status: 'trusted', current: true }
const previous = { id: 9, version: '1.0.0', installed_at: installedDate, signature_status: 'unsigned', current: false }

function mountVersions(state: 'disabled' | 'starting' | 'enabled' = 'disabled') {
  const rollback = vi.fn().mockResolvedValue(true)
  const wrapper = mount(PluginVersions, {
    props: { plugin: { ...plugin, state }, busy: false, rollback },
    global: {
      stubs: {
        BaseDialog: {
          props: ['show'],
          template: '<section v-if="show" role="dialog"><slot/><slot name="footer"/></section>',
        },
      },
    },
  })
  const button = (key: string) => wrapper.findAll('button').find(item => item.text() === `admin.plugins.${key}`)
  return { wrapper, rollback, button }
}

describe('plugin version history', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    setActivePinia(createPinia())
    listVersions.mockResolvedValue([current, previous])
  })

  it('loads the retained package and submits only after explicit confirmation', async () => {
    const { wrapper, rollback, button } = mountVersions()
    await button('versions')!.trigger('click')
    await flushPromises()
    expect(listVersions).toHaveBeenCalledWith(7)
    expect(wrapper.get('[role="dialog"]').text()).toContain('2.0.0')
    expect(wrapper.get('[role="dialog"]').text()).toContain('1.0.0')
    await button('rollback')!.trigger('click')
    expect(rollback).not.toHaveBeenCalled()
    await button('confirmRollbackAction')!.trigger('click')
    await flushPromises()
    expect(rollback).toHaveBeenCalledTimes(1)
    expect(rollback).toHaveBeenCalledWith(7, 9)
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
  })

  it.each(['starting', 'enabled'] as const)('shows history but disables rollback when %s', async (state) => {
    const { wrapper, rollback, button } = mountVersions(state)
    await button('versions')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="dialog"]').text()).toContain('admin.plugins.rollbackRequiresDisabled')
    expect(button('rollback')!.attributes('disabled')).toBeDefined()
    expect(rollback).not.toHaveBeenCalled()
  })

  it('shows the empty history state for installations without a retained package', async () => {
    listVersions.mockResolvedValueOnce([current])
    const { wrapper, button } = mountVersions()
    await button('versions')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="dialog"]').text()).toContain('admin.plugins.noVersionHistory')
    expect(button('rollback')).toBeUndefined()
  })

  it('dismisses the new notice across all rows and preserves its own ID on reload', async () => {
    const store = useNewFeatureNoticeStore()
    store.dismiss(41, NEW_FEATURE_NOTICES.rollingRestart)
    const { wrapper } = mountVersions()
    const other = mountVersions().wrapper
    const badge = '[data-testid="new-feature-badge"]'
    expect(other.find(badge).exists()).toBe(true)
    await wrapper.get(badge).trigger('click')
    expect(other.find(badge).exists()).toBe(false)
    setActivePinia(createPinia())
    expect(mountVersions().wrapper.find(badge).exists()).toBe(false)
    const reloaded = useNewFeatureNoticeStore()
    expect(reloaded.isDismissed(41, NEW_FEATURE_NOTICES.rollingRestart)).toBe(true)
    expect(reloaded.isDismissed(41, 'future-plugin-feature')).toBe(false)
  })
})
