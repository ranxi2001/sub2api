import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import MatureProvidersPanel from '@/components/admin/operations/MatureProvidersPanel.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn(), delete: vi.fn() }))
vi.mock('@/api/client', () => ({ default: api, apiClient: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 }, isAdmin: true }) }))
vi.mock('@/stores', () => ({ useAuthStore: () => ({ user: { id: 1 }, isAdmin: true }) }))
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string, values?: object) => (values ? `${key} ${JSON.stringify(values)}` : key) }) }))

vi.mock('@/components/account/EditAccountModal.vue', () => ({ default: {
  name: 'EditAccountModal', props: { show: Boolean, account: Object, proxies: Array, proxiesLoadError: Boolean, groups: Array }, emits: ['close', 'updated', 'retry-proxies'],
  template: '<div v-if="show" data-testid="account-editor">{{ account.name }}</div>'
} }))

const metrics = { balance: 812.4, today_spend: 36.18, total_spend: null, total_recharge: null, currency: 'USD' }
const provider = { id: 7, revision: 3, max_concurrency: 400, name: 'Nebula', site_type: 'newapi', base_url: 'https://nebula.example.invalid', notes: '', cost_multiplier: null, low_balance_threshold: null, suppress_low_balance_alert: false, status: 'connected', metrics, auth_mode: 'password', account: 'boss', user_id: '', has_credential: true, refresh_interval_seconds: 0, observed_at: null, updated_at: '' }
const member = (id: number, in_use: number, extra = {}) => ({ id, name: `acc-${id}`, platform: 'openai', status: 'active', schedulable: true, concurrency: 400, in_use, ...extra })
const key = (id: string, extra = {}) => ({ id, name: `key-${id}`, group_name: 'VIP', group_platform: 'openai', group_multiplier: 0.4, available: true, ...extra })
const KEY = 'sk-aaaaaaaaaaaaaaaa1111', KEY2 = 'sk-bbbbbbbbbbbbbbbb2222'

let providers: object[], usage: object[], keys: object[] | Error, w: VueWrapper
const at = (id: string) => w.get(`[data-testid="${id}"]`)
const button = (text: string) => w.findAll('button').find(b => b.text().startsWith(text))!
async function open() {
  w = mount(MatureProvidersPanel, { attachTo: document.body, global: { stubs: { teleport: true, transition: true, NewFeatureBadge: true, GroupBadge: true } } })
  await flushPromises()
}

beforeEach(() => {
  vi.clearAllMocks()
  providers = [provider]
  usage = [{ provider_id: 7, in_use: 305, accounts: [member(1, 180, { concurrency: 200 }), member(2, 84), member(3, 41, { key_id: '12' })] }]
  keys = [key('11'), key('12'), key('13', { available: false }), key('14', { group_platform: 'anthropic' })]
  api.get.mockImplementation(async (url: string) => {
    if (url === '/admin/providers/usage') return { data: { items: usage } }
    if (url === '/admin/providers') return { data: { items: providers, total: providers.length } }
    if (url === '/admin/groups/all') return { data: [{ id: 5, name: 'GPT', platform: 'openai', rate_multiplier: 1 }] }
    if (url.endsWith('/keys')) { if (keys instanceof Error) throw keys; return { data: { keys } } }
    return { data: { ...provider, revision: 9 } }
  })
  api.put.mockImplementation(async (_url: string, body: object) => ({ data: { ...provider, ...body, revision: 4 } }))
})
afterEach(() => w?.unmount())

describe('provider list', () => {
  it('shows shared concurrency split by account', async () => {
    await open()
    expect(at('in-use').text()).toBe('305')
    expect(at('meter').attributes('aria-valuemax')).toBe('400')
    expect(w.findAll('[data-testid="meter-part"]').map(p => (p.element as HTMLElement).style.width)).toEqual(['45%', '21%', '10.25%'])
    expect(at('provider-7-balance').text()).toContain('$812.4')
    expect(w.getComponent(NewFeatureBadge).props('noticeId')).toBe(NEW_FEATURE_NOTICES.providerSharedConcurrency)
  })
  it('counts requests of accounts without their own limit', async () => {
    usage = [{ provider_id: 7, in_use: 100, accounts: [member(1, 60), member(2, 0, { concurrency: 0 })] }]
    await open()
    expect(w.findAll('[data-testid="meter-part"]').map(p => (p.element as HTMLElement).style.width)).toEqual(['15%', '10%'])
  })
  it('does not present an unreadable counter as idle', async () => {
    usage = [{ provider_id: 7, in_use: null, accounts: [member(1, 0)] }]
    await open()
    expect(w.find('[data-testid="in-use"]').exists()).toBe(false)
    expect(w.text()).toContain('matureProviders.usageUnknown')
  })
  it('warns when the accounts can never reach the total', async () => {
    usage = [{ provider_id: 7, in_use: 0, accounts: [member(1, 0, { concurrency: 100 }), member(2, 0, { concurrency: 50 })] }]
    await open()
    expect(w.text()).toContain('matureProviders.shortfall {"sum":150,"limit":400}')
  })
  it('edits the limit in place and sends every other setting unchanged', async () => {
    await open()
    await at('limit-edit').trigger('click')
    await at('limit-input').setValue('abc')
    expect(w.text()).toContain('matureProviders.limitInvalid')
    await at('limit-input').setValue('300')
    await at('limit-input').element.closest('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/admin/providers/7', expect.objectContaining({ max_concurrency: 300, revision: 3, name: 'Nebula', auth_mode: 'password', account: 'boss' }))
    expect(api.put.mock.calls[0][1]).not.toHaveProperty('password')
    expect(at('limit-edit').text()).toContain('300')
  })
  it('applies the limit to the latest record when a balance refresh moved the revision', async () => {
    api.put.mockRejectedValueOnce({ status: 409, reason: 'PROVIDER_REVISION' })
    await open()
    await at('limit-edit').trigger('click')
    await at('limit-input').setValue('')
    await at('limit-input').element.closest('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await flushPromises()
    expect(api.put).toHaveBeenCalledTimes(2)
    expect(api.put.mock.calls[1][1]).toMatchObject({ max_concurrency: 0, revision: 9 })
  })
  it('never contacts an upstream just because the page opened', async () => {
    await open()
    expect(api.post).not.toHaveBeenCalled()
  })
  it('moves one account out after confirmation', async () => {
    api.delete.mockResolvedValue({ data: {} })
    await open()
    await w.get('button[aria-expanded]').trigger('click')
    await at('account-2-move-out').trigger('click')
    expect(api.delete).not.toHaveBeenCalled()
    await w.findAll('.modal-footer button').at(-1)!.trigger('click'); await flushPromises()
    expect(api.delete).toHaveBeenCalledWith('/admin/providers/7/accounts/2')
  })
  it('edits an account in the usual dialog without leaving the page', async () => {
    const detail = { id: 2, name: 'acc-2', platform: 'openai', credentials: {} }
    const base = api.get.getMockImplementation()!
    api.get.mockImplementation(async (url: string) => {
      if (url === '/admin/accounts/2') return { data: detail }
      if (url === '/admin/proxies/all') return { data: [{ id: 4, name: 'Tokyo' }] }
      return base(url)
    })
    await open()
    await w.get('button[aria-expanded]').trigger('click')
    await at('account-2-edit').trigger('click')
    expect(at('account-2-edit').attributes('disabled')).toBeDefined()
    await flushPromises(); await vi.dynamicImportSettled(); await flushPromises()
    const editor = w.getComponent({ name: 'EditAccountModal' })
    expect(editor.props()).toMatchObject({ show: true, account: detail, groups: [{ id: 5 }], proxies: [{ id: 4 }], proxiesLoadError: false })
    expect(at('account-2-edit').attributes('disabled')).toBeUndefined()
    usage = [{ provider_id: 7, in_use: 0, accounts: [member(2, 0, { name: 'renamed', concurrency: 50 })] }]
    editor.vm.$emit('updated', detail); editor.vm.$emit('close'); await flushPromises()
    expect(w.find('[data-testid="account-editor"]').exists()).toBe(false)
    expect(w.get('tbody').text()).toContain('renamed')
  })
  it('opens only the account clicked last', async () => {
    const pending: Record<string, (value: object) => void> = {}
    const base = api.get.getMockImplementation()!
    api.get.mockImplementation((url: string) => (/^\/admin\/accounts\/\d+$/.test(url) ? new Promise(resolve => { pending[url.split('/').pop()!] = resolve }) : url === '/admin/proxies/all' ? Promise.resolve({ data: [] }) : base(url)))
    await open()
    await w.get('button[aria-expanded]').trigger('click')
    await at('account-1-edit').trigger('click')
    await at('account-2-edit').trigger('click')
    pending['2']({ data: { id: 2, name: 'second' } }); await flushPromises(); await vi.dynamicImportSettled(); await flushPromises()
    pending['1']({ data: { id: 1, name: 'first' } }); await flushPromises()
    expect(at('account-editor').text()).toBe('second')
  })
  it('explains when the account no longer exists and refreshes the list', async () => {
    const base = api.get.getMockImplementation()!
    api.get.mockImplementation(async (url: string) => {
      if (url === '/admin/accounts/2') { usage = [{ provider_id: 7, in_use: 0, accounts: [member(1, 0)] }]; throw { status: 404, reason: 'ACCOUNT_NOT_FOUND' } }
      return base(url)
    })
    await open()
    await w.get('button[aria-expanded]').trigger('click')
    await at('account-2-edit').trigger('click'); await flushPromises()
    expect(w.get('[role="alert"]').text()).toContain('matureProviders.errors.accountGone')
    expect(w.find('[data-testid="account-2-edit"]').exists()).toBe(false)
    expect(w.find('[data-testid="account-editor"]').exists()).toBe(false)
  })
  it('says what deletion does to the accounts', async () => {
    api.delete.mockResolvedValue({ data: {} })
    await open()
    await at('provider-7-remove').trigger('click')
    expect(w.text()).toContain('matureProviders.removeNoteAccounts {"count":3}')
    await w.findAll('.modal-footer button').at(-1)!.trigger('click'); await flushPromises()
    expect(api.delete).toHaveBeenCalledWith('/admin/providers/7', { data: { revision: 3, confirm: true } })
  })
})

describe('provider form', () => {
  it('fills the name from a pasted console URL and continues to adding accounts', async () => {
    providers = []
    await open()
    expect(w.find('[data-testid="provider-empty"]').exists()).toBe(true)
    await at('provider-add').trigger('click')
    await at('provider-save').trigger('submit')
    expect(w.text()).toContain('matureProviders.urlRequired')
    expect(api.post).not.toHaveBeenCalled()
    await at('provider-url').setValue('relay.example.com/console/token'); await at('provider-url').trigger('blur')
    await at('provider-limit').setValue('400')
    api.post.mockResolvedValue({ data: { ...provider, id: 8, has_credential: false, name: 'relay.example.com' } })
    await at('provider-save').trigger('submit'); await flushPromises()
    // No sign-in was entered, which the API stores as an empty token login.
    expect(api.post).toHaveBeenCalledWith('/admin/providers', expect.objectContaining({ name: 'relay.example.com', base_url: 'https://relay.example.com', max_concurrency: 400, auth_mode: 'token', account: '' }))
    expect(w.find('[data-testid="paste-keys"]').exists()).toBe(true)
  })
  it('refuses http and half a sign-in', async () => {
    await open()
    await at('provider-add').trigger('click')
    await at('provider-url').setValue('http://relay.example.com')
    await at('provider-secret').setValue('fixture-password')
    await at('provider-save').trigger('submit')
    expect(w.text()).toContain('matureProviders.urlHTTPS')
    expect(w.text()).toContain('matureProviders.accountRequired')
    expect(api.post).not.toHaveBeenCalled()
  })
  it('keeps the draft on a conflict and does not retry the write', async () => {
    api.put.mockRejectedValue({ status: 409, reason: 'PROVIDER_REVISION' })
    await open()
    await at('provider-7-edit').trigger('click')
    await at('provider-name').setValue('My unsaved change')
    await at('provider-save').trigger('submit'); await flushPromises()
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(w.get('[role="alert"]').text()).toContain('matureProviders.errors.conflict')
    expect((at('provider-name').element as HTMLInputElement).value).toBe('My unsaved change')
  })
})

describe('adding accounts', () => {
  it('adds selected upstream keys and skips the ones already here', async () => {
    api.post.mockResolvedValue({ data: { items: [{ index: 0, status: 'created', account_id: 21 }] } })
    await open()
    await at('provider-7-add').trigger('click'); await flushPromises()
    expect(at('key-12').attributes('disabled')).toBeDefined()
    expect(at('key-13').attributes('disabled')).toBeDefined()
    expect(w.find('[data-testid="key-14"]').exists(), 'keys of another platform need another batch').toBe(false)
    await at('pick-all').trigger('change')
    await w.get('input[type="checkbox"][value="5"]').setValue(true)
    await at('add-submit').trigger('click'); await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/admin/providers/7/accounts', { platform: 'openai', group_ids: [5], items: [{ name: 'Nebula-key-11', key_id: '11', api_key: undefined, concurrency: 400 }] }, expect.anything())
    expect(at('add-results').text()).toContain('matureProviders.result.created {"id":21}')
  })
  it('explains each failure and retries only the failed rows', async () => {
    api.post.mockResolvedValueOnce({ data: { items: [{ index: 0, status: 'created', account_id: 21 }, { index: 1, status: 'failed', reason: 'PROVIDER_ACCOUNT_ELSEWHERE', account_id: 3 }] } })
      .mockResolvedValueOnce({ data: { items: [{ index: 0, status: 'linked', account_id: 3 }] } })
    await open()
    await at('provider-7-add').trigger('click'); await flushPromises()
    await at('tab-paste').trigger('click')
    await at('paste-keys').setValue(`one, ${KEY}, 20\nbroken`)
    expect(at('add-submit').attributes('disabled')).toBeDefined()
    await at('paste-keys').setValue(`one, ${KEY}, 20\ntwo, ${KEY2}`)
    expect(at('paste-preview').text()).not.toContain(KEY)
    await at('add-submit').trigger('click'); await flushPromises()
    expect(at('add-results').text()).toContain('matureProviders.errors.keyElsewhere')
    expect(at('add-results').text()).toContain('"id":3')
    await at('retry-failed').trigger('click'); await flushPromises()
    expect(api.post.mock.calls[1][1].items).toEqual([{ name: 'two', key_id: undefined, api_key: KEY2, concurrency: 400 }])
    expect(w.find('[data-testid="retry-failed"]').exists()).toBe(false)
  })
  it('sends long lists in parts and keeps finished rows when a part is lost', async () => {
    api.post.mockImplementationOnce(async (_url: string, body: { items: object[] }) => ({ data: { items: body.items.map((_, index) => ({ index, status: 'created', account_id: index + 1 })) } }))
      .mockRejectedValueOnce({ message: 'network' })
    await open()
    await at('provider-7-add').trigger('click'); await flushPromises()
    await at('tab-paste').trigger('click')
    await at('paste-keys').setValue(Array.from({ length: 60 }, (_, i) => `sk-fixturefixture${String(i).padStart(4, '0')}`).join('\n'))
    await at('add-submit').trigger('click'); await flushPromises()
    expect(api.post.mock.calls.map(c => c[1].items.length)).toEqual([50, 10])
    expect(w.text()).toContain('matureProviders.addedSome {"done":50,"failed":10}')
    expect(w.text()).toContain('matureProviders.errors.network')
    expect(at('retry-failed').text()).toContain('"count":10')
  })
  it('offers a way forward when the upstream refuses the sign-in', async () => {
    keys = Object.assign(new Error('denied'), { reason: 'PROVIDER_LOGIN_FAILED', status: 502 })
    await open()
    await at('provider-7-add').trigger('click'); await flushPromises()
    expect(w.text()).toContain('matureProviders.errors.loginRejected')
    await button('matureProviders.fillLogin').trigger('click'); await flushPromises()
    expect(w.find('[data-testid="provider-save"]').exists()).toBe(true)
  })
})
