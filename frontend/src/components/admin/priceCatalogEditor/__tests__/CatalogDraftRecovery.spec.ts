import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { createI18n } from 'vue-i18n'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import PriceCatalogView from '@/views/admin/PriceCatalogView.vue'
import zh from '@/i18n/locales/zh/console'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), edit: vi.fn(), quote: vi.fn(), reset: vi.fn() }))
vi.mock('@/api/admin/priceCatalog', () => ({ priceCatalogAPI: api }))
vi.mock('@/api/admin/settlementSettings', () => ({ settlementSettingsAPI: { get: async () => ({ currency: 'USD', usdToCnyRate: 1 }) } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 41 } }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))

const notices = 'sub2api:new-feature-notices:v1:41'
const row = {
  model: 'demo', source: 'synced', currency: 'USD', litellm_provider: 'openai',
  cache_read_input_token_cost: 0, cache_creation_input_token_cost: 0,
  input_cost_per_token: 1e-6, output_cost_per_token: 2e-6, profile: { display_name: 'Demo', status: 'active' },
}
const catalog = (revision: number, rows: unknown[]) => ({
  managed: true, status: { revision, url: '', hash: '', result: '', minutes: 0, pending_hash: '' }, rows, changes: [], reference_sources: [],
})
const leavingBlocked = () => !window.dispatchEvent(new Event('beforeunload', { cancelable: true }))
const escape = async () => {
  document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
  await flushPromises()
}

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
  localStorage.removeItem(notices)
})

async function open(latest: unknown[] = [row], version = 9, initial: unknown = row) {
  api.get.mockResolvedValueOnce(catalog(8, [initial])).mockResolvedValue(catalog(version, latest))
  api.edit.mockRejectedValueOnce({ status: 409, message: 'Catalog changed' }).mockResolvedValue({})
  const page = mount(PriceCatalogView, { global: {
    plugins: [createPinia(), createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
    stubs: { teleport: true, BenchmarkSyncCard: true, BillingSettlementPanel: true },
  } })
  await flushPromises()
  await page.get('[data-model="demo"] button').trigger('click')
  await flushPromises()
  const find = (id: string) => page.find(`[data-testid="${id}"]`)
  const field = (id: string) => (find(id).element as HTMLInputElement).value
  const save = async () => {
    await page.get('#global-price-edit').trigger('submit')
    await flushPromises()
  }
  const resume = async () => {
    await find('recover-continue').trigger('click')
    await flushPromises()
  }
  return { page, find, field, save, resume }
}

describe('catalog draft recovery', () => {
  it('stays on the route when leaving is cancelled and removes the guard on unmount', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [
      { path: '/', component: PriceCatalogView }, { path: '/next', component: { template: '<p>Next</p>' } },
    ] })
    await router.push('/')
    await router.isReady()
    api.get.mockResolvedValue(catalog(8, [row]))
    const page = mount(RouterView, { global: {
      plugins: [router, createPinia(), createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { teleport: true, BenchmarkSyncCard: true, BillingSettlementPanel: true },
    } })
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
    try {
      await flushPromises()
      await page.get('[data-model="demo"] button').trigger('click')
      await page.get('[data-testid="base-input"]').setValue('3')
      await router.push('/next')
      expect(router.currentRoute.value.path).toBe('/')
      expect(leavingBlocked()).toBe(true)
      await router.push('/next')
      expect(router.currentRoute.value.path).toBe('/next')
      expect(confirm).toHaveBeenCalledTimes(2)
      expect(leavingBlocked()).toBe(false)
    } finally {
      confirm.mockRestore()
    }
  })

  it('keeps dirty edits across Escape, cancel and close, but allows an explicit discard', async () => {
    const { page, find, field } = await open()
    expect(leavingBlocked()).toBe(false)
    await find('base-input').setValue('3')
    expect(leavingBlocked()).toBe(true)
    await escape()
    expect(find('discard-draft').exists()).toBe(true)
    await escape()
    expect(find('discard-draft').exists()).toBe(false)
    expect(field('base-input')).toBe('3')
    await find('edit-cancel').trigger('click')
    expect(find('discard-draft').exists()).toBe(true)
    await page.findAll('.modal-footer button').at(-1)!.trigger('click')
    expect(find('base-input').exists()).toBe(false)
    expect(leavingBlocked()).toBe(false)
    expect(api.edit).not.toHaveBeenCalled()
  })

  it('does not prompt on a reverted edit or a change in the quote calculator alone', async () => {
    const { page, find } = await open()
    await find('base-input').setValue('3')
    await find('base-input').setValue('1')
    await find('catalog-tab-quoteTitle').trigger('click')
    await page.findAll('#global-price-edit input[type="number"]').filter(input => input.isVisible())[0].setValue('42')
    expect(leavingBlocked()).toBe(false)
    await escape()
    expect(find('base-input').exists()).toBe(false)
  })

  it('requires a choice for conflicting prices, retains newer profile and saves only after review', async () => {
    const { page, find, field, save, resume } = await open([{ ...row, input_cost_per_token: 9e-6, profile: { display_name: 'Latest' } }])
    await find('base-input').setValue('3')
    await save()
    expect(find('recover-prices-local').text()).toContain('3')
    expect(find('recover-prices-latest').text()).toContain('9')
    expect(find('recover-continue').attributes('disabled')).toBeDefined()
    expect(page.find('#global-price-edit').exists()).toBe(false)
    const id = NEW_FEATURE_NOTICES.pricingDraftRecovery
    const badge = page.findAllComponents(NewFeatureBadge).find(item => item.props('noticeId') === id)!
    await badge.get('button').trigger('click')
    expect(JSON.parse(localStorage.getItem(notices)!)).toEqual([id])
    expect(find('recover-continue').attributes('disabled')).toBeDefined()
    await find('recover-prices-local').get('input').setValue()
    await resume()
    expect(api.edit).toHaveBeenCalledTimes(1)
    expect(field('base-input')).toBe('3')
    expect(field('profile-name')).toBe('Latest')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(9, expect.objectContaining({ input: 3, profile: { display_name: 'Latest', status: 'active' } }))
    expect(leavingBlocked()).toBe(false)
  })

  it('updates only the profile when another admin changed prices', async () => {
    const { find, field, save, resume } = await open([{ ...row, input_cost_per_token: 9e-6, currency: 'CNY' }])
    await find('catalog-tab-profileTitle').trigger('click')
    await find('profile-name').setValue('My name')
    await save()
    await resume()
    expect(find('catalog-tab-profileTitle').attributes('aria-pressed')).toBe('true')
    expect(field('base-input')).toBe('9')
    expect(field('profile-name')).toBe('My name')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(9, { model: 'demo', profile_only: true, profile: { status: 'active', display_name: 'My name' } })
  })

  it('can accept the latest profile without losing pending prices', async () => {
    const { find, field, save, resume } = await open([{ ...row, profile: { display_name: 'Latest' } }])
    await find('base-input').setValue('3')
    await find('profile-name').setValue('Local')
    await save()
    expect(find('recover-profile-local').text()).toContain('Local')
    await find('recover-profile-latest').get('input').setValue()
    await resume()
    expect(field('profile-name')).toBe('Latest')
    expect(field('base-input')).toBe('3')
    expect(leavingBlocked()).toBe(true)
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(9, expect.objectContaining({ input: 3, profile: { status: 'active', display_name: 'Latest' } }))
  })

  it('restores the currency, units and fixed price after an unrelated catalog update', async () => {
    const { find, field, save, resume } = await open()
    await find('model-price-currency').setValue('CNY')
    await find('tariff-mode').setValue('per_request')
    await find('tariff-per_request').setValue('0.35')
    await find('tariff-unit').setValue('second')
    await save()
    expect(find('recover-prices-local').text()).toContain('0.35')
    expect(find('recover-continue').attributes('disabled')).toBeUndefined()
    await resume()
    expect(field('model-price-currency')).toBe('CNY')
    expect(field('tariff-per_request')).toBe('0.35')
    expect(field('tariff-unit')).toBe('second')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(9, expect.objectContaining({
      currency: 'CNY', tariff: { mode: 'per_request', per_request: 0.35, unit: 'second' },
    }))
  })

  it('does not confuse deleting the profile with leaving it untouched', async () => {
    const { find, save, resume } = await open([{ ...row, profile: { display_name: 'Updated' } }])
    await find('clear-profile').trigger('click')
    await save()
    expect(find('recover-profile-latest').text()).toContain('Updated')
    await find('recover-profile-local').get('input').setValue()
    await resume()
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(9, { model: 'demo', profile_only: true, clear_profile: true })
  })

  it('does not keep a price override when the latest price is selected', async () => {
    const { find, field, save, resume } = await open([{ ...row, input_cost_per_token: 9e-6 }])
    await find('base-input').setValue('3')
    await find('profile-name').setValue('Local')
    await save()
    await find('recover-prices-latest').get('input').setValue()
    await resume()
    expect(field('base-input')).toBe('9')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(9, { model: 'demo', profile_only: true, profile: { status: 'active', display_name: 'Local' } })
  })

  it('checks a duplicate model ID before sending a write, including a case-only difference', async () => {
    const { find, page, save, field, resume } = await open()
    await find('edit-cancel').trigger('click')
    await page.findAll('button').find(button => button.text() === zh.priceCatalog.add)!.trigger('click')
    await find('catalog-model-id').setValue('DEMO')
    await find('base-input').setValue('8')
    expect(find('duplicate-model').exists()).toBe(true)
    await save()
    expect(api.edit).not.toHaveBeenCalled()
    expect(find('recover-continue').attributes('disabled')).toBeDefined()
    await escape()
    expect(field('catalog-model-id')).toBe('DEMO')
    await save()
    await find('recover-prices-local').get('input').setValue()
    await resume()
    expect(find('catalog-model-id').exists()).toBe(false)
    expect(field('base-input')).toBe('8')
    expect(field('profile-name')).toBe('Demo')
    expect(api.edit).not.toHaveBeenCalled()
    api.edit.mockReset().mockResolvedValue({})
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(8, expect.objectContaining({ model: 'demo', input: 8 }))
  })

  it('keeps edits when the conflict refresh itself fails', async () => {
    const { find, save, field } = await open()
    await find('base-output').setValue('7')
    api.get.mockRejectedValueOnce(new Error('offline'))
    await save()
    expect(field('base-output')).toBe('7')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(8, expect.objectContaining({ output: 7 }))
  })

  it('blocks close and duplicate submits while saving', async () => {
    const { find, save, field } = await open()
    let finish!: () => void
    api.edit.mockReset().mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve }))
    await find('base-output').setValue('7')
    await save()
    await escape()
    await save()
    expect(api.edit).toHaveBeenCalledTimes(1)
    expect(field('base-output')).toBe('7')
    expect(find('discard-draft').exists()).toBe(false)
    finish()
    await flushPromises()
    expect(find('base-output').exists()).toBe(false)
  })

  it('ignores runtime rule IDs when comparing an unchanged tariff', async () => {
    const tariff = { mode: 'rules', timezone: 'UTC', rules: {
      tiers: [{ name: 'Long', when: [{ field: 'context', op: 'gt', value: 1000 }], prices: { input: 2 } }],
    } }
    const initial = { ...row, tariff }
    const { find, save, field, resume } = await open([initial], 9, initial)
    await find('base-input').setValue('3')
    await save()
    expect(find('recover-continue').attributes('disabled')).toBeUndefined()
    expect(find('recover-prices-local').text()).not.toContain('Long')
    await resume()
    expect(field('base-input')).toBe('3')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(9, expect.objectContaining({ input: 3, tariff }))
  })

  it('shows readable rule changes and retains a zero media rate across another conflict', async () => {
    const tariff = { mode: 'rules', timezone: 'UTC', image_output: 0, rules: { min_charge: 0.1 } }
    const initial = { ...row, tariff }
    const latest = { ...row, tariff: { ...tariff, rules: { min_charge: 0.2 } } }
    const { find, save, field, resume } = await open([latest], 9, initial)
    await find('base-input').setValue('3')
    await save()
    expect(find('recover-prices-local').text()).toContain('0.1 USD')
    expect(find('recover-prices-latest').text()).toContain('0.2 USD')
    await find('recover-prices-local').get('input').setValue()
    await resume()
    api.get.mockResolvedValue(catalog(10, [{ ...latest, output_cost_per_token: 10e-6 }]))
    api.edit.mockRejectedValueOnce({ status: 409 })
    await save()
    expect(find('recover-continue').attributes('disabled')).toBeDefined()
    await find('recover-prices-local').get('input').setValue()
    await resume()
    expect(field('base-input')).toBe('3')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(10, expect.objectContaining({ input: 3, tariff }))
  })

  it('keeps the form ready for retry when the revision did not change', async () => {
    const { find, field, save } = await open([row], 8)
    await find('base-input').setValue('3')
    await save()
    expect(find('recover-continue').exists()).toBe(false)
    expect(field('base-input')).toBe('3')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(8, expect.objectContaining({ input: 3 }))
  })

  it('requires confirmation to recreate a removed model and never sends a second write on its own', async () => {
    const { find, field, save, resume } = await open([])
    await find('profile-name').setValue('My model')
    await save()
    expect(find('recover-removed').exists()).toBe(true)
    await resume()
    expect(api.edit).toHaveBeenCalledTimes(1)
    expect(field('catalog-model-id')).toBe('demo')
    expect(field('profile-name')).toBe('My model')
    await save()
    expect(api.edit).toHaveBeenLastCalledWith(9, expect.objectContaining({ input: 1, model: 'demo', currency: 'USD' }))
  })
})
