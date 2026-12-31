import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import { useAuthStore } from '@/stores/auth'
import type { Account, User } from '@/types'
import CreateAccountModal from '../CreateAccountModal.vue'
import EditAccountModal from '../EditAccountModal.vue'

enableAutoUnmount(afterEach)

const normalize = '[data-testid="openai-images-normalize-response-toggle"]'
const backfill = '[data-testid="openai-images-url-to-b64-json-toggle"]'
const originalAdapter = apiClient.defaults.adapter
const writes: { url: string; body: { extra: Record<string, unknown> } }[] = []

function account(extra: Record<string, unknown> = {}): Account {
  return {
    id: 7, name: 'Images', platform: 'openai', type: 'apikey', status: 'active',
    credentials: { api_key: 'fixture-key', base_url: 'https://upstream.example' },
    extra, concurrency: 1, priority: 1, group_ids: [], proxy_id: null
  } as Account
}

beforeEach(() => {
  localStorage.clear()
  writes.length = 0
  const pinia = createPinia()
  setActivePinia(pinia)
  useAuthStore().user = { id: 41, role: 'admin' } as User

  const fixtures: Record<string, unknown> = {
    '/admin/accounts/7/auth-connections': [],
    '/admin/accounts/7/anti-distillation': { enabled: false, pause_minutes: 5 },
    '/admin/accounts/check-mixed-channel': { has_risk: false },
    '/admin/accounts/management-capabilities': { web_search_enabled: false, account_quota_notify_enabled: false },
    '/admin/proxies/native-ipv6': { configured: false },
    '/admin/custom-apis': { items: [], revision: '' },
    '/admin/tls-fingerprint-profiles': [],
    '/admin/account-ops/token-guard-v2/encryption': { configured: true, source: 'server_config' }
  }
  // Capture serialized account writes at the HTTP boundary; no gateway is needed.
  apiClient.defaults.adapter = async config => {
    const url = config.url ?? ''
    let data = fixtures[url] ?? {}
    if ((config.method === 'post' && url === '/admin/accounts') ||
        (config.method === 'put' && url === '/admin/accounts/7')) {
      const body = JSON.parse(config.data)
      writes.push({ url, body })
      data = { ...account(), ...body }
    }
    return { config, status: 200, statusText: 'OK', headers: {}, data: { code: 0, data } }
  }
})

afterEach(() => { apiClient.defaults.adapter = originalAdapter })

function options(locale = 'en') {
  return {
    plugins: [createI18n({ legacy: false, locale, warnHtmlMessage: false, messages: { en, zh } })],
    stubs: {
      BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' },
      Icon: true, Select: true, ProxySelector: true, GroupSelector: true, ModelWhitelistSelector: true,
      AccountUpstreamChannelBinding: true, UpstreamChannelSelector: true, UpstreamCostGuardCard: true
    }
  }
}

async function choose(wrapper: VueWrapper, label: string) {
  const option = wrapper
    .findAll('[data-tour="account-form-platform"] button, [data-tour="account-form-type"] button')
    .find(button => button.text().startsWith(label))
  if (!option) throw new Error('Missing form option: ' + label)
  await option.trigger('click')
  await flushPromises()
}

async function createModal() {
  const wrapper = mount(CreateAccountModal, {
    props: { show: true, groups: [], proxies: [] }, global: options()
  })
  await choose(wrapper, 'OpenAI')
  await choose(wrapper, 'API Key')
  await wrapper.get('[data-tour="account-form-name"]').setValue('Images')
  await wrapper.get('#create-account-form input[type="password"]').setValue('fixture-key')
  return wrapper
}

function editModal(extra: Record<string, unknown>, locale = 'en') {
  return mount(EditAccountModal, {
    props: { show: true, groups: [], proxies: [], account: account(extra) }, global: options(locale)
  })
}

async function submit(wrapper: VueWrapper, url: string) {
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(writes.map(write => write.url)).toEqual([url])
  return writes[0].body.extra
}

describe('OpenAI API key Images responses', () => {
  it.each([
    { strict: false, legacy: false },
    { strict: true, legacy: false },
    { strict: false, legacy: true },
    { strict: true, legacy: true }
  ])('creates with independent flags: %j', async ({ strict, legacy }) => {
    const wrapper = await createModal()
    expect(wrapper.get(normalize).attributes('aria-checked')).toBe('false')
    expect(wrapper.get(backfill).attributes('aria-checked')).toBe('false')
    if (legacy) await wrapper.get(backfill).trigger('click')
    if (strict) await wrapper.get(normalize).trigger('click')

    const extra = await submit(wrapper, '/admin/accounts')
    if (strict) expect(extra.images_normalize_response).toBe(true)
    else expect(extra).not.toHaveProperty('images_normalize_response')
    if (legacy) expect(extra.images_url_to_b64_json).toBe(true)
    else expect(extra).not.toHaveProperty('images_url_to_b64_json')
  })

  it.each([
    { saved: undefined, enabled: false },
    { saved: false, enabled: false },
    { saved: 'true', enabled: false },
    { saved: true, enabled: true }
  ])('edits strict mode from $saved without changing URL backfill or other keys', async ({ saved, enabled }) => {
    const wrapper = editModal({ images_normalize_response: saved, images_url_to_b64_json: true, unrelated: 7 })
    expect(wrapper.get(normalize).attributes('aria-checked')).toBe(String(enabled))
    await wrapper.get(normalize).trigger('click')
    expect(wrapper.get(backfill).attributes('aria-checked')).toBe('true')

    const extra = await submit(wrapper, '/admin/accounts/7')
    expect(extra).toMatchObject({ images_url_to_b64_json: true, unrelated: 7 })
    if (enabled) expect(extra).not.toHaveProperty('images_normalize_response')
    else expect(extra.images_normalize_response).toBe(true)
  })

  it('keeps strict mode enabled when only URL backfill is disabled', async () => {
    const wrapper = editModal({ images_normalize_response: true, images_url_to_b64_json: true })
    await wrapper.get(backfill).trigger('click')
    const extra = await submit(wrapper, '/admin/accounts/7')
    expect(extra.images_normalize_response).toBe(true)
    expect(extra).not.toHaveProperty('images_url_to_b64_json')
  })

  it('hides the settings for OAuth and resets both on a platform change', async () => {
    const wrapper = await createModal()
    await wrapper.get(normalize).trigger('click')
    await wrapper.get(backfill).trigger('click')
    await choose(wrapper, 'OAuth')
    expect(wrapper.find(normalize).exists()).toBe(false)
    expect(wrapper.find(backfill).exists()).toBe(false)
    await choose(wrapper, 'Anthropic')
    await choose(wrapper, 'Claude Console')
    expect(wrapper.find(normalize).exists()).toBe(false)
    await choose(wrapper, 'OpenAI')
    await choose(wrapper, 'API Key')
    expect(wrapper.get(normalize).attributes('aria-checked')).toBe('false')
    expect(wrapper.get(backfill).attributes('aria-checked')).toBe('false')
  })

  it('discards an unsaved strict preference when the create dialog is reopened', async () => {
    const wrapper = await createModal()
    await wrapper.get(normalize).trigger('click')
    expect(wrapper.get(normalize).attributes('aria-checked')).toBe('true')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await choose(wrapper, 'OpenAI')
    await choose(wrapper, 'API Key')
    expect(wrapper.get(normalize).attributes('aria-checked')).toBe('false')
  })

  it('loads the current account on reuse, without leaking strict mode to other accounts', async () => {
    const wrapper = editModal({ images_normalize_response: true })
    await wrapper.setProps({ account: { ...account(), type: 'oauth' } })
    expect(wrapper.find(normalize).exists()).toBe(false)
    await wrapper.setProps({ account: { ...account(), platform: 'anthropic' } })
    expect(wrapper.find(normalize).exists()).toBe(false)
    await wrapper.setProps({ account: account({ images_url_to_b64_json: true }) })
    expect(wrapper.get(normalize).attributes('aria-checked')).toBe('false')
    const extra = await submit(wrapper, '/admin/accounts/7')
    expect(extra.images_url_to_b64_json).toBe(true)
    expect(extra).not.toHaveProperty('images_normalize_response')
  })

  it('shares one dismissible notice across both dialogs without toggling strict mode', async () => {
    const create = await createModal()
    const edit = editModal({})
    const notice = (wrapper: VueWrapper) => wrapper.findAllComponents(NewFeatureBadge)
      .find(badge => badge.props('noticeId') === 'openai-images-normalize-response-v1')
    expect(notice(edit)?.find('button').exists()).toBe(true)
    await notice(create)?.get('button').trigger('click')
    expect(notice(create)?.find('button').exists()).toBe(false)
    expect(notice(edit)?.find('button').exists()).toBe(false)
    expect(create.get(normalize).attributes('aria-checked')).toBe('false')
    expect(writes).toEqual([])
  })

  it.each([
    ['en', 'strict', 'non-streaming', 'not billed'],
    ['zh', '严格模式', '非流式', '不按成功请求计费']
  ])('explains the non-streaming contract in %s', (locale, title, scope, billing) => {
    const wrapper = editModal({}, locale)
    const control = wrapper.get(normalize)
    expect(control.attributes('aria-label')).toContain(title)
    const hint = wrapper.get('#' + control.attributes('aria-describedby')).text()
    for (const detail of [scope, 'created', 'response_format=url', 'b64_json', billing]) {
      expect(hint).toContain(detail)
    }
  })
})
