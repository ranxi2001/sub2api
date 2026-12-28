import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import MatureProvidersPanel from '@/components/admin/operations/MatureProvidersPanel.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({ default: api, apiClient: api, buildApiUrl: (url: string) => url }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 }, isAdmin: true }) }))
vi.mock('@/stores', () => ({ useAuthStore: () => ({ user: { id: 1 }, isAdmin: true }) }))
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string, values?: object) => (values ? `${key} ${JSON.stringify(values)}` : key) }) }))

vi.mock('@/components/account/EditAccountModal.vue', () => ({ default: {
  name: 'EditAccountModal', props: { show: Boolean, account: Object, proxies: Array, proxiesLoadError: Boolean, groups: Array }, emits: ['close', 'updated', 'retry-proxies'],
  template: '<div v-if="show" data-testid="account-editor">{{ account.name }}</div>'
} }))

const metrics = { balance: 812.4, today_spend: 36.18, total_spend: null, total_recharge: null, currency: 'USD' }
const provider = { id: 7, revision: 3, max_concurrency: 400, name: 'Nebula', site_type: 'sub2api', base_url: 'https://nebula.example.invalid', notes: '', cost_multiplier: null, low_balance_threshold: null, suppress_low_balance_alert: false, status: 'connected', metrics, auth_mode: 'key', account: '', user_id: '', has_credential: false, refresh_interval_seconds: 300, observed_at: null, updated_at: '' }
const member = (id: number, in_use: number, extra = {}) => ({ id, name: `acc-${id}`, platform: 'openai', status: 'active', schedulable: true, concurrency: 400, in_use, ...extra })
const KEY = 'sk-fixture-aa111111111', KEY2 = 'sk-fixture-bb222222222'
const discovered = { base_url: 'https://old.example.invalid', count: 1, accounts: [{ id: 15, name: 'Existing account', platform: 'openai' }] }

let providers: object[], usage: object[], discoveries: object[], w: VueWrapper
const at = (id: string) => w.get(`[data-testid="${id}"]`)
const button = (text: string) => w.findAll('button').find(item => item.text().startsWith(text))!
async function open() {
  w = mount(MatureProvidersPanel, { attachTo: document.body, global: { stubs: { teleport: true, transition: true, GroupBadge: true } } })
  await flushPromises()
}
async function paste() {
  await at('paste-keys').setValue(`${KEY}\n${KEY2}`)
  await at('add-rows').trigger('click')
  await vi.waitFor(() => expect(w.findAll('td select').some(select => (select.element as HTMLSelectElement).value === 'openai')).toBe(true), 5000)
}
async function selectAccounts() {
  await w.get('button[aria-expanded]').trigger('click')
  for (const account of [1, 2]) await w.get(`input[type="checkbox"][value="${account}"]`).setValue(true)
}

beforeEach(() => {
  vi.resetAllMocks()
  providers = [provider]
  usage = [{ provider_id: 7, in_use: 305, accounts: [member(1, 180), member(2, 84)], metrics }]
  discoveries = []
  api.get.mockImplementation(async (url: string) => {
    if (url === '/admin/providers/usage') return { data: { items: usage } }
    if (url === '/admin/providers/discover') return { data: { items: discoveries } }
    if (url === '/admin/providers') return { data: { items: providers, total: providers.length } }
    if (url === '/admin/groups/all') return { data: [{ id: 5, name: 'GPT', platform: 'openai', rate_multiplier: 1 }] }
    return { data: provider }
  })
  api.post.mockImplementation(async (url: string, body: { rows?: { ref: string }[] }) => {
    if (url === '/admin/providers/inspect') return { data: { site_type: 'sub2api', rows: (body.rows || []).map(({ ref }) => ({ ref, group: 'pro', rate: 0.8, balance: 40, currency: 'USD', suggested_platform: 'openai' })) } }
    if (url === '/admin/providers') return { data: provider }
    return { data: { items: [{ index: 0, status: 'created', account_id: 21 }, { index: 1, status: 'created', account_id: 22 }] } }
  })
  api.put.mockResolvedValue({ data: provider })
})
afterEach(() => { w?.unmount(); localStorage.clear() })

describe('upstream list', () => {
  it('shows total concurrency and the balance taken from current keys', async () => {
    await open()
    expect(at('in-use').text()).toBe('305')
    expect(at('meter').attributes('max')).toBe('400')
    expect(at('provider-7-balance').text()).toContain('$812.40')
    expect(api.post).not.toHaveBeenCalled()
  })
  it('does not show a stale balance after replacement of a key', async () => {
    usage = [{ provider_id: 7, in_use: 0, accounts: [member(2, 0)], metrics: { ...metrics, balance: null } }]
    await open()
    expect(at('provider-7-balance').text()).toBe('matureProviders.balanceUnread')
  })
  it('lists groups that would become empty and requires explicit confirmation', async () => {
    api.put.mockRejectedValueOnce({ status: 409, reason: 'PROVIDER_HOLD_EMPTIES_GROUPS', metadata: { groups: JSON.stringify([{ id: 5, name: 'GPT' }]) } })
    await open()
    await at('provider-7-hold').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.put).toHaveBeenCalledWith('/admin/providers/7/hold', { held: true, confirm: false })
    expect(w.get('[role="dialog"] ul').text()).toBe('GPT')
    await w.get('[role="dialog"] footer button:last-child, [role="dialog"] .modal-footer button:last-child').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/admin/providers/7/hold', { held: true, confirm: true })
  })
  it('uses the account editor already used on the Accounts page', async () => {
    const detail = { id: 2, name: 'acc-2', platform: 'openai', credentials: {} }
    const base = api.get.getMockImplementation()!
    api.get.mockImplementation((url: string) => url === '/admin/accounts/2' ? Promise.resolve({ data: detail }) : base(url))
    await open()
    await w.get('button[aria-expanded]').trigger('click')
    await at('account-2-edit').trigger('click')
    await vi.waitFor(() => expect(at('account-editor').text()).toBe(detail.name))
  })
  it('reports failed accounts after a bulk action', async () => {
    api.post.mockResolvedValueOnce({ data: { success: 1, failed: 1, results: [{ account_id: 1, success: true }, { account_id: 2, success: false, error: 'Account update failed' }] } })
    await open()
    await selectAccounts()
    await at('bulk-disable').trigger('click')
    await w.get('[role="dialog"] .modal-footer button:last-child').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/admin/accounts/bulk-update', { account_ids: [1, 2], schedulable: false })
    expect(w.get('[role="alert"]').text()).toContain('acc-2 · Account update failed')
  })
})

describe('connecting accounts', () => {
  it('connects with only the address and keys, masks keys, and sets upstream group and platform', async () => {
    providers = []
    await open()
    await at('provider-add').trigger('click')
    await at('provider-url').setValue('https://NEBULA.example.invalid/v1/')
    await at('provider-limit').setValue('400')
    await paste()
    expect(w.text()).toContain('pro')
    expect(w.text()).not.toContain(KEY)
    expect(w.find('input[type=password]').exists()).toBe(false)
    await at('provider-save').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/admin/providers', expect.objectContaining({
      base_url: 'https://nebula.example.invalid', max_concurrency: 400, auth_mode: 'key', name: 'nebula.example.invalid'
    }))
    expect(api.post).toHaveBeenCalledWith('/admin/providers/7/accounts', expect.objectContaining({
      items: [
        expect.objectContaining({ api_key: KEY, platform: 'openai', remote_group: 'pro' }),
        expect.objectContaining({ api_key: KEY2, platform: 'openai', remote_group: 'pro' })
      ]
    }), expect.anything())
  })
  it('retries only failed rows after a partial save', async () => {
    const base = api.post.getMockImplementation()!
    let attempt = 0
    api.post.mockImplementation((url: string, data: object) => {
      if (url !== '/admin/providers/7/accounts') return base(url, data)
      attempt++
      return Promise.resolve({ data: { items: attempt === 1
        ? [{ index: 0, status: 'created' }, { index: 1, status: 'failed', reason: 'PROVIDER_VALIDATION' }]
        : [{ index: 0, status: 'created' }] } })
    })
    await open()
    await at('provider-7-add').trigger('click')
    await paste()
    await at('provider-save').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('matureProviders.errors.invalid')
    expect(w.text()).not.toContain('1111')
    await at('provider-save').trigger('click')
    await flushPromises()
    const attempts = api.post.mock.calls.filter(([url]) => url.endsWith('/accounts'))
    expect(attempts).toHaveLength(2)
    expect(attempts[1][1].items).toEqual([expect.objectContaining({ api_key: KEY2 })])
  })
  it('uses published New API multipliers and shows an unlimited balance as hidden', async () => {
    const base = api.post.getMockImplementation()!
    api.post.mockImplementation((url: string, data: { rows: { ref: string }[] }) => {
      if (url !== '/admin/providers/inspect') return base(url, data)
      return Promise.resolve({ data: {
        site_type: 'newapi', pricing_public: true, groups: [{ name: 'vip', rate: 1.2 }],
        rows: data.rows.map(({ ref }) => ({ ref, suggested_platform: 'openai', unlimited: true, failure_reason: 'wallet_hidden' }))
      } })
    })
    await open()
    await at('provider-7-add').trigger('click')
    await paste()
    expect(w.get('[role="dialog"]').text()).toContain('matureProviders.connect.hidden')
    const group = w.get('select[aria-label="matureProviders.remoteGroup"]')
    await group.setValue('vip')
    expect(group.element.closest('tr')?.textContent).toContain('1.2')
  })
  it('brings in stored accounts by ID without sending keys', async () => {
    discoveries = [discovered]
    await open()
    await button('matureProviders.connect.takeIn').trigger('click')
    await at('provider-limit').setValue('100')
    await at('provider-save').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/admin/providers/7/accounts/import', { account_ids: [15], follow_limit: true })
    expect(JSON.stringify(api.post.mock.calls)).not.toContain('api_key')
  })
})
