import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia } from 'pinia'
import { createI18n } from 'vue-i18n'
import { flushPromises, mount } from '@vue/test-utils'
import type { AdminGroup } from '@/types'
import zh from '@/i18n/locales/zh'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import GroupPriceModes from '../GroupPriceModes.vue'
import GroupPricePanel from '../GroupPricePanel.vue'

const api = vi.hoisted(() => ({ getAllIncludingInactive: vi.fn(), getById: vi.fn(), update: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: api } }))
function mountPanel(userId = 9) {
  return mount(GroupPricePanel, {
    props: { userId, currency: 'CNY' },
    global: {
      plugins: [createPinia(), createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { teleport: true, transition: false }
    }
  })
}

const model = 'gpt-image-2'
const row = (id: number) => `[data-testid="group-rate-${id}"]`
const mode = (name: string) => `[data-testid="rate-mode-${name}"]`
const field = (name: string) => `[data-testid="rate-field-${name}"]`
const save = '[data-testid="save-group-prices"]'
let groups: AdminGroup[]

async function open() {
  const w = mountPanel()
  await w.get('[data-testid="group-pricing"]').trigger('click')
  await flushPromises()
  return w
}

beforeEach(() => {
  localStorage.clear()
  vi.resetAllMocks()
  groups = [1,2,3].map(id => ({
    id, name: `Line ${id}`, platform:'openai', rate_multiplier:0.1, status:'active',
    allow_image_generation:true, model_pricing: id === 2 ? [] : [{
      platform:'openai', models: [id === 1 ? model : 'gpt-image-*'],
      billing_mode:'token', input_price:1e-6, output_price:8e-6,
    }]
  } as AdminGroup))
  api.getAllIncludingInactive.mockImplementation(async () => structuredClone(groups))
  api.getById.mockImplementation(async (id:number) => structuredClone(groups[id-1]))
  api.update.mockImplementation(async (id: number, patch: Partial<AdminGroup>) => {
    groups[id-1] = { ...groups[id-1], ...JSON.parse(JSON.stringify(patch)) }
    return structuredClone(groups[id-1])
  })
})

describe('group pricing from the group list', () => {
  it('edits the same model for two groups without sending unrelated fields and reads both back', async () => {
    const w = await open()
    expect(w.get(row(1)).text()).toContain('Token')
    await w.get(field('input_price')).setValue('3')
    await w.get(row(2)).trigger('click')
    await w.get(mode('image')).trigger('click')
    expect(w.get(save).attributes('disabled')).toBeDefined()
    await w.get(field('image')).setValue('0.2')
    expect(w.text()).toContain('0.02')
    await w.get(save).trigger('click')
    await w.get('[data-testid="confirm-group-prices"]').trigger('click')
    await flushPromises()
    expect(api.update).toHaveBeenCalledTimes(2)
    expect(api.update).toHaveBeenCalledWith(1, {model_pricing:[expect.objectContaining({
      models:[model], billing_mode:'token', input_price:3e-6, output_price:8e-6
    })]})
    expect(api.update).toHaveBeenCalledWith(2, {model_pricing:[expect.objectContaining({
      models:[model], billing_mode:'image', per_request_price:0.2
    })]})
    expect(w.emitted('saved')).toHaveLength(1)
    w.unmount()
    const again = await open()
    await again.get(row(1)).trigger('click')
    expect((again.get(field('input_price')).element as HTMLInputElement).value).toBe('3')
    await again.get(row(2)).trigger('click')
    expect((again.get(field('image')).element as HTMLInputElement).value).toBe('0.2')
    again.unmount()
  })

  it('retains failed drafts, skips stale data, and does not submit a saved group twice', async () => {
    const w = await open()
    await w.get(field('output_price')).setValue('0')
    await w.get(row(2)).trigger('click')
    await w.get(mode('per_request')).trigger('click')
    await w.get(field('per_request')).setValue('2')
    groups[1].model_pricing = structuredClone(groups[0].model_pricing)
    await w.get(save).trigger('click')
    await w.get('[data-testid="confirm-group-prices"]').trigger('click')
    await flushPromises()
    expect(api.update).toHaveBeenCalledTimes(1)
    expect(w.get(row(2)).text()).toContain('冲突')
    expect((w.get(field('per_request')).element as HTMLInputElement).value).toBe('2')
    await w.get(save).trigger('click')
    await flushPromises()
    expect(api.update).toHaveBeenCalledTimes(1)
    w.unmount()
  })

  it('keeps the full editor available for rules matching multiple models', async () => {
    const w = await open()
    await w.get(row(3)).trigger('click')
    expect(w.text()).toContain('gpt-image-*')
    expect(w.find(field('input_price')).exists()).toBe(false)
    await w.get('[data-testid="group-full-edit"]').trigger('click')
    await flushPromises()
    expect(w.emitted('edit')?.[0]?.[0]).toMatchObject({id:3})
    expect(api.update).not.toHaveBeenCalled()
    w.unmount()
  })

  it('retries only the failed group after a partial save and keeps the untouched card', async () => {
    const w = await open()
    await w.get(field('output_price')).setValue('20')
    await w.get(row(2)).trigger('click')
    await w.get(mode('video')).trigger('click')
    await w.get(field('video')).setValue('0.15')
    api.update.mockRejectedValueOnce(new Error('offline'))
    await w.get(save).trigger('click')
    await w.get('[data-testid="confirm-group-prices"]').trigger('click')
    await flushPromises()
    expect(w.get(row(1)).text()).toContain('保存失败')
    expect((w.get(field('output_price')).element as HTMLInputElement).value).toBe('20')
    expect(w.get(row(2)).text()).toContain('每秒 0.15')
    expect(groups[1].model_pricing[0]).toMatchObject({billing_mode:'video',per_request_price:0.15})
    await w.get(save).trigger('click')
    await flushPromises()
    expect(api.update.mock.calls.map(([id]) => id)).toEqual([1,2,1])
    expect(groups[0].model_pricing[0].input_price).toEqual(1e-6)
    expect(groups[0].model_pricing[0].output_price).toEqual(2e-5)
    w.unmount()
  })

  it('reveals filtered errors and reloads a conflicting price only on demand', async () => {
    const w = await open()
    await w.get(field('input_price')).setValue('3')
    await w.get('input[type="search"]').setValue('Line 2')
    expect(w.find(row(1)).exists()).toBe(false)
    groups[0].model_pricing[0].input_price = 4e-6
    await w.get(save).trigger('click')
    await w.get('[data-testid="confirm-group-prices"]').trigger('click')
    await flushPromises()
    expect(w.get(row(1)).text()).toContain('冲突')
    expect(api.update).not.toHaveBeenCalled()
    await w.get(field('input_price')).setValue('5')
    expect(w.get(save).attributes('disabled')).toBeDefined()
    await w.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect((w.get(field('input_price')).element as HTMLInputElement).value).toBe('4')
    expect(w.get(save).attributes('disabled')).toBeDefined()
    w.unmount()
  })

  it('shows every affected group including filtered edits, and undoes one without writing it', async () => {
    const w = await open()
    await w.get(field('input_price')).setValue('3')
    await w.get(row(2)).trigger('click')
    await w.get(mode('image')).trigger('click')
    await w.get(field('image')).setValue('0.2')
    await w.get('input[type="search"]').setValue('Line 2')
    expect(w.text()).toContain('筛选外 1')
    await w.get(save).trigger('click')
    expect(api.getById).not.toHaveBeenCalled()
    expect(api.update).not.toHaveBeenCalled()
    const preview = w.get('[data-testid="price-review-1"]')
    expect(preview.text()).toContain('Line 1')
    expect(preview.text()).toContain('筛选外')
    expect(preview.text()).toContain('CNY 0.1')
    expect(preview.text()).toContain('CNY 0.3')
    expect(preview.text()).not.toContain('输出')
    const added = w.get('[data-testid="price-review-2"]')
    expect(added.text()).toContain('按张')
    expect(added.text()).toContain('CNY 0.02')
    expect(w.get('[data-testid="price-review"]').text()).toContain(model)
    await preview.get('[data-review-undo]').trigger('click')
    expect(w.find('[data-testid="price-review-1"]').exists()).toBe(false)
    await w.get('[data-testid="confirm-group-prices"]').trigger('click')
    await flushPromises()
    expect(api.update.mock.calls.map(([id]) => id)).toEqual([2])
    expect(groups[0].model_pricing[0].input_price).toBe(1e-6)
    w.unmount()
  })

  it('distinguishes inherited fields and explicit zero, and returns to the hidden row for editing', async () => {
    const w = await open()
    await w.get(field('output_price')).setValue('0')
    await w.get(field('input_price')).setValue('')
    await w.get('input[type="search"]').setValue('Line 2')
    await w.get(save).trigger('click')
    const preview = w.get('[data-testid="price-review-1"]')
    expect(preview.text()).toContain('沿用基础价')
    expect(preview.text()).toContain('CNY 0')
    await preview.get('[data-review-edit]').trigger('click')
    expect(w.get(row(1)).attributes('aria-pressed')).toBe('true')
    expect((w.get(field('output_price')).element as HTMLInputElement).value).toBe('0')
    await w.get(save).trigger('click')
    await w.get('[data-testid="confirm-group-prices"]').trigger('click')
    await flushPromises()
    expect(groups[0].model_pricing[0]).toMatchObject({input_price:null, output_price:0})
    w.unmount()
  })

  it('makes replacing an existing method and removing a group override explicit, with a way back', async () => {
    const w = await open()
    await w.get(mode('per_request')).trigger('click')
    await w.get(field('per_request')).setValue('0.4')
    await w.get(save).trigger('click')
    expect(w.get('[data-testid="price-review-1"]').text()).toContain('按 Token')
    expect(w.get('[data-testid="price-review-1"]').text()).toContain('按次')
    await w.get('[data-testid="review-back"]').trigger('click')
    expect(api.update).not.toHaveBeenCalled()
    await w.findAll('button').find(b => b.text() === '恢复继承')!.trigger('click')
    await w.get(save).trigger('click')
    expect(w.get('[data-testid="price-review-1"]').text()).toContain('恢复继承')
    await w.get('[data-review-undo]').trigger('click')
    expect(w.find('[data-testid="price-review"]').exists()).toBe(false)
    expect(w.get(save).attributes('disabled')).toBeDefined()
    expect(api.update).not.toHaveBeenCalled()
    w.unmount()
  })

  it('identifies the invalid field after filtering it away and keeps simple price edits one click', async () => {
    const w = await open()
    await w.get(field('cache_write_price')).setValue('-4')
    await w.get('input[type="search"]').setValue('Line 2')
    expect(w.get(save).attributes('disabled')).toBeDefined()
    await w.get('[data-testid="locate-price-error"]').trigger('click')
    await flushPromises()
    const control = w.get(field('cache_write_price'))
    expect(control.attributes('aria-invalid')).toBe('true')
    expect(w.get('#' + control.attributes('aria-describedby')).text()).toContain('非负')
    expect(w.get('details').attributes('open')).toBeDefined()
    await control.setValue('3')
    expect(control.attributes('aria-invalid')).not.toBe('true')
    await w.get(save).trigger('click')
    await flushPromises()
    expect(api.update).toHaveBeenCalledTimes(1)
    w.unmount()
  })

  it('offers a separately dismissible notice for reviewing prices', async () => {
    const w = await open()
    await w.get(field('output_price')).setValue('0')
    const badge = w.get('[data-testid="price-actions"] [data-testid="new-feature-badge"]')
    await badge.trigger('click')
    expect(api.update).not.toHaveBeenCalled()
    expect(JSON.parse(localStorage.getItem('sub2api:new-feature-notices:v1:9')!)).toEqual([NEW_FEATURE_NOTICES.groupPriceReview])
    w.unmount()
  })

  it('shows the actual configured billing modes below the wallet type without counting tool prices', () => {
    const pricing = groups[0].model_pricing
    const w = mount(GroupPriceModes, {
      props: { pricing: [
        ...pricing, ...pricing, { ...pricing[0], billing_mode:'image' },
        { ...pricing[0], models:['deepseek-tools-web-search'], billing_mode:'per_request' }
      ] },
      global: { plugins: [createI18n({legacy:false,locale:'zh',messages:{zh}})] },
    })
    expect(w.text().match(/按 Token/g)).toHaveLength(1)
    expect(w.text()).toContain('按张')
    expect(w.text()).not.toContain('按次')
    w.unmount()
  })

  it('never sends partial edits on close and guards against accidental dismissal', async () => {
    const w = await open()
    await w.get(field('input_price')).setValue('0.15')
    await w.get('[data-testid="group-pricing-close"]').trigger('click')
    expect(w.text()).toContain('放弃修改')
    expect(api.update).not.toHaveBeenCalled()
    w.unmount()
  })

  it('does not load all prices until opened and remembers dismissals per administrator', async () => {
    const old = NEW_FEATURE_NOTICES.groupPublishedModels
    const current = NEW_FEATURE_NOTICES.groupModelPricing
    const storage = 'sub2api:new-feature-notices:v1:9'
    const badge = '[data-testid="new-feature-badge"]'
    localStorage.setItem(storage, JSON.stringify([old]))
    const first = mountPanel()
    expect(api.getAllIncludingInactive).not.toHaveBeenCalled()
    await first.get(badge).trigger('click')
    expect(first.find(badge).exists()).toBe(false)
    expect(JSON.parse(localStorage.getItem(storage)!)).toEqual([old, current])
    first.unmount()
    const again = mountPanel()
    expect(again.find(badge).exists()).toBe(false)
    again.unmount()
    const other = mountPanel(10)
    expect(other.find(badge).exists()).toBe(true)
    other.unmount()
  })
})
