import { createPinia } from 'pinia'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CustomApi } from '@/api/admin/customUpstream'
import type { TaskPriceUnit } from '@/api/admin/taskPrices'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import CustomApiEditor from '../CustomApiEditor.vue'
import { apiExamples } from '../customApiExamples'
import { englishTexts } from './texts'

const api = vi.hoisted(() => ({ read: vi.fn(), test: vi.fn() }))
const session = vi.hoisted(() => ({ user: undefined as { id: number } | undefined }))
vi.mock('@/api/admin/customUpstream', () => ({ customUpstreamAPI: api }))
vi.mock('@/api/admin/accounts', () => ({ list: vi.fn() }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => session }))
enableAutoUnmount(afterEach)

const base = apiExamples.seedance.api as unknown as CustomApi
const profile = {
  models: [], expression: 'tier("video", u("seconds") * 0.08)',
  fields: [{ key: 'seconds', type: 'number' as const, unit: 'second' as const, response_path: 'video.ms', request_path: 'duration', divide: 1000, default: 0 }]
}

function open(existing: CustomApi = base, userId?: number) {
  session.user = userId == null ? undefined : { id: userId }
  const wrapper = mount(CustomApiEditor, {
    props: { existing, taken: [], root: 'https://gateway.example', busy: false, error: '' },
    global: { plugins: [createPinia(), englishTexts()], stubs: {
      BaseDialog: { template: '<div><slot/><slot name="footer"/></div>' },
      ConfirmDialog: { props: ['show'], template: '<div v-if="show" data-testid="confirm" />' },
      Icon: true, RouterLink: { template: '<a><slot/></a>' }
    } }
  })
  const get = (id: string) => wrapper.get(`[data-testid="${id}"]:not([data-task-price-active="false"] *)`)
  const submit = async () => {
    await wrapper.get('form').trigger('submit')
    const last = wrapper.emitted<[CustomApi]>('save')?.at(-1)?.[0]
    return last && JSON.parse(JSON.stringify(last)) as CustomApi
  }
  return { wrapper, get, submit }
}

beforeEach(() => {
  api.read.mockReset()
  localStorage.clear()
  vi.useFakeTimers()
})
afterEach(() => vi.useRealTimers())

describe('custom interface task prices', () => {
  it('saves the latest visible edits as typed JSON and keeps the model profiles independent', async () => {
    const { get, submit } = open()
    await get('task-price-panel-toggle').trigger('click')
    await get('task-price-add-default').trigger('click')
    await get('task-price-add-field').trigger('click')
    await get('task-price-field-key').setValue('seconds')
    await get('task-price-field-unit').setValue('second')
    await get('task-price-field-request_path').setValue('duration')
    await get('task-price-field-response_path').setValue('video.ms')
    await get('task-price-field-divide').setValue(1000)
    await get('task-price-field-default').setValue(0)
    await get('task-price-expression').setValue(profile.expression)
    expect((await submit())?.task_prices).toEqual([profile])

    await get('task-price-add-model').trigger('click')
    await get('task-price-models').setValue('video-2\nvideo-3')
    await get('task-price-currency').setValue('CNY')
    await get('task-price-expression').setValue('tier("fixed", 0.03)')
    expect((await submit())?.task_prices).toEqual([
      profile, { models: ['video-2', 'video-3'], fields: [], expression: 'tier("fixed", 0.03)', currency: 'CNY' }
    ])

    await get('task-price-models').setValue('')
    await submit()
    expect(get('api-problem').text()).toContain('Enter at least one model')
  })

  it('restores configured fields, preserves explicit false, and clears profiles only after removing them', async () => {
    const configured = { ...profile, fields: [...profile.fields,
      { key: 'audio', type: 'boolean' as const, request_path: 'audio', default: false },
      { key: 'quality', type: 'enum' as const, values: ['SD', ' HD '], request_path: 'quality', default: ' HD ' }
    ] }
    const usageProfiles = [{ models: ['video-2'], usage: { kind: 'request' as const } }]
    const { wrapper, get, submit } = open({ ...base, task_prices: [configured], usage_profiles: usageProfiles })
    expect((await submit())?.task_prices).toEqual([configured])
    await get('task-price-panel-toggle').trigger('click')
    await get('task-price-panel-toggle').trigger('click')
    expect((await submit())?.task_prices).toEqual([configured])

    await get('task-price-remove-profile').trigger('click')
    const saved = await submit()
    expect(saved?.task_prices ?? []).toEqual([])
    expect(saved?.usage).toEqual(base.usage)
    expect(saved?.usage_profiles).toEqual(usageProfiles)
    await wrapper.findAll('button').find(button => button.text() === 'Cancel')!.trigger('click')
    expect(wrapper.find('[data-testid="confirm"]').exists()).toBe(true)
  })

  it.each<[TaskPriceUnit, number | undefined, number]>([
    ['count', undefined, 128],
    ['second', undefined, 3600],
    ['second', 60, 60],
    ['second', 5_529_600, 5_529_600],
    ['token', undefined, 2_147_483_647],
    ['credit', undefined, 2_147_483_647]
  ])('accepts the default at the %s limit and blocks larger values (maximum override %s)', async (unit, max_seconds, limit) => {
    const task_prices = [{
      ...profile, fields: [{ key: 'seconds', type: 'number' as const, unit, max_seconds, default: limit }]
    }]
    const { get, submit, wrapper } = open({ ...base, task_prices })
    expect((await submit())?.task_prices?.[0].fields[0].default).toBe(limit)
    await get('task-price-field-default').setValue(String(limit + 0.5))
    await submit()
    expect(wrapper.emitted('save')).toHaveLength(1)
    expect(get('api-problem').text()).toContain('default exceeds the maximum')
  })

  it('blocks seconds caps above the declared hard limit and preserves unitless defaults', async () => {
    const task_prices = [{ ...profile, fields: [{ key: 'seconds', type: 'number' as const, unit: 'second' as const, default: 1, max_seconds: 5_529_601 }] }]
    const { get, submit, wrapper } = open({ ...base, task_prices })
    expect(await submit()).toBeUndefined()
    expect(get('api-problem').text()).toContain('5,529,600')
    await get('task-price-field-unit').setValue('')
    await get('task-price-field-default').setValue('9000000')
    expect((await submit())?.task_prices?.[0].fields[0]).toEqual({ key: 'seconds', type: 'number', default: 9_000_000 })
    expect(wrapper.emitted('save')).toHaveLength(1)
  })

  it('sends the unsaved formula with pasted JSON and reads typed facts and a zero amount', async () => {
    const { get } = open({ ...base, task_prices: [profile] })
    api.read.mockResolvedValue({
      model: 'video-1', state: 'succeeded', status: 'succeeded', price: 0, currency: 'USD',
      meter: { kind: 'formula', task_price: { amount: 0, tier: 'video', facts: { seconds: 0, audio: false, quality: 'HD' } } }
    })
    const sample = async (name: string, body: object) => {
      const box = get('sample-' + name)
      if (!box.find('textarea').exists()) await box.get('[data-testid="sample-toggle"]').trigger('click')
      const textarea = box.get('textarea')
      await textarea.trigger('focus')
      await textarea.setValue(JSON.stringify(body))
      await textarea.trigger('blur')
    }
    const request = { model: 'video-1', duration: 0 }
    const response = { status: 'succeeded', video: { ms: 0 } }
    await sample('request', request)
    await sample('queried', response)
    await vi.advanceTimersByTimeAsync(350)
    await flushPromises()
    expect(api.read).toHaveBeenLastCalledWith(expect.objectContaining({ request, response, api: expect.objectContaining({ task_prices: [profile] }) }))
    expect(get('task-price-reading').text()).toContain('USD 0')
    expect(get('task-price-reading').text()).toContain('video')
    expect(get('task-price-fact-seconds').text()).toBe('0')
    expect(get('task-price-fact-audio').text()).toBe('False')
    expect(get('task-price-fact-quality').text()).toBe('HD')

    api.read.mockResolvedValue({
      model: 'video-1', state: 'succeeded', status: 'succeeded', price: 1.44, currency: 'CNY',
      meter: { kind: 'formula', estimate_retained: true, task_price: { amount: 0.2, tier: 'video', facts: { seconds: 2.5 }, settlement_rate: 7.2 } }
    })
    await sample('queried', { status: 'succeeded', video: { ms: 'bad duration' } })
    await vi.advanceTimersByTimeAsync(350)
    await flushPromises()
    expect(get('task-price-amount').text()).toBe('USD 0.2')
    expect(get('task-price-settlement').text()).toContain('CNY 1.44')
    expect(get('task-price-estimate-retained').text()).toContain('invalid value')
  })

  it('persists each administrator’s notice independently of the upstream notice and future notices', async () => {
    const previous = NEW_FEATURE_NOTICES.customUsageProfiles
    const current = NEW_FEATURE_NOTICES.customTaskPrices
    const next = 'custom-api-next-notice-example'
    const storage = 'sub2api:new-feature-notices:v1:115'
    const badge = '[data-testid="task-prices-editor"] [data-testid="new-feature-badge"]'
    expect(new Set([previous, current, next]).size).toBe(3)
    localStorage.setItem(storage, JSON.stringify([previous]))
    const first = open(base, 115).wrapper
    await first.get(badge).trigger('click')
    expect(first.find(badge).exists()).toBe(false)
    expect(JSON.parse(localStorage.getItem(storage)!)).toEqual([previous, current])
    first.unmount()

    expect(open(base, 115).wrapper.find(badge).exists()).toBe(false)
    expect(open(base, 116).wrapper.find(badge).exists()).toBe(true)
    const future = mount(NewFeatureBadge, { props: { noticeId: next, userId: 115 }, global: { plugins: [createPinia(), englishTexts()] } })
    expect(future.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
  })
})
