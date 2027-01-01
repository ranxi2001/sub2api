import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CustomApi, CustomApiAccount } from '@/api/admin/customUpstream'
import { apiExamples } from '@/components/admin/customUpstream/customApiExamples'
import { englishTexts } from '@/components/admin/customUpstream/__tests__/texts'
import CustomUpstreamView from '../CustomUpstreamView.vue'

const api = vi.hoisted(() => ({
  apis: vi.fn(), saveApis: vi.fn(), read: vi.fn(), test: vi.fn(), tasks: vi.fn(), accounts: vi.fn(), changeAccount: vi.fn(),
  rewrites: vi.fn(), saveRewrites: vi.fn(), previewRewrites: vi.fn()
}))
const accounts = vi.hoisted(() => ({ list: vi.fn(), getById: vi.fn() }))
const page = vi.hoisted(() => ({ query: {} as Record<string, string>, replace: vi.fn(), copied: vi.fn(), success: vi.fn() }))
vi.mock('@/api/admin/customUpstream', () => ({ customUpstreamAPI: api, default: api }))
vi.mock('@/api/admin/accounts', () => ({ ...accounts, default: accounts }))
vi.mock('@/api/admin/groups', () => ({ getAll: async () => [{ id: 2, name: 'VIP' }], default: {} }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ cachedPublicSettings: { api_base_url: 'https://gateway.example/v1' }, showSuccess: page.success }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: page.copied }) }))
vi.mock('vue-router', () => ({ useRoute: () => page, useRouter: () => page, onBeforeRouteLeave: () => undefined }))
enableAutoUnmount(afterEach)

const seedance = { ...apiExamples.seedance.api, headers: [] } as unknown as CustomApi
const vendor: CustomApiAccount = { id: 7, name: 'Vendor key', status: 'active', base_url: 'https://ark.example', apis: ['seedance'], only: true }

async function open(tab?: string) {
  page.query = tab ? { tab } : {}
  const wrapper = mount(CustomUpstreamView, {
    global: {
      plugins: [englishTexts()],
      stubs: {
        AppLayout: { template: '<div><slot /></div>' }, NewFeatureBadge: true, Icon: true, RouterLink: true,
        BaseDialog: { props: ['title'], template: '<div data-testid="dialog"><h2>{{ title }}</h2><slot /><slot name="footer" /></div>' },
        ConfirmDialog: { props: ['show', 'title'], emits: ['confirm'], template: '<div v-if="show"><h2>{{ title }}</h2><button data-testid="confirm" @click="$emit(\'confirm\')" /></div>' }
      }
    }
  })
  await flushPromises()
  const get = (id: string) => wrapper.get(`[data-testid="${id}"]`)
  return { wrapper, get }
}

beforeEach(() => {
  vi.useFakeTimers()
  for (const mock of [...Object.values(api), ...Object.values(accounts), page.replace, page.copied, page.success]) mock.mockReset()
  api.apis.mockResolvedValue({ revision: 'r1', items: [seedance] })
  api.accounts.mockResolvedValue([vendor])
  api.saveApis.mockImplementation(async ({ items }) => ({ revision: 'r2', items }))
  api.rewrites.mockResolvedValue({ revision: 'w1', items: [] })
  api.saveRewrites.mockImplementation(async ({ items }) => ({ revision: 'w2', items }))
  api.previewRewrites.mockResolvedValue({ matched: [], headers: {} })
  accounts.list.mockResolvedValue({ items: [{ id: 7, name: 'Vendor key', platform: 'openai' }, { id: 9, name: 'Second key', platform: 'openai' }] })
})
afterEach(() => { vi.useRealTimers() })

describe('custom upstream navigation', () => {
  it.each([
    ['unknown', 'apis', 'rewrites'],
    ['rewrites', 'rewrites', 'apis']
  ])('links the selected side tab to its panel for query %s', async (query, active, other) => {
    const { wrapper, get } = await open(query)
    const list = wrapper.get('aside [role="tablist"]')
    expect(list.attributes('aria-label')).toBe('Custom interfaces and rewriting')
    const selected = get('tab-' + active)
    expect(selected.attributes('aria-selected')).toBe('true')
    expect(get('tab-' + other).attributes('aria-selected')).toBe('false')
    const panel = wrapper.get('[role="tabpanel"]')
    expect(panel.attributes('id')).toBe(selected.attributes('aria-controls'))
    expect(panel.attributes('aria-labelledby')).toBe(selected.attributes('id'))
    await selected.trigger('click')
    expect(page.replace).not.toHaveBeenCalled()
    await get('tab-' + other).trigger('click')
    expect(page.replace).toHaveBeenCalledWith({ query: other === 'apis' ? {} : { tab: 'rewrites' } })
  })

  it('keeps an unsaved rewrite until leaving is confirmed', async () => {
    const { get } = await open('rewrites')
    await get('rule-new').trigger('click')
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
    try {
      await get('tab-apis').trigger('click')
      expect(page.replace).not.toHaveBeenCalled()
      expect(get('rewrite-bar').exists()).toBe(true)
      await get('tab-apis').trigger('click')
      expect(page.replace).toHaveBeenCalledWith({ query: {} })
    } finally {
      confirm.mockRestore()
    }
  })
})

describe('custom interfaces', () => {
  it('lists them with the address for customers', async () => {
    const { get } = await open()
    const card = get('api-seedance')
    expect(card.text()).toContain('Submit, then query, charged by tokens')
    expect(card.text()).toContain('Accounts: 1')
    await get('api-copy').trigger('click')
    expect(page.copied).toHaveBeenCalledWith('https://gateway.example/apis/seedance', 'Customer address copied')
  })

  it('saves a new one and then asks for its accounts', async () => {
    const { wrapper, get } = await open()
    await get('api-new').trigger('click')
    await get('example-task').trigger('click')
    await get('api-name').setValue('Kling')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.saveApis).toHaveBeenCalledWith({ revision: 'r1', items: [seedance, expect.objectContaining({ id: 'kling' })] })
    expect(get('dialog').text()).toContain('Accounts for "Kling"')

    await get('account-search').trigger('focus')
    await vi.advanceTimersByTimeAsync(10)
    await get('account-9').trigger('click')
    expect(api.changeAccount).not.toHaveBeenCalled()
    api.changeAccount.mockResolvedValueOnce({ ...vendor, id: 9, name: 'Second key', apis: ['kling'], only: true })
    await get('account-only').trigger('click')
    await flushPromises()
    expect(api.changeAccount).toHaveBeenCalledWith({ api: 'kling', account_id: 9, enabled: true, only: true })
    expect(get('serving-9').text()).toContain('Second key')

    api.changeAccount.mockResolvedValueOnce({ ...vendor, id: 9, name: 'Second key', apis: ['kling'], only: false })
    await get('serves-ordinary').trigger('change')
    await flushPromises()
    expect(api.changeAccount).toHaveBeenLastCalledWith({ api: 'kling', account_id: 9, enabled: true, only: false })

    api.changeAccount.mockRejectedValueOnce({ reason: 'CUSTOM_API_ACCOUNT', metadata: { kind: 'last' } })
    await get('account-remove').trigger('click')
    await flushPromises()
    expect(get('accounts-error').text()).toContain('serves only this interface')
    expect(get('serving-9').exists()).toBe(true)
  })

  it('keeps the editor open when saving fails', async () => {
    const { wrapper, get } = await open()
    await get('api-edit').trigger('click')
    api.saveApis.mockRejectedValueOnce({ reason: 'CUSTOM_UPSTREAM_CHANGED' })
    await get('api-name').setValue('Renamed')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(get('api-problem').text()).toContain('Another administrator just changed')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-testid="dialog"]').exists()).toBe(false)
    expect(get('api-seedance').text()).toContain('Renamed')
  })

  it('switches off and deletes', async () => {
    const { wrapper, get } = await open()
    await get('api-switch').trigger('click')
    await flushPromises()
    expect(api.saveApis).toHaveBeenLastCalledWith({ revision: 'r1', items: [{ ...seedance, disabled: true }] })
    await get('api-delete').trigger('click')
    api.saveApis.mockRejectedValueOnce({ reason: 'CUSTOM_API_IN_USE', metadata: { id: 'seedance' } })
    await get('confirm').trigger('click')
    await flushPromises()
    expect(get('apis-error').text()).toContain('"seedance" still has unfinished tasks')
    await get('api-delete').trigger('click')
    await get('confirm').trigger('click')
    await flushPromises()
    expect(api.saveApis).toHaveBeenLastCalledWith({ revision: 'r2', items: [] })
    expect(wrapper.text()).toContain('No custom interfaces yet')
  })

  it('shows recent tasks', async () => {
    api.tasks.mockResolvedValue([
      { id: 1, task_id: 't-1', user_id: 3, user: 'a@example.com', model: 'video-1', state: 'settled', meter: { kind: 'units', units: 5, unit: 'second' }, result: 'https://example.com/v.mp4', created_at: '2026-12-27T00:00:00Z' },
      { id: 2, task_id: 't-2', user_id: 4, user: '', model: 'video-1', state: 'failed', meter: { kind: 'units', units: 5, unit: 'second' }, error: 'refused', result: 'javascript:alert(1)', created_at: '2026-12-27T00:00:00Z' }
    ])
    const { wrapper, get } = await open()
    await get('api-tasks').trigger('click')
    await flushPromises()
    const rows = wrapper.findAll('[data-testid="task-row"]')
    expect(rows[0].text()).toContain('Charged')
    expect(rows[0].text()).toContain('5 seconds')
    expect(rows[0].get('a').attributes('href')).toBe('https://example.com/v.mp4')
    expect(rows[1].text()).toContain('refused')
    expect(rows[1].text()).not.toContain('5 seconds')
    expect(rows[1].find('a').exists()).toBe(false)
  })
})

describe('request rewriting', () => {
  it('builds a rule from an example, previews it and saves it', async () => {
    const { wrapper, get } = await open('rewrites')
    expect(wrapper.find('[data-testid="rewrite-bar"]').exists()).toBe(false)
    await get('rewrite-example-priority').trigger('click')
    api.previewRewrites.mockResolvedValue({ matched: ['Fast requests get priority'], headers: { 'x-beta': 'on' }, body: { model: 'gpt-5.4', stream: true, service_tier: 'priority' } })
    await get('add-change').trigger('click')
    const second = wrapper.findAll('[data-testid="rewrite-change"]')[1]
    await second.get('[data-testid="change-key"]').setValue('max_output_tokens')
    await second.get('[data-testid="change-value"]').setValue('4096')
    expect((second.get('[data-testid="change-kind"]').element as HTMLSelectElement).value).toBe('number')
    await vi.advanceTimersByTimeAsync(400)
    await flushPromises()
    const rule = {
      name: 'Fast requests get priority', when: [{ field: 'header', key: 'x-priority', op: 'is', values: ['fast'] }],
      changes: [{ target: 'param', action: 'set', key: 'service_tier', value: 'priority' }, { target: 'param', action: 'set', key: 'max_output_tokens', value: 4096 }]
    }
    expect(api.previewRewrites).toHaveBeenLastCalledWith({
      rules: [expect.objectContaining(rule)], headers: { 'x-priority': 'fast' }, body: { model: 'gpt-5.4', input: 'Hello', stream: true }, host: undefined
    })
    expect(get('preview-matched').text()).toContain('Fast requests get priority')
    expect(wrapper.findAll('[data-testid="added-line"]').map(line => line.text())).toEqual(['x-beta: on', '"service_tier": "priority"'])
    expect(get('removed-line').text()).toBe('"input": "Hello",')
    await get('rewrite-save').trigger('click')
    await flushPromises()
    expect(api.saveRewrites).toHaveBeenCalledWith({ revision: 'w1', items: [rule] })
    expect(wrapper.find('[data-testid="rewrite-bar"]').exists()).toBe(false)
  })

  it('names what is wrong before and after asking the server', async () => {
    const { wrapper, get } = await open('rewrites')
    await get('rule-new').trigger('click')
    await get('rewrite-name').setValue('Mine')
    await get('change-key').setValue('stream')
    await get('change-value').setValue('false')
    await get('rewrite-save').trigger('click')
    expect(get('rewrite-error').text()).toContain('Rule 1: model, stream and stream_options cannot be changed here')
    await get('change-key').setValue('seed')
    api.saveRewrites.mockRejectedValueOnce({ reason: 'INVALID_REQUEST_REWRITE', message: 'bad host', metadata: { index: '0' } })
    await get('rewrite-save').trigger('click')
    await flushPromises()
    expect(get('rewrite-error').text()).toBe('Rule 1: bad host')
    expect(wrapper.find('[data-testid="rewrite-bar"]').exists()).toBe(true)
  })

  it('shows saved rules with their accounts and groups', async () => {
    api.rewrites.mockResolvedValue({ revision: 'w1', items: [
      { name: 'Scoped', accounts: [7], groups: [2], changes: [{ target: 'header', action: 'append', key: 'x-beta', value: 'a' }, { target: 'param', action: 'rename', key: 'a', to: 'b' }] }
    ] })
    accounts.getById.mockResolvedValue({ name: 'Vendor key' })
    const { wrapper, get } = await open('rewrites')
    expect(get('rewrite-rule').text()).toContain('All requests: append a to header x-beta, rename a to b')
    await get('rewrite-open').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Vendor key')
    expect(wrapper.text()).toContain('VIP')
    expect(wrapper.find('[data-testid="rewrite-bar"]').exists()).toBe(false)
  })
})
