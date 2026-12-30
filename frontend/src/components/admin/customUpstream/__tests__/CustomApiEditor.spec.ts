import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CustomApi } from '@/api/admin/customUpstream'
import CustomApiEditor from '../CustomApiEditor.vue'
import { apiExamples } from '../customApiExamples'
import { englishTexts } from './texts'

const api = vi.hoisted(() => ({ read: vi.fn(), test: vi.fn() }))
const accounts = vi.hoisted(() => ({ list: vi.fn() }))
vi.mock('@/api/admin/customUpstream', () => ({ customUpstreamAPI: api }))
vi.mock('@/api/admin/accounts', () => accounts)
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
enableAutoUnmount(afterEach)

const seedance = apiExamples.seedance.api as unknown as CustomApi
const succeeded = { state: 'succeeded', status: 'succeeded', result: 'https://example.com/video.mp4', model: 'video-1', meter: { kind: 'units', units: 5, unit: 'second' }, price: 0.35, currency: 'USD' }
function open(props: Partial<InstanceType<typeof CustomApiEditor>['$props']> = {}) {
  const wrapper = mount(CustomApiEditor, {
    props: { taken: [], root: 'https://gateway.example', busy: false, error: '', ...props },
    global: {
      plugins: [englishTexts()],
      stubs: {
        NewFeatureBadge: true, BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' }, Icon: true, RouterLink: { template: '<a><slot /></a>' },
        ConfirmDialog: { props: ['show'], template: '<div v-if="show" data-testid="confirm" />' }
      }
    }
  })
  const get = (id: string) => wrapper.get(`[data-testid="${id}"]`)
  const value = (id: string) => (get(id).element as HTMLInputElement).value
  const sample = async (name: string, content: unknown) => {
    const box = get('sample-' + name).get('textarea')
    await box.trigger('focus')
    await box.setValue(typeof content === 'string' ? content : JSON.stringify(content))
    expect(box.element.isConnected || wrapper.find('[data-testid="sample-text"]').exists()).toBe(true)
    await box.trigger('blur')
  }
  return { wrapper, get, value, sample }
}
const settle = async () => {
  await vi.advanceTimersByTimeAsync(400)
  await flushPromises()
}

beforeEach(() => {
  vi.useFakeTimers()
  api.read.mockReset().mockResolvedValue(succeeded)
  api.test.mockReset()
  accounts.list.mockReset().mockResolvedValue({ items: [{ id: 7, name: 'Vendor key', platform: 'openai' }] })
})
afterEach(() => { vi.useRealTimers() })

describe('CustomApiEditor', () => {
  it('builds and removes usage profiles without JSON', async () => {
    const { get, wrapper } = open({ existing: seedance })
    await get('profile-add').trigger('click')
    await get('profile-models-0').setValue('video-a, video-b')
    await get('profile-kind-0').setValue('units')
    await get('profile-response_path-0').setValue('duration_ms')
    await get('profile-divide-0').setValue('1000')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('save')?.[0]?.[0]).toMatchObject({ usage_profiles: [{ models: ['video-a', 'video-b'], usage: { kind: 'units', response_path: 'duration_ms', divide: 1000 } }] })
    await get('profile-kind-0').setValue('tokens')
    await get('profile-output_path-0').setValue('usage.output')
    expect(get('profile-output_path-0').element).toHaveProperty('value', 'usage.output')
    await get('profile-remove-0').trigger('click')
    expect(wrapper.find('[data-testid="usage-profile-0"]').exists()).toBe(false)
  })

  it('preserves existing advanced fields when editing models', async () => {
    const usage = { kind: 'units' as const, unit: 'second' as const, response_path: 'ms', divide: 1000, request_path: 'seconds', request_divide: 2, default: 3 }
    const { get, wrapper } = open({ existing: { ...seedance, usage_profiles: [{ models: ['old'], usage }] } })
    await get('profile-models-0').setValue('new')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('save')?.[0]?.[0]).toMatchObject({ usage_profiles: [{ models: ['new'], usage }] })
  })

  it('saves model-specific usage profiles', async () => {
    const { get, wrapper } = open({ existing: seedance })
    const profiles = [{ models: ['video-a'], usage: { kind: 'units', response_path: 'ms', divide: 1000, unit: 'second' } }]
    await get('usage-profiles').setValue(JSON.stringify(profiles))
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('save')?.[0]?.[0]).toMatchObject({ usage_profiles: profiles })
  })

  it('describes an unknown interface from its own answers', async () => {
    const { wrapper, get, value, sample } = open({ taken: ['kling'] })
    await get('api-name').setValue('Kling')
    expect(value('api-id')).toBe('kling-2')
    expect(get('api-address').text()).toBe('https://gateway.example/apis/kling-2')
    await get('api-submit').setValue('https://api.vendor.example/v1/videos')
    await get('api-submit').trigger('change')
    expect(value('api-submit')).toBe('/v1/videos')
    await get('api-query').setValue('/v1/videos/{task_id}')

    await sample('request', { model: 'video-1', duration: '5' })
    await sample('submitted', { data: { task_id: 'abc' } })
    await sample('queried', { data: { task_status: 'finished', outcome: { clip: 'https://example.com/video.mp4' }, cost: { length_ms: 5000 } } })
    expect(value('path-request_path')).toBe('duration')
    expect(value('path-task_id')).toBe('data.task_id')
    expect(value('path-status')).toBe('data.task_status')
    expect(get('reads-status').text()).toContain('finished')

    // Unusual names are chosen by a click, from either side.
    await get('pick-result').trigger('click')
    await get('sample-queried').get('[data-path="data.outcome.clip"]').trigger('click')
    expect(value('path-result')).toBe('data.outcome.clip')
    await get('sample-queried').get('[data-path="data.cost.length_ms"]').trigger('click')
    await get('use-response_path').trigger('click')
    expect(value('path-response_path')).toBe('data.cost.length_ms')
    await get('api-divide').setValue('1000')

    api.read.mockResolvedValue({ ...succeeded, state: 'running', status: 'finished', price: undefined, currency: undefined })
    await settle()
    expect(get('reading-status').text()).toContain('finished (Running)')
    await get('classify-succeeded').trigger('click')
    expect(value('api-succeeded')).toBe('finished')

    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('save')).toEqual([[expect.objectContaining({
      id: 'kling-2', name: 'Kling', submit: { method: 'POST', path: '/v1/videos' }, query: { method: 'GET', path: '/v1/videos/{task_id}' },
      model_param: 'model', async: true,
      response: { task_id: 'data.task_id', status: 'data.task_status', result: 'data.outcome.clip', error: undefined, succeeded: ['finished'], failed: [] },
      usage: { kind: 'units', unit: 'second', response_path: 'data.cost.length_ms', request_path: 'duration', default: undefined, divide: 1000, request_divide: undefined }
    })]])
  })

  it('shows what an example reads and charges', async () => {
    const { get, value } = open({ taken: ['seedance'] })
    await get('example-seedance').trigger('click')
    expect(value('api-id')).toBe('seedance-2')
    expect(get('sample-queried').text()).toContain('108900')
    await settle()
    expect(api.read).toHaveBeenLastCalledWith(expect.objectContaining({ request: expect.objectContaining({ duration: 5 }), response: expect.objectContaining({ status: 'succeeded' }) }))
    expect(get('reading-usage').text()).toBe('5 seconds')
    expect(get('reading-price').text()).toBe('USD 0.35')
    api.read.mockResolvedValue({ ...succeeded, price: undefined, currency: undefined })
    await get('usage-request').setValue(true)
    await settle()
    expect(get('reading-price').text()).toContain('This model has no price')
    expect(get('reading-price').text()).toContain('Set a price')
  })

  it('sends a real request and then queries it until it is done', async () => {
    const { get, value } = open()
    await get('example-task').trigger('click')
    await get('account-search').trigger('focus')
    await settle()
    expect(accounts.list).toHaveBeenCalledWith(1, 20, expect.objectContaining({ platform: 'openai', type: 'apikey' }), expect.anything())
    await get('account-7').trigger('click')
    api.test.mockResolvedValueOnce({ state: 'running', meter: {}, http_status: 200, answer: '{"data":{"task_id":"new-1"}}', parts: { model: 'm' } })
    await get('trial-send').trigger('click')
    await flushPromises()
    expect(api.test).toHaveBeenLastCalledWith(expect.objectContaining({ account_id: 7, path: undefined }))
    expect(get('sample-submitted').text()).toContain('new-1')
    expect(get('reading-task_id').text()).toBe('new-1')

    api.test.mockResolvedValueOnce({ state: 'running', meter: {}, http_status: 200, answer: '{"data":{"status":"queued"}}' })
      .mockResolvedValueOnce({ ...succeeded, http_status: 200, answer: '{"data":{"status":"success","duration":5}}' })
    await get('trial-wait').trigger('click')
    await flushPromises()
    expect(get('sample-queried').text()).toContain('queued')
    expect(get('trial-stop').exists()).toBe(true)
    await vi.advanceTimersByTimeAsync(5000)
    await flushPromises()
    expect(api.test).toHaveBeenLastCalledWith(expect.objectContaining({ task_id: 'new-1', parts: { model: 'm' } }))
    expect(get('sample-queried').text()).toContain('success')
    expect(get('trial-query').exists()).toBe(true)
    expect(value('api-query')).toBe('/v1/videos/{task_id}')

    api.test.mockRejectedValueOnce({ reason: 'CUSTOM_API_TIMEOUT' })
    await get('trial-query').trigger('click')
    await flushPromises()
    expect(get('trial-failure').text()).toBe('The upstream did not answer within 3 minutes.')
  })

  it('says what is missing and keeps unsaved work', async () => {
    const { wrapper, get } = open({ taken: ['other'] })
    await wrapper.get('form').trigger('submit')
    expect(get('api-problem').text()).toBe('Enter a name.')
    await get('example-seedance').trigger('click')
    await get('api-id').setValue('other')
    await wrapper.get('form').trigger('submit')
    expect(get('api-problem').text()).toBe('Another interface has this ID. Choose a different one.')
    expect(wrapper.emitted('save')).toBeUndefined()
    await wrapper.findAll('button').find(button => button.text() === 'Cancel')!.trigger('click')
    expect(wrapper.find('[data-testid="confirm"]').exists()).toBe(true)
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it('edits an interface without a new ID', async () => {
    const { wrapper, get } = open({ existing: seedance, taken: ['seedance'], error: 'Server says no' })
    expect(get('api-id').attributes('readonly')).toBeDefined()
    expect(wrapper.find('[data-testid="api-examples"]').exists()).toBe(false)
    expect(get('api-problem').text()).toBe('Server says no')
    await get('api-name').setValue('Seedance 2')
    await wrapper.get('form').trigger('submit')
    expect(wrapper.emitted('save')![0][0]).toMatchObject({ id: 'seedance', name: 'Seedance 2', others: seedance.others })
  })
})
