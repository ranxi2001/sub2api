import { supplierAccounts } from '@/api/supplierAccounts'
vi.mock('@/components/common/NewFeatureBadge.vue', () => ({ default: { template: '<span />' } }))
vi.mock('@/api/admin/upstreamChannels', () => ({ listUpstreamChannels: vi.fn(), readChannelBindings: vi.fn(), bindChannelAccounts: vi.fn() }))
import { readChannelBindings, listUpstreamChannels } from '@/api/admin/upstreamChannels'
import UpstreamChannelSelector from '../UpstreamChannelSelector.vue'
import { deleteTwoFALogin, getTwoFALogin, startTwoFALogin } from '@/api/admin/openaiRelogin'

vi.mock('@/api/admin/openaiRelogin', async original => ({
  ...await original<typeof import('@/api/admin/openaiRelogin')>(),
  startTwoFALogin: vi.fn(), getTwoFALogin: vi.fn(), deleteTwoFALogin: vi.fn(),
}))

vi.mock('@/api/admin/credentialEncryption', () => ({
  getCredentialEncryption: vi.fn().mockResolvedValue({ configured: true, source: 'server_config' }),
  initializeCredentialEncryption: vi.fn(),
}))
import { defineComponent } from 'vue'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  BUILTIN_PLATFORM_CATALOG,
  resetPlatformCatalog,
  setPlatformCatalog,
} from '@/constants/platformCatalog'

enableAutoUnmount(afterEach)

const {
  createAccountMock,
  ipv6,
  generateAuthUrlMock,
  exchangeCodeMock,
  refreshOpenAITokenMock,
  probeUpstreamBillingMock,
  previewUpstreamGroup,
  syncUpstreamModelsMock,
  showWarningMock,
  importCodexSessionMock,
  createOpenAICodexPATMock,
  createCredentialOperationsMock,
  authIsSimpleMode,
} = vi.hoisted(() => ({
  createAccountMock: vi.fn(),
  ipv6: { admin: false, observer: false, status: vi.fn(), allocate: vi.fn(), generate: vi.fn(), exchange: vi.fn() },
  generateAuthUrlMock: vi.fn(),
  exchangeCodeMock: vi.fn(),
  refreshOpenAITokenMock: vi.fn(),
  probeUpstreamBillingMock: vi.fn(),
  previewUpstreamGroup: vi.fn(),
  syncUpstreamModelsMock: vi.fn(),
  showWarningMock: vi.fn(),
  importCodexSessionMock: vi.fn(),
  createOpenAICodexPATMock: vi.fn(),
  createCredentialOperationsMock: vi.fn(),
  authIsSimpleMode: { value: true },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showWarning: showWarningMock,
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    get isAdmin() { return ipv6.admin },
    get isObserver() { return ipv6.observer },
    get isSimpleMode() {
      return authIsSimpleMode.value
    },
  }),
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    proxies: {
      getNativeIpv6Status: ipv6.status,
      allocateNativeIpv6: ipv6.allocate,
      getProxyAccounts: vi.fn().mockResolvedValue([]),
      testProxy: vi.fn().mockResolvedValue({ success: true, message: 'Connected', latency_ms: 12 }),
    },
    accounts: {
      getManagementCapabilities: vi.fn().mockResolvedValue({ web_search_enabled: false, account_quota_notify_enabled: false }),
      create: createAccountMock,
      generateAuthUrl: generateAuthUrlMock,
      exchangeCode: exchangeCodeMock,
      refreshOpenAIToken: refreshOpenAITokenMock,
      probeUpstreamBilling: probeUpstreamBillingMock,
      previewUpstreamGroup,
      syncUpstreamModels: syncUpstreamModelsMock,
      checkMixedChannelRisk: vi.fn().mockResolvedValue({ has_risk: false }),
      importCodexSession: importCodexSessionMock,
      createOpenAICodexPAT: createOpenAICodexPATMock,
    },
    gemini: { generateAuthUrl: ipv6.generate, exchangeCode: ipv6.exchange, getCapabilities: vi.fn().mockResolvedValue({}) },
    grok: { generateAuthUrl: ipv6.generate, exchangeCode: ipv6.exchange },
    antigravity: {
      generateAuthUrl: ipv6.generate,
      exchangeCode: ipv6.exchange,
      refreshAntigravityToken: vi.fn().mockResolvedValue({ access_token: 'test-access-token' }),
    },
    settings: {
      getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false, providers: [] }),
      getSettings: vi.fn().mockResolvedValue({}),
    },
    tlsFingerprintProfiles: {
      list: vi.fn().mockResolvedValue([]),
    },
  },
}))

vi.mock('@/api/admin/accounts', () => ({
  getAntigravityDefaultModelMapping: vi.fn().mockResolvedValue([]),
  accountsAPI: { syncUpstreamModels: vi.fn(), syncUpstreamModelsPreview: vi.fn() },
}))

vi.mock('@/api/admin/accountTokenGuardV2', () => ({
  createTokenGuardV2Account: createCredentialOperationsMock,
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

import CreateAccountModal from '../CreateAccountModal.vue'
import ModelWhitelistSelector from '../ModelWhitelistSelector.vue'
import { accountsAPI } from '@/api/admin/accounts'
import BPSProxyRoutingSettings from '../BPSProxyRoutingSettings.vue'
import OpenAITwoFAImport from '../OpenAITwoFAImport.vue'

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: { show: { type: Boolean, default: false } },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
})

const OAuthAuthorizationFlowStub = defineComponent({
  name: 'OAuthAuthorizationFlow',
  props: {
    showManualOption: Boolean,
    showCodexSessionImportOption: Boolean,
    showAgentIdentityOption: Boolean,
    showCodexPatOption: Boolean,
    initialInputMethod: String,
    error: String,
  },
  data: () => ({ inputMethod: 'manual', authCode: '', oauthState: '' }),
  methods: {
    reset() {
      this.authCode = ''
      this.oauthState = ''
    },
  },
  emits: ['generate-url', 'validate-refresh-token', 'validate-mobile-refresh-token', 'import-codex-session', 'import-codex-pat'],
  template: `
    <div>
      <p>{{ error }}</p>
      <button data-testid="import-codex-session" @click="$emit('import-codex-session', 'session-json')">session</button>
      <button data-testid="import-codex-pat" @click="$emit('import-codex-pat', 'pat-token')">pat</button>
    </div>
  `,
})

const GroupSelectorStub = defineComponent({
  name: 'GroupSelector',
  props: {
    modelValue: {
      type: Array,
      default: () => [],
    },
  },
  emits: ['update:modelValue'],
  template: `
    <button
      type="button"
      data-testid="select-pricing-groups"
      @click="$emit('update:modelValue', [1, 2])"
    >
      groups
    </button>
  `,
})

const ModelWhitelistSelectorStub = defineComponent({
  name: 'ModelWhitelistSelector',
  props: {
    modelValue: {
      type: Array,
      default: () => [],
    },
    modelMappings: {
      type: Array,
      default: () => [],
    },
    platform: String,
    syncCredentials: Object,
  },
  emits: ['update:modelValue', 'update:modelMappings', 'upstream-synced'],
  template: `<button
    type="button"
    data-testid="model-whitelist-selector"
    @click="$emit('update:modelValue', ['public-glm']); $emit('upstream-synced')"
  >models</button>`,
})

function mountModal(groups: any[] = [], realDialog = false, proxies: any[] = [], realGatewayControls = false, supplier = false) {
  return mount(CreateAccountModal, {
    attachTo: realDialog ? document.body : undefined,
    props: { show: true, proxies, groups, supplier },
    global: {
      stubs: {
        BaseDialog: realDialog ? false : BaseDialogStub,
        teleport: true,
        OAuthAuthorizationFlow: OAuthAuthorizationFlowStub,
        ConfirmDialog: true,
        Select: true,
        Icon: true,
        PlatformIcon: true,
        ProxySelector: !ipv6.admin,
        ProxyAdBanner: true,
        GroupSelector: realGatewayControls ? false : GroupSelectorStub,
        ModelWhitelistSelector: realGatewayControls ? false : ModelWhitelistSelectorStub,
        QuotaLimitCard: true,
      },
    },
  })
}

async function selectButtonByText(wrapper: ReturnType<typeof mountModal>, text: string) {
  const button = wrapper.findAll('button').find((candidate) => candidate.text().includes(text))
  expect(button).toBeDefined()
  await button?.trigger('click')
  await flushPromises()
}

async function submitApiKeyAccount(
  platform: 'openai' | 'anthropic',
  enableLongContextBilling = false,
  disableUpstreamBillingProbe = false,
  enableResponseTierBilling = false
) {
  const wrapper = mountModal()
  await selectButtonByText(wrapper, platform === 'openai' ? 'OpenAI' : 'admin.accounts.claudeConsole')
  if (platform === 'openai') {
    await selectButtonByText(wrapper, 'API Key')
  }
  await wrapper.get('form#create-account-form input[type="text"]').setValue(`${platform} account`)
  await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
  if (enableLongContextBilling) {
    await wrapper.get('[data-testid="openai-long-context-billing-toggle"]').trigger('click')
  }
  if (enableResponseTierBilling) {
    await wrapper.get('[data-testid="create-openai-ultrafast-billing-toggle"]').trigger('click')
  }
  if (disableUpstreamBillingProbe) {
    await wrapper.get('[data-testid="upstream-billing-auto-probe"]').trigger('click')
  }
  await wrapper.get('form#create-account-form').trigger('submit.prevent')
  await flushPromises()
  return wrapper
}

async function openCodexImportStep(toggleClicks = 0) {
  const wrapper = mountModal()
  await selectButtonByText(wrapper, 'OpenAI')
  for (let click = 0; click < toggleClicks; click += 1) {
    await wrapper.get('[data-testid="openai-long-context-billing-toggle"]').trigger('click')
  }
  await wrapper.get('form#create-account-form input[type="text"]').setValue('Codex import')
  await wrapper.get('form#create-account-form').trigger('submit.prevent')
  return wrapper
}

async function prepareWSAcceleration(clicks = 0) {
  const wrapper = mountModal()
  await selectButtonByText(wrapper, 'OpenAI')
  for (let i = 0; i < clicks; i += 1) {
    await wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').trigger('click')
  }
  await wrapper.get('form#create-account-form input[type="text"]').setValue('WS SSE account')
  return wrapper
}

function expectWSAcceleration(extra: unknown, enabled: boolean) {
  if (enabled) {
    expect(extra).toHaveProperty('openai_oauth_ws_sse_acceleration', true)
  } else {
    expect(extra).not.toHaveProperty('openai_oauth_ws_sse_acceleration')
  }
}

describe('CreateAccountModal native IPv6', () => {
  const status = { configured: true, available: true, auto_assign: true }
  const exit = { id: 61, name: 'Exit', protocol: 'ipv6', host: '2001:db8::61', port: 0, status: 'active' }
  beforeEach(() => {
    ipv6.admin = true
    ipv6.status.mockReset().mockResolvedValue(status)
    ipv6.allocate.mockReset().mockResolvedValue(exit)
    const login = { auth_url: '/authorize', session_id: 'fixture', state: 'fixture' }
    ipv6.generate.mockReset().mockResolvedValue(login)
    ipv6.exchange.mockReset().mockResolvedValue({})
    generateAuthUrlMock.mockReset().mockResolvedValue(login)
    exchangeCodeMock.mockReset().mockResolvedValue({})
    createAccountMock.mockReset().mockResolvedValue({ id: 7 })
    probeUpstreamBillingMock.mockReset().mockResolvedValue({})
  })
  afterEach(() => { ipv6.admin = false; ipv6.observer = false })

  async function next(wrapper: ReturnType<typeof mountModal>) {
    await wrapper.get('[data-tour="account-form-name"]').setValue('Fixture')
    await wrapper.get('#create-account-form').trigger('submit.prevent')
    await flushPromises()
    return wrapper.getComponent(OAuthAuthorizationFlowStub)
  }

  it.each([
    { configured: false, available: false, auto_assign: false },
    { configured: true, available: true, auto_assign: false }
  ])('keeps the original null payload and label when automatic assignment is off (%j)', async config => {
    ipv6.status.mockResolvedValue(config)
    const wrapper = await submitApiKeyAccount('anthropic')
    expect(wrapper.get('.select-trigger').text()).toBe('admin.accounts.noProxy')
    await wrapper.get('.select-trigger').trigger('click')
    expect(wrapper.find('[data-testid="proxy-direct"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="allocate-ipv6"]').exists()).toBe(config.configured)
    expect(createAccountMock.mock.calls[0][0]).toHaveProperty('proxy_id', null)
    expect(ipv6.allocate).not.toHaveBeenCalled()
  })

  it('omits the unselected proxy for an API key, even when the same platform has an OAuth pool', async () => {
    ipv6.status.mockResolvedValue({ ...status, static_pool_platform: 'openai' })
    const wrapper = await submitApiKeyAccount('openai')
    expect(wrapper.get('.select-trigger').text()).toBe('admin.accounts.autoAssignIpv6')
    expect(createAccountMock.mock.calls[0][0]).not.toHaveProperty('proxy_id')
    expect(ipv6.allocate).not.toHaveBeenCalled()
  })

  it.each(['Anthropic', 'OpenAI', 'Gemini', 'Antigravity', 'Grok'])(
    'allocates once before %s authorization and uses that exit for exchange and creation', async platform => {
      const wrapper = mountModal()
      await selectButtonByText(wrapper, platform)
      expect(wrapper.get('.select-trigger').text()).toBe('admin.accounts.autoAssignIpv6')
      const flow = await next(wrapper)
      const common = platform === 'OpenAI' || platform === 'Anthropic'
      const generate = common ? generateAuthUrlMock : ipv6.generate
      const exchange = common ? exchangeCodeMock : ipv6.exchange
      let finish!: (proxy: typeof exit) => void
      ipv6.allocate.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      flow.vm.$emit('generate-url')
      flow.vm.$emit('generate-url')
      await flushPromises()
      expect(ipv6.allocate).toHaveBeenCalledOnce()
      expect(generate).not.toHaveBeenCalled()
      finish(exit)
      await flushPromises()
      expect(generate).toHaveBeenCalledOnce()
      expect(generate.mock.lastCall?.at(-1)).toMatchObject({ proxy_id: 61 })
      flow.vm.$emit('generate-url')
      await flushPromises()
      expect(ipv6.allocate).toHaveBeenCalledOnce()
      expect(generate.mock.lastCall?.at(-1)).toMatchObject({ proxy_id: 61 })
      flow.vm.authCode = 'fixture'
      flow.vm.oauthState = 'fixture'
      await flushPromises()
      await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
      expect(exchange.mock.lastCall?.at(-1)).toMatchObject({ proxy_id: 61 })
      expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({ proxy_id: 61 }))
    })

  it('keeps direct explicit through OAuth and submits zero on creation', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('.select-trigger').trigger('click')
    await wrapper.get('[data-testid="proxy-direct"]').trigger('click')
    expect(wrapper.get('.select-trigger').text()).toBe('admin.accounts.directConnection')
    const flow = await next(wrapper)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(generateAuthUrlMock).toHaveBeenCalledOnce()
    expect(ipv6.allocate).not.toHaveBeenCalled()
    flow.vm.authCode = 'fixture'
    flow.vm.oauthState = 'fixture'
    await flushPromises()
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({ proxy_id: 0 }))
  })

  it('shows a concurrent IPv6 binding conflict after authorization without retrying direct', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    const flow = await next(wrapper)
    flow.vm.$emit('generate-url')
    await flushPromises()
    createAccountMock.mockRejectedValueOnce({ status: 409, message: '该地址已分配给其他账号' })
    flow.vm.authCode = 'fixture'
    flow.vm.oauthState = 'fixture'
    await flushPromises()
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
    expect(flow.props('error')).toBe('该地址已分配给其他账号')
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.lastCall?.[0]).toMatchObject({ proxy_id: 61 })
  })

  it('keeps the allocated exit on returning to the first step and lets a later account pick it after closing', async () => {
    const wrapper = mountModal()
    const flow = await next(wrapper)
    flow.vm.$emit('generate-url')
    await flushPromises()
    await selectButtonByText(wrapper, 'common.back')
    expect(wrapper.get('.select-trigger').text()).toContain('ipv6://[2001:db8::61]')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, proxies: [exit] })
    await flushPromises()
    await wrapper.get('.select-trigger').trigger('click')
    await wrapper.findAll('.select-option').at(-1)!.trigger('click')
    expect(wrapper.get('.select-trigger').text()).toContain('ipv6://[2001:db8::61]')
    expect(ipv6.allocate).toHaveBeenCalledOnce()
    expect(createAccountMock).not.toHaveBeenCalled()
  })

  it('leaves the matching OAuth static pool in charge unless an exit is explicitly selected', async () => {
    ipv6.status.mockResolvedValue({ ...status, static_pool_platform: 'openai' })
    const wrapper = mountModal([], false, [exit])
    await flushPromises()
    expect(wrapper.get('.select-trigger').text()).toBe('admin.accounts.autoAssignIpv6')
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.get('.select-trigger').text()).toBe('admin.accounts.noProxy')
    const flow = await next(wrapper)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(generateAuthUrlMock.mock.lastCall?.[1]).toEqual({})
    await selectButtonByText(wrapper, 'common.back')
    await wrapper.get('.select-trigger').trigger('click')
    await wrapper.findAll('.select-option').at(-1)!.trigger('click')
    const second = await next(wrapper)
    second.vm.$emit('generate-url')
    await flushPromises()
    expect(generateAuthUrlMock.mock.lastCall?.[1]).toEqual({ proxy_id: 61 })
    expect(ipv6.allocate).not.toHaveBeenCalled()
  })

  it('does not allocate in OpenAI request routing mode', async () => {
    const wrapper = mountModal([], false, [{ id: 21, protocol: 'http', name: 'Shared', status: 'active' }])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-21"]').setValue(true)
    const flow = await next(wrapper)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(generateAuthUrlMock.mock.lastCall?.[1]).toEqual({ proxy_mode: 'request', proxy_ids: [21] })
    expect(ipv6.allocate).not.toHaveBeenCalled()
  })

  it.each(['status', 'allocation', 'unavailable'])('stops before login when IPv6 fails at %s', async phase => {
    const message = '出口暂时不可用'
    if (phase === 'status') ipv6.status.mockRejectedValue({ message })
    if (phase === 'allocation') ipv6.allocate.mockRejectedValue({ message })
    if (phase === 'unavailable') ipv6.status.mockResolvedValue({ ...status, available: false, error: message })
    const wrapper = mountModal()
    const flow = await next(wrapper)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(flow.props('error')).toBe(message)
    expect(generateAuthUrlMock).not.toHaveBeenCalled()
    expect(createAccountMock).not.toHaveBeenCalled()
  })

  it('waits for the status read and ignores an allocation completed after closing', async () => {
    let ready!: (value: typeof status) => void
    let finish!: (proxy: typeof exit) => void
    ipv6.status.mockReturnValueOnce(new Promise(resolve => { ready = resolve }))
    ipv6.allocate.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const wrapper = mountModal()
    const flow = await next(wrapper)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(generateAuthUrlMock).not.toHaveBeenCalled()
    ready(status)
    await flushPromises()
    expect(ipv6.allocate).toHaveBeenCalledOnce()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, proxies: [exit] })
    finish(exit)
    await flushPromises()
    expect(generateAuthUrlMock).not.toHaveBeenCalled()
    expect(wrapper.get('.select-trigger').text()).toBe('admin.accounts.autoAssignIpv6')
    await wrapper.get('.select-trigger').trigger('click')
    expect(wrapper.text()).toContain('ipv6://[2001:db8::61]')
  })

  it('does not read the IPv6 configuration or allocate as an observer', async () => {
    ipv6.admin = false
    ipv6.observer = true
    const wrapper = mountModal()
    expect(wrapper.findComponent({ name: 'ProxySelector' }).exists()).toBe(false)
    const flow = await next(wrapper)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(ipv6.status).not.toHaveBeenCalled()
    expect(ipv6.allocate).not.toHaveBeenCalled()
    expect(generateAuthUrlMock).toHaveBeenCalledOnce()
  })
})

describe('CreateAccountModal media entry', () => {
  beforeEach(() => {
    createAccountMock.mockReset().mockResolvedValue({ id: 42, platform: 'openai', type: 'apikey' })
    probeUpstreamBillingMock.mockReset().mockResolvedValue({})
  })
  it.each(['image', 'video'] as const)('creates a %s API Key with media classification and retains its protocol platform', async mediaKind => {
    const wrapper = mountModal()
    await wrapper.setProps({ mediaKind })
    await flushPromises()
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Synthetic media account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-synthetic-media-fixture')
    await wrapper.get('[data-testid="upstream-billing-auto-probe"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const payload = createAccountMock.mock.calls[0][0]
    expect(payload).toMatchObject({ platform: 'openai', type: 'apikey', concurrency: 1000, extra: { media_generation_kind: mediaKind } })
    if (mediaKind === 'video') expect(payload.credentials.openai_capabilities).toEqual(['videos'])
    expect(probeUpstreamBillingMock).not.toHaveBeenCalled()
  })

  it('submits the account stream-only setting on creation', async () => {
    const wrapper = mountModal()
    await wrapper.setProps({ mediaKind: 'image' })
    await flushPromises()
    await wrapper.get('[data-testid="create-stream-only"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Stream-only fixture')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('synthetic-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({ stream_only: true }))
    wrapper.unmount()
  })
})

describe('CreateAccountModal OpenAI long-context billing', () => {
  it('offers one unified single or multiple proxy entry for ordinary OpenAI OAuth', async () => {
    const wrapper = mountModal([], false, [{ id: 11, name: 'Proxy A', status: 'active', expires_at: null }])
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.findAll('[data-testid="openai-proxy-settings"]')).toHaveLength(1)
    expect(wrapper.findAllComponents({ name: 'ProxySelector' })).toHaveLength(1)
    expect(wrapper.find('[data-testid="bps-oauth-models"] [data-testid="bps-proxy-routing"]').exists()).toBe(false)
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    expect(wrapper.findAllComponents({ name: 'ProxySelector' })).toHaveLength(0)
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    expect(wrapper.text()).not.toContain('admin.accounts.openai.bpsProxyRouting')
    expect(wrapper.text()).toContain('admin.accounts.openai.proxyRequestHint')
  })

  it('creates ordinary OAuth with unified request proxies and authorizes through the first usable selected proxy', async () => {
    const wrapper = mountModal([], false, [
      { id: 11, name: 'Proxy A', status: 'active', expires_at: null },
      { id: 22, name: 'Proxy B', status: 'active', expires_at: null },
      { id: 45, name: 'Previous single proxy', status: 'active', expires_at: null },
    ])
    await selectButtonByText(wrapper, 'OpenAI')
    wrapper.getComponent({ name: 'ProxySelector' }).vm.$emit('update:modelValue', 45)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Ordinary proxy group')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-22"]').setValue(true)
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(generateAuthUrlMock).toHaveBeenLastCalledWith('/admin/openai/generate-auth-url', { proxy_mode: 'request', proxy_ids: [22, 11] })
    exchangeCodeMock.mockResolvedValueOnce({ access_token: 'ordinary-at', refresh_token: 'ordinary-rt', expires_at: 1900000000 })
    flow.vm.authCode = 'code'
    flow.vm.oauthState = 'state'
    await flushPromises()
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
    expect(exchangeCodeMock).toHaveBeenLastCalledWith('/admin/openai/exchange-code', expect.objectContaining({ proxy_mode: 'request', proxy_ids: [22, 11] }))
    expect(exchangeCodeMock.mock.lastCall?.[1]).not.toHaveProperty('proxy_id')
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({ proxy_id: 45, extra: expect.objectContaining({ openai_proxy_mode: 'request', openai_proxy_ids: [22, 11] }) }))
  })

  it.each(['expired', 'removed', 'host', 'port', 'protocol', 'credentials', 'inactive'])('requires new authorization when its original request proxy is %s even if another selected proxy is usable', async change => {
    const proxies = [
      { id: 11, name: 'Original exit', protocol: 'http', host: 'original.example.test', port: 8080, status: 'active', expires_at: null },
      { id: 22, name: 'Other exit', protocol: 'http', host: 'other.example.test', port: 8080, status: 'active', expires_at: null },
    ]
    generateAuthUrlMock.mockResolvedValueOnce({
      auth_url: 'https://example.test/auth?state=test-state', session_id: 'test-session', proxy_id: 11,
    })
    const wrapper = mountModal([], false, proxies)
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Fixed authorization exit')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    await wrapper.get('[data-testid="bps-proxy-22"]').setValue(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.$emit('generate-url')
    await flushPromises()
    const changes = {
      expired: { expires_at: '2000-01-01T00:00:00Z' },
      host: { host: 'replacement.example.test' },
      port: { port: 9000 },
      protocol: { protocol: 'socks5' },
      credentials: { username: 'different-user' },
      inactive: { status: 'inactive' },
      removed: {},
    }
    await wrapper.setProps({ proxies: change === 'removed' ? [proxies[1]] : [{ ...proxies[0], ...changes[change as keyof typeof changes] }, proxies[1]] })
    await flow.setData({ authCode: 'test-code' })
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
    expect(exchangeCodeMock).not.toHaveBeenCalled()
    expect(createAccountMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('admin.accounts.openai.proxyAuthorizationChanged')
  })

  it('retains the actual server-selected authorization exit when it differs from the first local candidate', async () => {
    generateAuthUrlMock.mockResolvedValueOnce({
      auth_url: 'https://example.test/auth?state=test-state', session_id: 'test-session', proxy_mode: 'request', proxy_id: 22,
    })
    const wrapper = mountModal([], false, [
      { id: 11, name: 'First candidate', protocol: 'http', host: 'first.example.test', port: 8080, status: 'active', expires_at: null },
      { id: 22, name: 'Server-selected exit', protocol: 'http', host: 'selected.example.test', port: 8080, status: 'active', expires_at: null },
    ])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Server-selected authorization')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    await wrapper.get('[data-testid="bps-proxy-22"]').setValue(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.$emit('generate-url')
    await flushPromises()
    await flow.setData({ authCode: 'test-code' })
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
    expect(exchangeCodeMock).toHaveBeenCalledWith('/admin/openai/exchange-code', {
      code: 'test-code', session_id: 'test-session', state: 'test-state', proxy_mode: 'request', proxy_ids: [11, 22],
    })
    expect(createAccountMock).toHaveBeenCalledTimes(1)
  })

  it.each(['single', 'request'] as const)('requires fresh authorization after switching away from %s mode', async initialMode => {
    const wrapper = mountModal([], false, [
      { id: 11, name: 'Selected exit', protocol: 'http', host: 'selected.example.test', port: 8080, status: 'active', expires_at: null },
    ])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Changed authorization mode')
    if (initialMode === 'request') {
      await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
      await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
      await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    }
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    wrapper.getComponent(OAuthAuthorizationFlowStub).vm.$emit('generate-url')
    await flushPromises()
    await selectButtonByText(wrapper, 'common.back')
    const nextMode = initialMode === 'single' ? 'request' : 'single'
    await wrapper.get(`[data-testid="openai-proxy-mode-${nextMode}"]`).setValue()
    if (nextMode === 'request') {
      await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
      await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    }
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await wrapper.getComponent(OAuthAuthorizationFlowStub).setData({ authCode: 'old-code' })
    const complete = wrapper.findAll('button').find(button => button.text().includes('admin.accounts.oauth.completeAuth'))!
    expect(complete.attributes('disabled')).toBeDefined()
    await complete.trigger('click')
    expect(exchangeCodeMock).not.toHaveBeenCalled()
    expect(createAccountMock).not.toHaveBeenCalled()
  })

  it.each(['pat', 'agent_identity'])('blocks unsupported %s imports in request mode instead of falling back to the single proxy', async method => {
    const wrapper = mountModal([], false, [{ id: 11, name: 'Request proxy', status: 'active', expires_at: null }])
    await selectButtonByText(wrapper, 'OpenAI')
    wrapper.getComponent({ name: 'ProxySelector' }).vm.$emit('update:modelValue', 45)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Unsupported import')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    if (method === 'pat') await wrapper.get('[data-testid="import-codex-pat"]').trigger('click')
    else flow.vm.$emit('import-codex-session', JSON.stringify({ auth_mode: 'agentIdentity', agent_identity: {} }))
    await flushPromises()
    expect(createOpenAICodexPATMock).not.toHaveBeenCalled()
    expect(importCodexSessionMock).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('admin.accounts.openai.proxyUnsupportedImport')
  })

  it('blocks authorization and session import if the selected proxy group becomes unavailable', async () => {
    const wrapper = mountModal([], false, [{ id: 11, name: 'Request proxy', status: 'active', expires_at: null }])
    await selectButtonByText(wrapper, 'OpenAI')
    wrapper.getComponent({ name: 'ProxySelector' }).vm.$emit('update:modelValue', 45)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Unavailable group')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await wrapper.setProps({ proxies: [{ id: 11, name: 'Expired', status: 'active', expires_at: '2000-01-01T00:00:00Z' }] })
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.$emit('generate-url')
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(generateAuthUrlMock).not.toHaveBeenCalled()
    expect(importCodexSessionMock).not.toHaveBeenCalled()
    expect(createAccountMock).not.toHaveBeenCalled()
  })

  it('rechecks proxy expiration at authorization time even when the catalog has not changed', async () => {
    const now = vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-11-16T00:00:00Z'))
    try {
      const wrapper = mountModal([], false, [{ id: 11, name: 'Expiring proxy', status: 'active', expires_at: '2026-11-16T00:01:00Z' }])
      await selectButtonByText(wrapper, 'OpenAI')
      await wrapper.get('form#create-account-form input[type="text"]').setValue('Expiring group')
      await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
      await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
      await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      now.mockReturnValue(Date.parse('2026-11-16T00:02:00Z'))
      wrapper.getComponent(OAuthAuthorizationFlowStub).vm.$emit('generate-url')
      await flushPromises()
      expect(generateAuthUrlMock).not.toHaveBeenCalled()
    } finally { now.mockRestore() }
  })

  it('explains that first-time 2FA login requires single mode and permits request distribution after import', async () => {
    const wrapper = mountModal([], false, [{ id: 11, name: 'Request proxy', status: 'active', expires_at: null }])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-two-fa"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('2FA import')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    expect(wrapper.get('[data-testid="openai-proxy-two-fa-hint"]').text()).toBe('admin.accounts.openai.proxyTwoFAFirstImport')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    expect(wrapper.findComponent(OpenAITwoFAImport).exists()).toBe(false)
    expect(startTwoFALogin).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="openai-proxy-mode-single"]').setValue()
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    expect(wrapper.findComponent(OpenAITwoFAImport).exists()).toBe(true)
  })
  it('leaves upstream response-tier billing disabled by default', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty(
      'openai_response_tier_billing_enabled'
    )
  })

  it('enables upstream UltraFast billing for every model on a new API-key account', async () => {
    await submitApiKeyAccount('openai', false, false, true)

    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
      platform: 'openai',
      type: 'apikey',
      extra: expect.objectContaining({ openai_response_tier_billing_enabled: true })
    }))
  })

  it('offers the cache TTL billing-from-request switch only for Anthropic API-key accounts', async () => {
    const wrapper = mountModal()
    expect(wrapper.find('[data-testid="cache-ttl-billing-from-request-toggle"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'admin.accounts.claudeConsole')
    const toggle = wrapper.get('[data-testid="cache-ttl-billing-from-request-toggle"]')
    expect(toggle.classes()).not.toContain('bg-primary-600')
    await toggle.trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Relay with TTL billing')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
      platform: 'anthropic', type: 'apikey',
      extra: expect.objectContaining({ cache_ttl_billing_from_request: true })
    }))
  })

  it('saves extra image models only for OpenAI API-key accounts', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.find('[data-testid="extra-image-models"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Images example')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="extra-image-model-ids"]').setValue(' my-nai, my-nai ')
    await wrapper.get('[data-testid="extra-image-model-prefixes"]').setValue('nai-diffusion-')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
      platform: 'openai', type: 'apikey',
      extra: expect.objectContaining({ extra_image_models: ['my-nai'], extra_image_model_prefixes: ['nai-diffusion-'] })
    }))
  })

  it('offers WS SSE acceleration for OpenAI OAuth even while WS mode is off', async () => {
    const wrapper = mountModal()
    expect(wrapper.find('[data-testid="create-openai-ws-sse-acceleration"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.get('[data-testid="create-openai-ws-mode"]').exists()).toBe(true)
    const toggle = wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]')
    expect(toggle.attributes('role')).toBe('switch')
    expect(toggle.attributes('type')).toBe('button')
    expect(toggle.attributes('aria-label')).toBe('admin.accounts.openai.wsSseAcceleration')
    expect(wrapper.getComponent('[data-testid="create-openai-ws-mode"] select-stub').props('modelValue')).toBe('off')
    expect(toggle.attributes('aria-checked')).toBe('false')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-checked')).toBe('true')
    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.find('[data-testid="create-openai-ws-sse-acceleration"]').exists()).toBe(false)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('API key without OAuth options')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('openai_oauth_ws_sse_acceleration')
  })

  it.each([0, 1, 2].flatMap(clicks =>
    ['session', 'pat', 'agent_identity'].map(method => ({ clicks, method }))
  ))('persists only an explicit WS SSE opt-in for $method after $clicks clicks', async ({ clicks, method }) => {
    const wrapper = await prepareWSAcceleration(clicks)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    if (method === 'agent_identity') {
      await flow.setData({ inputMethod: 'agent_identity' })
      flow.vm.$emit('import-codex-session', JSON.stringify({
        auth_mode: 'agentIdentity', agent_identity: { agent_runtime_id: 'runtime' },
      }))
    } else {
      await wrapper.get(`[data-testid="import-codex-${method}"]`).trigger('click')
    }
    await flushPromises()
    const importMock = method === 'pat' ? createOpenAICodexPATMock : importCodexSessionMock
    expect(importMock).toHaveBeenCalledTimes(1)
    const extra = importMock.mock.calls[0]?.[0]?.extra
    expectWSAcceleration(extra, clicks === 1)
    expect(extra).toMatchObject({
      openai_oauth_responses_websockets_v2_mode: 'off',
      openai_oauth_responses_websockets_v2_enabled: false,
    })
    expect(wrapper.emitted('created')).toHaveLength(1)
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it.each([0, 1, 2])('preserves OAuth metadata and the WS SSE opt-in after %i clicks', async (clicks) => {
    const wrapper = await prepareWSAcceleration(clicks)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.$emit('generate-url')
    await flushPromises()
    await flow.setData({ authCode: ' test-code ' })
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')

    expect(exchangeCodeMock).toHaveBeenCalledWith('/admin/openai/exchange-code', {
      code: 'test-code', session_id: 'test-session', state: 'test-state',
    })
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload).toMatchObject({
      platform: 'openai', type: 'oauth',
      credentials: { access_token: 'test-access', refresh_token: 'test-refresh', email: 'user@example.com' },
      extra: { email: 'user@example.com', name: 'Account owner', privacy_mode: 'training_disabled' },
    })
    expectWSAcceleration(payload.extra, clicks === 1)
    expect(wrapper.emitted('created')).toHaveLength(1)
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('forwards proxy catalog loading, failure and retry without changing the BPS selection or OAuth proxy', async () => {
    const proxies = [
      { id: 11, name: 'Request proxy', protocol: 'http', host: 'request.example.test', port: 8080, status: 'active', expires_at: null },
      { id: 45, name: 'OAuth proxy', protocol: 'http', host: 'oauth.example.test', port: 8080, status: 'active', expires_at: null },
    ]
    const wrapper = mountModal([], false, proxies)
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-bps-oauth"]').trigger('click')
    wrapper.getComponent({ name: 'ProxySelector' }).vm.$emit('update:modelValue', 45)
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    const picker = wrapper.getComponent(BPSProxyRoutingSettings)
    const selections = picker.emitted('update:proxyIds')?.length ?? 0

    await wrapper.setProps({ proxiesLoading: true, proxies: [] })
    expect(picker.props('loading')).toBe(true)
    expect(wrapper.get('[data-testid="bps-proxy-trigger"]').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ proxiesLoading: false, proxiesLoadError: true })
    expect(picker.props('loadError')).toBe(true)
    expect(wrapper.text()).toContain('admin.accounts.openai.bpsProxyLoadFailed')
    await wrapper.get('[data-testid="bps-proxy-catalog-retry"]').trigger('click')
    expect(wrapper.emitted('retry-proxies')).toHaveLength(1)
    await wrapper.setProps({ proxiesLoadError: false, proxies })
    expect(picker.props('proxyIds')).toEqual([11])
    expect(picker.emitted('update:proxyIds')).toHaveLength(selections)
    expect(wrapper.getComponent({ name: 'OpenAIProxySettings' }).props('singleProxyId')).toBe(45)
    expect(wrapper.find('[data-testid="bps-proxy-catalog-retry"]').exists()).toBe(false)
  })

  it('creates a BPS account with the explicitly selected proxy group', async () => {
    const wrapper = mountModal([], false, [
      { id: 11, name: 'Proxy A', status: 'active', expires_at: null },
      { id: 22, name: 'Proxy B', status: 'active', expires_at: null },
      { id: 33, name: 'Proxy C', status: 'active', expires_at: null },
    ])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-bps-oauth"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('BPS proxy group')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    await wrapper.get('[data-testid="bps-proxy-22"]').setValue(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.$emit('generate-url')
    await flushPromises()
    exchangeCodeMock.mockResolvedValueOnce({ access_token: 'excel-at', refresh_token: 'excel-rt', client_id: 'app_fnr0pYvVwwFDocDumLG3H2Bp', expires_at: 1900000000 })
    flow.vm.authCode = 'code'
    flow.vm.oauthState = 'state'
    await flushPromises()
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
      proxy_id: null,
      extra: expect.objectContaining({ openai_excel_bps: true, openai_proxy_mode: 'request', openai_proxy_ids: [11, 22] }),
    }))
  })

  it('requires a selected proxy before starting BPS request mode authorization', async () => {
    const wrapper = mountModal([], false, [{ id: 11, name: 'Proxy A', status: 'active', expires_at: null }])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-bps-oauth"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('BPS empty proxy group')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(wrapper.findComponent(OAuthAuthorizationFlowStub).exists()).toBe(false)
    expect(generateAuthUrlMock).not.toHaveBeenCalled()
    expect(createAccountMock).not.toHaveBeenCalled()
  })

  it('does not carry the BPS request proxy group into an API-key account', async () => {
    const wrapper = mountModal([], false, [{ id: 11, name: 'Proxy A', status: 'active', expires_at: null }])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-bps-oauth"]').trigger('click')
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.find('[data-testid="bps-proxy-routing"]').exists()).toBe(false)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Unrelated API key')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload.type).toBe('apikey')
    expect(payload.extra).not.toHaveProperty('openai_excel_bps_proxy_mode')
    expect(payload.extra).not.toHaveProperty('openai_excel_bps_proxy_ids')
    expect(payload.extra).not.toHaveProperty('openai_proxy_mode')
    expect(payload.extra).not.toHaveProperty('openai_proxy_ids')
  })

  it('uses the selected BPS group for authorization while retaining the previous single proxy', async () => {
    const wrapper = mountModal([], false, [
      { id: 11, name: 'Request proxy', status: 'active', expires_at: null },
      { id: 45, name: 'OAuth proxy', status: 'active', expires_at: null },
    ])
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-bps-oauth"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('BPS separate proxies')
    wrapper.getComponent({ name: 'ProxySelector' }).vm.$emit('update:modelValue', 45)
    await wrapper.get('[data-testid="openai-proxy-mode-request"]').setValue()
    await wrapper.get('[data-testid="bps-proxy-trigger"]').trigger('click')
    await wrapper.get('[data-testid="bps-proxy-11"]').setValue(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(generateAuthUrlMock).toHaveBeenLastCalledWith('/admin/openai/generate-auth-url', { oauth_client: 'excel', proxy_mode: 'request', proxy_ids: [11] })
    exchangeCodeMock.mockResolvedValueOnce({ access_token: 'excel-at', refresh_token: 'excel-rt', client_id: 'app_fnr0pYvVwwFDocDumLG3H2Bp', expires_at: 1900000000 })
    flow.vm.authCode = 'code'
    flow.vm.oauthState = 'state'
    await flushPromises()
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
    expect(exchangeCodeMock).toHaveBeenLastCalledWith('/admin/openai/exchange-code', expect.objectContaining({ proxy_mode: 'request', proxy_ids: [11] }))
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({ proxy_id: 45, extra: expect.objectContaining({ openai_proxy_ids: [11] }) }))
  })

  it('creates BPS OAuth through the Excel client and enables only the selected BPS models', async () => {
    const wrapper = await prepareWSAcceleration(0)
    await wrapper.get('[data-testid="openai-bps-oauth"]').trigger('click')
    expect(wrapper.find('[data-testid="bps-oauth-models"]').exists()).toBe(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.$emit('generate-url')
    await flushPromises()
    expect(generateAuthUrlMock).toHaveBeenLastCalledWith('/admin/openai/generate-auth-url', { oauth_client: 'excel' })
    exchangeCodeMock.mockResolvedValueOnce({ access_token: 'excel-at', refresh_token: 'excel-rt', client_id: 'app_fnr0pYvVwwFDocDumLG3H2Bp', expires_at: 1900000000 })
    flow.vm.authCode = 'code'
    flow.vm.oauthState = 'state'
    await flushPromises()
    await selectButtonByText(wrapper, 'admin.accounts.oauth.completeAuth')
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      type: 'oauth', platform: 'openai',
      credentials: { access_token: 'excel-at', refresh_token: 'excel-rt', client_id: 'app_fnr0pYvVwwFDocDumLG3H2Bp' },
      extra: { openai_excel_bps: true, openai_excel_bps_models: ['gpt-6-astra', 'gpt-5.6-sol', 'gpt-5.6-terra'] }
    })
  })

  it.each([0, 1, 2].flatMap(clicks => [
    { event: 'validate-refresh-token', clientId: undefined, clicks },
    { event: 'validate-mobile-refresh-token', clientId: 'app_LlGpXReQgckcGGUo2JrYvtJK', clicks },
  ]))('keeps the WS SSE opt-in for each $event result after $clicks clicks', async ({ event, clientId, clicks }) => {
    const wrapper = await prepareWSAcceleration(clicks)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    wrapper.getComponent(OAuthAuthorizationFlowStub).vm.$emit(event, ' rt-first \n rt-second ')
    await flushPromises()

    expect(refreshOpenAITokenMock).toHaveBeenCalledTimes(2)
    expect(createAccountMock).toHaveBeenCalledTimes(2)
    for (const [index, token] of ['rt-first', 'rt-second'].entries()) {
      expect(refreshOpenAITokenMock).toHaveBeenNthCalledWith(index + 1, token, null, '/admin/openai/refresh-token', clientId)
      const payload = createAccountMock.mock.calls[index]?.[0]
      expect(payload).toMatchObject({
        name: `WS SSE account #${index + 1}`, platform: 'openai', type: 'oauth',
        credentials: { access_token: 'test-access', refresh_token: 'test-refresh' },
        extra: { email: 'user@example.com', privacy_mode: 'training_disabled' },
      })
      expect(payload.credentials.client_id).toBe(clientId)
      expectWSAcceleration(payload.extra, clicks === 1)
    }
    expect(wrapper.emitted('created')).toHaveLength(1)
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it.each([0, 1, 2])('keeps 2FA deduplication and enrollment with WS SSE after %i clicks', async (clicks) => {
    const wrapper = await prepareWSAcceleration(clicks)
    await wrapper.get('[data-testid="openai-two-fa"]').trigger('click')
    expect(wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').attributes('aria-checked')).toBe(String(clicks === 1))
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const credential = { access_token: 'test-access', refresh_token: 'test-refresh' }
    const login = { email: 'user@example.com', password: 'test-password', mfa_secret: 'test-secret' }
    const importer = wrapper.getComponent(OpenAITwoFAImport)
    await expect(importer.props('importCredential')(credential, login.email, login)).resolves.toBe('created')

    expect(importCodexSessionMock).toHaveBeenCalledTimes(1)
    expect(importCodexSessionMock).toHaveBeenCalledWith(expect.objectContaining({
      content: JSON.stringify(credential), update_existing: false, skip_existing: true,
    }))
    expectWSAcceleration(importCodexSessionMock.mock.calls[0]?.[0]?.extra, clicks === 1)
    expect(createCredentialOperationsMock).toHaveBeenCalledTimes(1)
    expect(createCredentialOperationsMock).toHaveBeenCalledWith(expect.objectContaining({
      account_id: 42, login_email: login.email, password: login.password, totp_secret: login.mfa_secret,
    }))
    expect(wrapper.emitted('created')).toHaveLength(1)
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it.each(['off', 'ctx_pool', 'passthrough', 'http_bridge'])('does not change WS mode %s when enabling SSE acceleration', async (mode) => {
    const wrapper = await prepareWSAcceleration()
    wrapper.getComponent('[data-testid="create-openai-ws-mode"] select-stub').vm.$emit('update:modelValue', mode)
    await flushPromises()
    await wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock).toHaveBeenCalledTimes(1)
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra).toMatchObject({
      openai_oauth_ws_sse_acceleration: true,
      openai_oauth_responses_websockets_v2_mode: mode,
      openai_oauth_responses_websockets_v2_enabled: mode !== 'off',
    })
  })

  it('keeps the visible OAuth choice after changing type or returning to basic settings', async () => {
    const wrapper = await prepareWSAcceleration(1)
    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.find('[data-testid="create-openai-ws-sse-acceleration"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'OAuth')
    expect(wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').attributes('aria-checked')).toBe('true')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await selectButtonByText(wrapper, 'common.back')
    expect(wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').attributes('aria-checked')).toBe('true')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(importCodexSessionMock).toHaveBeenCalledTimes(1)
    expectWSAcceleration(importCodexSessionMock.mock.calls[0]?.[0]?.extra, true)
  })

  it('does not submit the OAuth WS SSE opt-in after switching to a non-OpenAI account', async () => {
    const wrapper = await prepareWSAcceleration(1)
    await selectButtonByText(wrapper, 'Anthropic')
    await selectButtonByText(wrapper, 'admin.accounts.claudeConsole')
    expect(wrapper.find('[data-testid="create-openai-ws-sse-acceleration"]').exists()).toBe(false)
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({ platform: 'anthropic', type: 'apikey' })
    expectWSAcceleration(createAccountMock.mock.calls[0]?.[0]?.extra, false)
  })

  it('resets the WS SSE opt-in when switching platforms or reopening the form', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').trigger('click')
    await selectButtonByText(wrapper, 'Gemini')
    expect(wrapper.find('[data-testid="create-openai-ws-sse-acceleration"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').attributes('aria-checked')).toBe('false')
    await wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').trigger('click')
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.get('[data-testid="create-openai-ws-sse-acceleration"]').attributes('aria-checked')).toBe('false')
  })

  it('creates an account with a separate cost multiplier and the original billing rate', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.get<HTMLInputElement>('[data-testid="account-cost-multiplier"]').element.value).toBe('0.1')
    await wrapper.get('[data-testid="account-cost-multiplier"]').setValue(0.35)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Cost example')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent'); await flushPromises()
    expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({ rate_multiplier: 1, extra: expect.objectContaining({ cost_multiplier: 0.35 }) }))
  })

  beforeEach(() => {
    authIsSimpleMode.value = true
    createAccountMock.mockReset().mockResolvedValue({ id: 42, platform: 'openai', type: 'apikey' })
    generateAuthUrlMock.mockReset().mockImplementation(async (_endpoint: string, config: { proxy_mode?: string; proxy_ids?: number[] }) => ({
      auth_url: 'https://example.test/auth?state=test-state', session_id: 'test-session',
      ...(config.proxy_mode === 'request' ? { proxy_mode: 'request', proxy_id: config.proxy_ids?.[0] } : {}),
    }))
    const tokenInfo = {
      access_token: 'test-access', refresh_token: 'test-refresh', email: 'user@example.com',
      name: 'Account owner', privacy_mode: 'training_disabled',
    }
    exchangeCodeMock.mockReset().mockResolvedValue(tokenInfo)
    refreshOpenAITokenMock.mockReset().mockResolvedValue(tokenInfo)
    probeUpstreamBillingMock.mockReset().mockResolvedValue({})
    syncUpstreamModelsMock.mockReset().mockResolvedValue({ models: [], metadata: {} })
    showWarningMock.mockReset()
    importCodexSessionMock.mockReset().mockResolvedValue({
      created: 1,
      updated: 0,
      skipped: 0,
      failed: 0,
      errors: [],
      warnings: [],
      items: [{ action: 'created', account_id: 42 }],
    })
    createCredentialOperationsMock.mockReset().mockResolvedValue({ account_id: 42 })
    createOpenAICodexPATMock.mockReset().mockResolvedValue({})
  })

  afterEach(() => vi.useRealTimers())

  it('offers 2FA initial login with optional name and imports through Session deduplication', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-two-fa"]').trigger('click')
    expect(wrapper.get('[data-tour="account-form-name"]').attributes('required')).toBeUndefined()
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const importer = wrapper.getComponent(OpenAITwoFAImport)
    expect(wrapper.findComponent(OAuthAuthorizationFlowStub).exists()).toBe(false)
    const credential = { access_token: 'test-access', refresh_token: 'test-refresh', account_id: 'test-workspace' }
    const login = { email: 'user@example.com', password: 'test-password', mfa_secret: 'test-secret' }
    await expect(importer.props('importCredential')(credential, login.email, login)).resolves.toBe('created')
    expect(importCodexSessionMock).toHaveBeenCalledWith(expect.objectContaining({
      content: JSON.stringify(credential), name: 'user@example.com', update_existing: false, skip_existing: true,
      concurrency: 10, group_ids: [], proxy_id: null,
    }))
    expect(wrapper.emitted('created')).toHaveLength(1)
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(createCredentialOperationsMock).toHaveBeenCalledWith({
      account_id: 42, login_email: login.email, password: login.password, totp_secret: login.mfa_secret,
      credential_mode: 'password_totp', proxy_source: 'account', enabled: true, auto_relogin_enabled: true,
    })
  })

  it('retries operations enrollment for an already imported identity without reporting premature success', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-two-fa"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const importer = wrapper.getComponent(OpenAITwoFAImport)
    const credential = { access_token: 'test-access', refresh_token: 'test-refresh' }
    const login = { email: 'user@example.com', password: 'test-password', mfa_secret: 'test-secret' }
    createCredentialOperationsMock.mockRejectedValueOnce(new Error('encryption unavailable'))
    await expect(importer.props('importCredential')(credential, login.email, login)).rejects.toThrow()
    expect(wrapper.emitted('created')).toBeUndefined()
    importCodexSessionMock.mockResolvedValue({ created: 0, updated: 0, skipped: 1, failed: 0, items: [{ action: 'skipped', account_id: 42 }] })
    await expect(importer.props('importCredential')(credential, login.email, login)).resolves.toBe('skipped')
    expect(createCredentialOperationsMock).toHaveBeenCalledTimes(2)
    expect(createCredentialOperationsMock.mock.calls[1]?.[0]).toMatchObject({
      account_id: 42, password: login.password, totp_secret: login.mfa_secret, enabled: true, auto_relogin_enabled: true,
    })
  })

  it('keeps parallel 2FA imports and enrollment identities isolated until each enrollment completes', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-two-fa"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    const callback = wrapper.getComponent(OpenAITwoFAImport).props('importCredential')
    const deferred = <T,>() => {
      let resolve!: (value: T) => void
      const promise = new Promise<T>(yes => { resolve = yes })
      return { promise, resolve }
    }
    type Result = { created: number; failed: number; items: { action: string; account_id: number }[] }
    const imports = [deferred<Result>(), deferred<Result>()]
    const enrollments = [deferred<void>(), deferred<void>()]
    importCodexSessionMock.mockImplementationOnce(() => imports[0]!.promise).mockImplementationOnce(() => imports[1]!.promise)
    createCredentialOperationsMock.mockImplementation((entry: { account_id: number }) => enrollments[entry.account_id - 41]!.promise)
    const logins = [41, 42].map(id => ({ email: `fixture-${id}@example.test`, password: `synthetic-${id}`, mfa_secret: `synthetic-secret-${id}` }))
    const controller = new AbortController()
    const completed: number[] = []
    const tasks = logins.map((login, i) => callback({ synthetic_account: i + 41 }, login.email, login, controller.signal).then(() => completed.push(i)))
    expect(importCodexSessionMock).toHaveBeenCalledTimes(2)
    expect(createCredentialOperationsMock).not.toHaveBeenCalled()
    imports[1]!.resolve({ created: 1, failed: 0, items: [{ action: 'created', account_id: 42 }] })
    await flushPromises()
    expect(createCredentialOperationsMock).toHaveBeenCalledTimes(1)
    expect(createCredentialOperationsMock).toHaveBeenLastCalledWith(expect.objectContaining({ account_id: 42, login_email: logins[1]!.email, password: logins[1]!.password, totp_secret: logins[1]!.mfa_secret }), { signal: controller.signal })
    expect(completed).toEqual([])
    imports[0]!.resolve({ created: 1, failed: 0, items: [{ action: 'created', account_id: 41 }] })
    await flushPromises()
    expect(createCredentialOperationsMock).toHaveBeenLastCalledWith(expect.objectContaining({ account_id: 41, login_email: logins[0]!.email, password: logins[0]!.password, totp_secret: logins[0]!.mfa_secret }), { signal: controller.signal })
    enrollments[1]!.resolve()
    await flushPromises()
    expect(completed).toEqual([1])
    enrollments[0]!.resolve()
    await Promise.all(tasks)
    expect(completed).toEqual([1, 0])
    expect(wrapper.emitted('created')).toHaveLength(2)
  })

  it('does not enroll or announce success when stopped while a 2FA import response is pending', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="openai-two-fa"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    let resolve!: (result: unknown) => void
    importCodexSessionMock.mockImplementationOnce(() => new Promise(yes => { resolve = yes }))
    const controller = new AbortController()
    const login = { email: 'fixture@example.test', password: 'synthetic', mfa_secret: 'synthetic-secret' }
    const task = wrapper.getComponent(OpenAITwoFAImport).props('importCredential')({ synthetic_account: 41 }, login.email, login, controller.signal)
    const rejection = expect(task).rejects.toThrow()
    expect(importCodexSessionMock.mock.calls[0]?.[1]?.signal).toBe(controller.signal)
    controller.abort()
    resolve({ created: 1, failed: 0, items: [{ action: 'created', account_id: 41 }] })
    await rejection
    expect(createCredentialOperationsMock).not.toHaveBeenCalled()
    expect(wrapper.emitted('created')).toBeUndefined()
  })

  it.each(['deferred', 'failed'] as const)('2FA controlled Close/reopen preserves jobs through %s DELETE and allows cleanup recovery', async initialMode => {
    const emails = ['a', 'b', 'c', 'd', 'e'].map(name => `${name}@example.test`)
    const input = emails.map(email => `${email}----synthetic-password----synthetic-secret`).join('\n')
    const live = new Map<string, string>()
    let peak = 0
    let sequence = 0
    let mode: 'deferred' | 'failed' | 'confirmed' = initialMode
    let retire!: () => void
    const retirement = new Promise<void>(resolve => { retire = resolve })
    vi.mocked(startTwoFALogin).mockReset().mockImplementation(async entry => {
      const id = `fixture-${++sequence}`
      live.set(id, entry.email)
      peak = Math.max(peak, live.size)
      return { id, status: 'running' }
    })
    vi.mocked(getTwoFALogin).mockReset().mockRejectedValue(Error('synthetic polling failure'))
    vi.mocked(deleteTwoFALogin).mockReset().mockImplementation(async id => {
      if (mode === 'failed') throw { status: 503 }
      if (mode === 'deferred') await retirement
      live.delete(id)
    })
    // Actual CreateAccountModal + BaseDialog + importer. Match AccountsView's
    // controlled close listener instead of manually unmounting just the child.
    const wrapper = mountModal([], true)
    await wrapper.setProps({ onClose: () => { void wrapper.setProps({ show: false }) } })
    const enter = async () => {
      await selectButtonByText(wrapper, 'OpenAI')
      await wrapper.get('[data-testid="openai-two-fa"]').trigger('click')
      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()
      const importer = wrapper.getComponent(OpenAITwoFAImport)
      await importer.get('textarea').setValue(input)
      await importer.get('[data-testid="two-fa-start"]').trigger('click')
      await flushPromises()
      return importer
    }
    try {
      const original = await enter()
      expect(startTwoFALogin).toHaveBeenCalledTimes(3)
      expect(wrapper.find('[role="dialog"]').exists()).toBe(true)
      await wrapper.get('[aria-label="Close modal"]').trigger('click')
      await flushPromises()
      // Reopen exactly as the owner would. The reviewed implementation has
      // already dropped its rows here, and the next submission reaches six.
      await wrapper.setProps({ show: true })
      await flushPromises()
      if (!wrapper.findComponent(OpenAITwoFAImport).exists()) await enter()
      expect(live.size).toBe(3)
      expect(peak).toBe(3)
      expect(startTwoFALogin).toHaveBeenCalledTimes(3)
      expect(wrapper.getComponent(OpenAITwoFAImport).vm.$.uid).toBe(original.vm.$.uid)
      expect(wrapper.emitted('close')).toBeUndefined()
      expect(original.get('[data-testid="two-fa-owned-jobs"]').text()).toContain('openaiRelogin.twoFA.ownedJobs')
      expect(original.get('[data-testid="two-fa-start"]').attributes('disabled')).toBeUndefined()
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
      await selectButtonByText(wrapper, 'common.back')
      await flushPromises()
      expect(wrapper.props('show')).toBe(true)
      expect(wrapper.emitted('close')).toBeUndefined()

      // Idle polling failures still offer explicit cleanup, so the Close fence
      // has a visible recovery path without re-submitting any login.
      await original.get('[data-testid="two-fa-stop"]').trigger('click')
      await flushPromises()
      expect(deleteTwoFALogin).toHaveBeenCalledTimes(3)
      await wrapper.get('[aria-label="Close modal"]').trigger('click')
      await flushPromises()
      expect(wrapper.props('show')).toBe(true)
      expect(wrapper.getComponent(OpenAITwoFAImport).vm.$.uid).toBe(original.vm.$.uid)
      expect(startTwoFALogin).toHaveBeenCalledTimes(3)
      if (initialMode === 'failed') {
        expect(original.get('[data-testid="two-fa-start"]').attributes('disabled')).toBeUndefined()
        expect(original.get('[data-testid="two-fa-stop"]').attributes('disabled')).toBeUndefined()
        expect(original.find('[data-testid="two-fa-owned-jobs"]').exists()).toBe(true)
        mode = 'deferred'
        await original.get('[data-testid="two-fa-stop"]').trigger('click')
        await flushPromises()
        expect(deleteTwoFALogin).toHaveBeenCalledTimes(6)
      }
      // Unconfirmed retirement cannot release the modal.
      expect(live.size).toBe(3)
      retire()
      await flushPromises()
      expect(live.size).toBe(0)
      expect(original.find('[data-testid="two-fa-owned-jobs"]').exists()).toBe(false)
      await wrapper.get('[aria-label="Close modal"]').trigger('click')
      await flushPromises()
      expect(wrapper.props('show')).toBe(false)
      expect(wrapper.emitted('close')).toHaveLength(1)
      expect(wrapper.findComponent(OpenAITwoFAImport).exists()).toBe(false)
      await wrapper.setProps({ show: true })
      mode = 'confirmed'
      const reopened = await enter()
      expect(reopened.vm.$.uid).not.toBe(original.vm.$.uid)
      expect(startTwoFALogin).toHaveBeenCalledTimes(6)
      expect(live.size).toBe(3)
      expect(new Set(live.values()).size).toBe(3)
      expect(peak).toBe(3)
      await reopened.get('[data-testid="two-fa-stop"]').trigger('click')
      await flushPromises()
      expect(live.size).toBe(0)
    } finally {
      mode = 'confirmed'
      retire()
      wrapper.unmount()
      await flushPromises()
    }
  })

  it('fills the name and notes from the unsaved API key and its adaptive Chat URL', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Kimi')
    await wrapper.get('[data-testid="cn-adaptive-base-url-chat_completions"]').setValue('https://relay.example/v1')
    await wrapper.get('form input[type="password"]').setValue('test-key')
    previewUpstreamGroup.mockResolvedValue({ name: '标准组', notes: '共享账号' })

    await selectButtonByText(wrapper, 'admin.accounts.upstreamBilling.syncGroup')
    await flushPromises()

    expect(previewUpstreamGroup).toHaveBeenCalledWith({
      platform: 'kimi', base_url: 'https://relay.example/v1', api_key: 'test-key', proxy_id: null
    }, expect.anything())
    expect(wrapper.get<HTMLInputElement>('[data-tour="account-form-name"]').element.value).toBe('标准组')
    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe('共享账号')
    expect(createAccountMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('creates an API key account with group sync only after opt-in', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('[data-tour="account-form-name"]').setValue('local')
    await wrapper.get('form input[type="password"]').setValue('synthetic-key')
    const group = wrapper.get('[data-testid="upstream-billing-group-sync"]')
    const probe = wrapper.get('[data-testid="upstream-billing-auto-probe"]')
    expect(group.attributes('aria-checked')).toBe('false')
    await probe.trigger('click')
    await group.trigger('click')
    expect(probe.attributes('aria-checked')).toBe('true')
    await wrapper.get('#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      upstream_billing_group_sync_enabled: true, upstream_billing_probe_enabled: true
    })
    wrapper.unmount()
  })

  it('can create a passthrough account with model filtering enabled', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('filtered passthrough')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('synthetic-key')
    await wrapper.get('[data-testid="create-openai-passthrough-toggle"]').trigger('click')
    await wrapper.get('[data-testid="create-openai-passthrough-model-filter"]').setValue(true)
    wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', ['qwen3.8-max'])
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload.extra.openai_passthrough).toBe(true)
    expect(payload.extra.openai_passthrough_model_filter).toBe(true)
    expect(payload.credentials.model_mapping).toEqual({ 'qwen3.8-max': 'qwen3.8-max' })
    wrapper.unmount()
  })

  it('sets month and year expiry presets without submitting the account form', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-01-31T12:34:00'))
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('expiry account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    const input = wrapper.get<HTMLInputElement>('input[type="datetime-local"]')

    for (const [label, expected] of [
      ['payment.oneMonth', '2026-02-28T12:34'],
      ['payment.oneYear', '2027-01-31T12:34'],
    ]) {
      const button = wrapper.findAll('button').find((candidate) => candidate.text() === label)!
      expect(button.attributes('type')).toBe('button')
      await button.trigger('click')
      expect(input.element.value).toBe(expected)
      expect(createAccountMock).not.toHaveBeenCalled()
    }

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.expires_at).toBe(new Date('2027-01-31T12:34:00').getTime() / 1000)
    wrapper.unmount()
  })

  it('allows a manually entered expiry to override a preset before account creation', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('custom expiry account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await selectButtonByText(wrapper, 'payment.oneMonth')
    await wrapper.get('input[type="datetime-local"]').setValue('2030-04-15T09:20')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.expires_at).toBe(new Date('2030-04-15T09:20:00').getTime() / 1000)
    wrapper.unmount()
  })

  it('hides only the redundant account toggle when every selected group enables tier pricing', async () => {
    authIsSimpleMode.value = false
    const wrapper = mountModal([
      { id: 1, long_context_pricing_enabled: true },
      { id: 2, long_context_pricing_enabled: true },
    ])

    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="select-pricing-groups"]').trigger('click')

    expect(wrapper.find('[data-testid="openai-long-context-billing-toggle"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="create-openai-ws-mode"]').exists()).toBe(true)
  })

  it('keeps the account toggle when any selected group disables tier pricing', async () => {
    authIsSimpleMode.value = false
    const wrapper = mountModal([
      { id: 1, long_context_pricing_enabled: true },
      { id: 2, long_context_pricing_enabled: false },
    ])

    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="select-pricing-groups"]').trigger('click')

    expect(wrapper.find('[data-testid="openai-long-context-billing-toggle"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="create-openai-ws-mode"]').exists()).toBe(true)
  })

  it('persists Copilot SDK mode for an API key account', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('copilot sidecar')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sidecar-key')
    await wrapper.get('[data-testid="copilot-sdk-toggle"]').setValue(true)
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.openai_copilot_sdk).toBe(true)
  })

  it('sends false explicitly for normal OpenAI account creation by default', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('omits the upstream request id header from extra when left empty', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('upstream_request_id_header')
  })

  it('sends the upstream routes chosen from a template', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.find('[data-testid="upstream-routes"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('openai account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="upstream-routes-template"]').setValue('claudeOnly')
    await wrapper.get('[data-testid="upstream-routes-replace"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.upstream_routes).toEqual([
      { from: ['chat_completions', 'responses', 'anthropic', 'gemini'], to: 'anthropic' }
    ])
  })

  it('sends the trimmed upstream request id header in extra when filled', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('openai account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="upstream-request-id-header"]').setValue('  X-Oneapi-Request-Id  ')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.upstream_request_id_header).toBe('X-Oneapi-Request-Id')
  })

  it('keeps native routing and Azure response headers off by default', async () => {
    await submitApiKeyAccount('openai')
    const extra = createAccountMock.mock.calls[0][0].extra
    expect(extra).not.toHaveProperty('openai_responses_mode')
    expect(extra).not.toHaveProperty('openai_azure_response_headers')
  })

  it('can enable Azure response headers without changing automatic routing', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('sample')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="openai-azure-response-headers"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    const extra = createAccountMock.mock.calls[0][0].extra
    expect(extra.openai_azure_response_headers).toBe(true)
    expect(extra).not.toHaveProperty('openai_responses_mode')
  })

  it('omits images_url_to_b64_json from extra by default', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('images_url_to_b64_json')
  })

  it('sends images_url_to_b64_json in extra when the toggle is enabled', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('openai account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="openai-images-url-to-b64-json-toggle"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.images_url_to_b64_json).toBe(true)
  })

  it('persists upstream model metadata after creating an account from preview', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('OpenCode account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="model-whitelist-selector"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledOnce()
    expect(syncUpstreamModelsMock).toHaveBeenCalledWith(42)
  })

  it('previews the current unsaved OpenAI connection including its selected proxy', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://draft.example/v1')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('unsaved-test-key')
    wrapper.getComponent({ name: 'ProxySelector' }).vm.$emit('update:modelValue', 7)
    await flushPromises()

    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('syncCredentials')).toMatchObject({
      platform: 'openai',
      type: 'apikey',
      base_url: 'https://draft.example/v1',
      api_key: 'unsaved-test-key',
      proxy_id: 7,
    })
    expect(createAccountMock).not.toHaveBeenCalled()
    expect(syncUpstreamModelsMock).not.toHaveBeenCalled()
  })

  it('includes the current concrete model mapping in preview credentials', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="model-whitelist-selector"]').trigger('click')
    await flushPromises()

    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('syncCredentials')).toMatchObject({
      model_mapping: { 'public-glm': 'public-glm' }
    })
  })

  it('runs formal capability sync after creating an account with explicit mappings', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Mapped account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await selectButtonByText(wrapper, 'admin.accounts.modelMapping')
    await selectButtonByText(wrapper, 'admin.accounts.addMapping')
    await wrapper.get('input[placeholder="admin.accounts.requestModel"]').setValue('public-glm')
    await wrapper.get('input[placeholder="admin.accounts.actualModel"]').setValue('glm-5.3')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock.mock.calls[0]?.[0]?.credentials?.model_mapping).toEqual({
      'public-glm': 'glm-5.3'
    })
    expect(syncUpstreamModelsMock).toHaveBeenCalledWith(42)
  })

  it.each(['whitelist', 'mapping'] as const)('keeps reconciled creation models when inspecting %s mode', async (mode) => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Synced account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await selectButtonByText(wrapper, 'admin.accounts.modelMapping')
    await selectButtonByText(wrapper, 'admin.accounts.addMapping')
    await wrapper.get('input[placeholder="admin.accounts.requestModel"]').setValue('public-model')
    await wrapper.get('input[placeholder="admin.accounts.actualModel"]').setValue('target')
    await selectButtonByText(wrapper, 'admin.accounts.modelWhitelist')

    const selector = wrapper.getComponent(ModelWhitelistSelectorStub)
    expect(selector.props('modelMappings')).toEqual([])
    // Exercise the parent's draft and save contract; discovery is covered by the selector tests.
    selector.vm.$emit('update:modelValue', ['public-model', 'target'])
    selector.vm.$emit('update:modelMappings', [])
    selector.vm.$emit('upstream-synced')
    await flushPromises()

    if (mode === 'mapping') {
      await selectButtonByText(wrapper, 'admin.accounts.modelMapping')
      expect(wrapper.find('input[placeholder="admin.accounts.requestModel"]').exists()).toBe(false)
      return
    }
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledOnce()
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials?.model_mapping).toEqual({
      'public-model': 'public-model',
      target: 'target'
    })
  })

  it('warns when post-create capability metadata remains incomplete', async () => {
    syncUpstreamModelsMock.mockResolvedValue({
      models: ['x-preview-f-free'],
      warnings: [{ code: 'upstream_model_metadata_incomplete', message: 'metadata incomplete' }],
    })
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('OpenCode account')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
    await wrapper.get('[data-testid="model-whitelist-selector"]').trigger('click')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(showWarningMock).toHaveBeenCalledWith(
      'admin.accounts.syncUpstreamModelsMetadataIncomplete'
    )
  })

  // namespace 摊平是仅 OAuth 的兼容开关：API Key 走 chat completions 回退桥时由桥自行摊平
  it('shows the Codex namespace flatten toggle only for OpenAI OAuth accounts', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')

    expect(wrapper.find('[data-testid="create-openai-flatten-namespaces-toggle"]').exists()).toBe(
      true
    )

    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.find('[data-testid="create-openai-flatten-namespaces-toggle"]').exists()).toBe(
      false
    )
  })

  it('shows the Codex request compression toggle only for OpenAI OAuth accounts', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')

    expect(wrapper.find('[data-testid="create-codex-request-compression-toggle"]').exists()).toBe(
      true
    )

    await selectButtonByText(wrapper, 'API Key')
    expect(wrapper.find('[data-testid="create-codex-request-compression-toggle"]').exists()).toBe(
      false
    )
  })

  it('sends Codex request compression only after the toggle is enabled', async () => {
    const untouched = await openCodexImportStep()
    await untouched.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty(
      'codex_request_compression'
    )

    importCodexSessionMock.mockClear()
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('[data-testid="create-codex-request-compression-toggle"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Codex import')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.codex_request_compression).toBe(true)
  })

  it.each(['pat', 'agent_identity'])('video_read ignores direct OAuth settings on %s import', async (method) => {
    const wrapper = await prepareWSAcceleration(0)
    await wrapper.getComponent('[data-testid="create-codex-video-read-bridge-select"]').vm.$emit('update:modelValue', 'enabled')
    await wrapper.getComponent('[data-testid="create-codex-video-read-audio"]').vm.$emit('update:modelValue', 'auto')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    if (method === 'agent_identity') {
      const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
      await flow.setData({ inputMethod: 'agent_identity' })
      flow.vm.$emit('import-codex-session', JSON.stringify({
        auth_mode: 'agentIdentity', agent_identity: { agent_runtime_id: 'runtime' }
      }))
    } else {
      await wrapper.get('[data-testid="import-codex-pat"]').trigger('click')
    }
    await flushPromises()
    const request = method === 'pat' ? createOpenAICodexPATMock : importCodexSessionMock
    expect(request).toHaveBeenCalledTimes(1)
    expect(request.mock.calls[0][0].extra).not.toHaveProperty('codex_video_read_bridge')
    expect(request.mock.calls[0][0].extra).not.toHaveProperty('codex_video_read_audio')
  })

  it('shows and submits Codex video_read bridge override for OpenAI OAuth and explicit opt-in for OpenAI API Key accounts', async () => {
    const untouched = await openCodexImportStep()
    await untouched.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('codex_video_read_bridge')
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('codex_video_read_audio')
    untouched.unmount()

    importCodexSessionMock.mockClear()
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.find('[data-testid="create-codex-video-read-bridge-select"]').exists()).toBe(true)

    await wrapper.getComponent('[data-testid="create-codex-video-read-bridge-select"]').vm.$emit('update:modelValue', 'enabled')
    await wrapper.getComponent('[data-testid="create-codex-video-read-audio"]').vm.$emit('update:modelValue', 'auto')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Codex Video OAuth')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.codex_video_read_bridge).toBe(true)
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.codex_video_read_audio).toBe('auto')
    wrapper.unmount()

    // OpenAI API Key defaults to disabled (omits codex_video_read_bridge) and supports explicit opt-in.
    createAccountMock.mockClear()
    const apiKeyDefaultWrapper = await submitApiKeyAccount('openai')
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('codex_video_read_bridge')
    apiKeyDefaultWrapper.unmount()

    createAccountMock.mockClear()
    const apiKeyWrapper = mountModal()
    await selectButtonByText(apiKeyWrapper, 'OpenAI')
    await selectButtonByText(apiKeyWrapper, 'API Key')
    const apiKeySelect = apiKeyWrapper.findComponent('[data-testid="create-codex-video-read-bridge-select"]')
    expect(apiKeySelect.exists()).toBe(true)
    expect((apiKeySelect.props('options') as Array<{ value: string }>).map(o => o.value)).toEqual(['disabled', 'auto', 'enabled'])
    await apiKeySelect.vm.$emit('update:modelValue', 'enabled')
    await apiKeyWrapper.get('form#create-account-form input[type="text"]').setValue('Codex Video Relay APIKey')
    await apiKeyWrapper.get('form#create-account-form input[type="password"]').setValue('sk-relay-video')
    await apiKeyWrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.codex_video_read_bridge).toBe(true)
    apiKeyWrapper.unmount()

    // Non-OpenAI API Key does not show the control.
    const anthropicWrapper = mountModal()
    await selectButtonByText(anthropicWrapper, 'admin.accounts.claudeConsole')
    expect(anthropicWrapper.find('[data-testid="create-codex-video-read-bridge-select"]').exists()).toBe(false)
    anthropicWrapper.unmount()
  })

  it('submits the audio input opt-out for OpenAI API key and OAuth accounts and resets it on a platform change', async () => {
    const toggle = '[data-testid="create-audio-input-toggle"]'
    const untouched = await submitApiKeyAccount('openai')
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty('audio_input_disabled')
    untouched.unmount()

    createAccountMock.mockClear()
    const apiKey = mountModal()
    await selectButtonByText(apiKey, 'OpenAI')
    await selectButtonByText(apiKey, 'API Key')
    await apiKey.get(toggle).trigger('click')
    await apiKey.get('form#create-account-form input[type="text"]').setValue('Text only relay')
    await apiKey.get('form#create-account-form input[type="password"]').setValue('sk-text-only')
    await apiKey.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.audio_input_disabled).toBe(true)
    apiKey.unmount()

    importCodexSessionMock.mockClear()
    const oauth = mountModal()
    await selectButtonByText(oauth, 'OpenAI')
    await oauth.get(toggle).trigger('click')
    await oauth.get('form#create-account-form input[type="text"]').setValue('Text only session')
    await oauth.get('form#create-account-form').trigger('submit.prevent')
    await oauth.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.audio_input_disabled).toBe(true)
    oauth.unmount()

    const switched = mountModal()
    await selectButtonByText(switched, 'OpenAI')
    await switched.get(toggle).trigger('click')
    expect(switched.get(toggle).attributes('aria-checked')).toBe('false')
    await selectButtonByText(switched, 'Gemini')
    expect(switched.find(toggle).exists()).toBe(false)
    await selectButtonByText(switched, 'OpenAI')
    expect(switched.get(toggle).attributes('aria-checked')).toBe('true')
    switched.unmount()
  })

  it('enables upstream billing probes by default for new OpenAI API key accounts', async () => {
    await submitApiKeyAccount('openai')

    expect(createAccountMock.mock.calls[0]?.[0]?.upstream_billing_probe_enabled).toBe(true)
  })

  it('waits for the initial upstream billing probe before refreshing the account list', async () => {
    let resolveProbe: (() => void) | undefined
    probeUpstreamBillingMock.mockImplementationOnce(
      () => new Promise<void>((resolve) => {
        resolveProbe = resolve
      })
    )

    const wrapper = await submitApiKeyAccount('openai')

    expect(probeUpstreamBillingMock).toHaveBeenCalledWith(42)
    expect(wrapper.emitted('created')).toBeUndefined()

    resolveProbe?.()
    await flushPromises()

    expect(wrapper.emitted('created')).toHaveLength(1)
  })

  it('sends an explicit disabled state when the create toggle is turned off', async () => {
    await submitApiKeyAccount('openai', false, true)

    expect(createAccountMock.mock.calls[0]?.[0]?.upstream_billing_probe_enabled).toBe(false)
    expect(probeUpstreamBillingMock).not.toHaveBeenCalled()
  })

  describe('account scheduling threshold override', () => {
    const toggleSelector = '[data-testid="create-account-scheduling-threshold"]'
    const enabledSelector = '[data-testid="create-account-scheduling-threshold-enabled"]'
    const valueSelector = '[data-testid="create-account-scheduling-threshold-value"]'

    it('is hidden for OAuth-based creation, which never writes the threshold', async () => {
      const wrapper = mountModal()
      await selectButtonByText(wrapper, 'OpenAI')
      expect(wrapper.find(toggleSelector).exists()).toBe(false)

      await selectButtonByText(wrapper, 'API Key')
      expect(wrapper.find(toggleSelector).exists()).toBe(true)
    })

    it('writes the threshold into credentials for API key accounts', async () => {
      const wrapper = mountModal()
      await selectButtonByText(wrapper, 'OpenAI')
      await selectButtonByText(wrapper, 'API Key')
      await wrapper.get(enabledSelector).setValue(true)
      await wrapper.get(valueSelector).setValue(80)
      await wrapper.get('form#create-account-form input[type="text"]').setValue('threshold account')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      expect(createAccountMock).toHaveBeenCalledTimes(1)
      expect(createAccountMock.mock.calls[0]?.[0]?.credentials?.account_scheduling_threshold).toBe(80)
    })

    it('does not carry the previous value over to the next created account', async () => {
      const wrapper = mountModal()
      await selectButtonByText(wrapper, 'OpenAI')
      await selectButtonByText(wrapper, 'API Key')
      await wrapper.get(enabledSelector).setValue(true)
      await wrapper.get(valueSelector).setValue(80)

      await wrapper.setProps({ show: false })
      await wrapper.setProps({ show: true })
      await selectButtonByText(wrapper, 'OpenAI')
      await selectButtonByText(wrapper, 'API Key')

      expect((wrapper.get(enabledSelector).element as HTMLInputElement).checked).toBe(false)
      await wrapper.get(enabledSelector).setValue(true)
      expect((wrapper.get(valueSelector).element as HTMLInputElement).value).toBe('100')
    })
  })

  it('submits OpenCode Zen default protocol rules with adaptive endpoints', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenCode')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('oc')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-opencode-zen')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'zen',
      api_protocol: 'adaptive',
      base_url: 'https://opencode.ai/zen/v1',
      api_base_urls: {
        chat_completions: 'https://opencode.ai/zen/v1',
        anthropic: 'https://opencode.ai/zen',
        responses: 'https://opencode.ai/zen/v1'
      },
      protocol_rules: [
        { pattern: 'grok-*', protocol: 'responses' },
        { pattern: 'gpt-*', protocol: 'responses' },
        { pattern: 'muse-spark-*', protocol: 'responses' },
        { pattern: 'claude-*', protocol: 'anthropic' },
        { pattern: 'qwen3.8-max', protocol: 'chat_completions' },
        { pattern: 'qwen*', protocol: 'anthropic' }
      ]
    })
  })

  it('submits OpenCode GO endpoints after switching account type', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenCode')
    await selectButtonByText(wrapper, 'admin.accounts.opencodeGo.accountMode.go')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('oc-go')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-opencode-go')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'go',
      api_protocol: 'adaptive',
      base_url: 'https://opencode.ai/zen/go/v1',
      api_base_urls: {
        chat_completions: 'https://opencode.ai/zen/go/v1',
        anthropic: 'https://opencode.ai/zen/go',
        responses: 'https://opencode.ai/zen/go/v1'
      },
      protocol_rules: [
        { pattern: 'grok-*', protocol: 'responses' },
        { pattern: 'gpt-*', protocol: 'responses' },
        { pattern: 'muse-spark-*', protocol: 'responses' },
        { pattern: 'minimax-*', protocol: 'anthropic' },
        { pattern: 'qwen*', protocol: 'anthropic' }
      ]
    })
  })

  describe('providers using the generic form', () => {
    const serverOnlyProviders = {
      platforms: [
        ...BUILTIN_PLATFORM_CATALOG.platforms,
        {
          id: 'acme_router',
          display_name: 'Acme Router',
          gateway: 'openai',
          cn_provider: false,
          multi_protocol: {
            default_mode: 'standard',
            routing: 'by_model',
            modes: [
              {
                mode: 'standard',
                base_urls: {
                  chat_completions: 'https://api.acme-router.example/provider/v1',
                  anthropic: 'https://api.acme-router.example/provider',
                },
                protocol_rules: [{ pattern: 'claude-*', protocol: 'anthropic' }],
              },
              {
                mode: 'team',
                base_urls: {
                  chat_completions: 'https://team.acme-router.example/provider/v1',
                  anthropic: 'https://team.acme-router.example/provider',
                },
                protocol_rules: [{ pattern: 'sonnet-*', protocol: 'anthropic' }],
              },
            ],
          },
        },
        {
          id: 'acme_chat',
          display_name: 'Acme Chat',
          gateway: 'openai',
          cn_provider: false,
          multi_protocol: {
            default_mode: 'pass',
            routing: 'by_inbound',
            modes: [{ mode: 'pass', base_urls: { chat_completions: 'https://api.acme-chat.example/v1' } }],
          },
        },
      ],
      composite_precedence: [...BUILTIN_PLATFORM_CATALOG.composite_precedence, 'acme_router', 'acme_chat'],
    }

    beforeEach(() => {
      setPlatformCatalog(serverOnlyProviders)
    })

    afterEach(() => {
      resetPlatformCatalog()
    })

    it('creates a by-model provider account from its profile defaults', async () => {
      const wrapper = mountModal()
      await wrapper.get('[data-testid="platform-button-acme_router"]').trigger('click')
      await wrapper.get('form#create-account-form input[type="text"]').setValue('cc')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-cc')

      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      expect(createAccountMock).toHaveBeenCalledTimes(1)
      const payload = createAccountMock.mock.calls[0]?.[0]
      expect(payload?.platform).toBe('acme_router')
      expect(payload?.type).toBe('apikey')
      expect(payload?.credentials).toMatchObject({
        api_key: 'sk-cc',
        account_mode: 'standard',
        api_protocol: 'adaptive',
        base_url: 'https://api.acme-router.example/provider/v1',
        api_base_urls: {
          chat_completions: 'https://api.acme-router.example/provider/v1',
          anthropic: 'https://api.acme-router.example/provider',
        },
        protocol_rules: [{ pattern: 'claude-*', protocol: 'anthropic' }],
      })
      // 该供应商没有原生 Responses 端点，不下发 responses 基址。
      expect(payload?.credentials?.api_base_urls).not.toHaveProperty('responses')
      // 没有内置模型列表时不预填白名单，新账号不限制模型。
      expect(payload?.credentials).not.toHaveProperty('model_mapping')
    })

    it('switches endpoints and default rules with the provider mode', async () => {
      const wrapper = mountModal()
      await wrapper.get('[data-testid="platform-button-acme_router"]').trigger('click')
      await wrapper.get('[data-testid="generic-account-mode"]').findAll('button')[1].trigger('click')
      await wrapper.get('form#create-account-form input[type="text"]').setValue('cc-team')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-cc')

      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
        account_mode: 'team',
        base_url: 'https://team.acme-router.example/provider/v1',
        api_base_urls: {
          chat_completions: 'https://team.acme-router.example/provider/v1',
          anthropic: 'https://team.acme-router.example/provider',
        },
        protocol_rules: [{ pattern: 'sonnet-*', protocol: 'anthropic' }],
      })
    })

    it('creates a by-inbound provider account without protocol rules', async () => {
      const wrapper = mountModal()
      await wrapper.get('[data-testid="platform-button-acme_chat"]').trigger('click')
      // 单一接入模式时不显示模式选择。
      expect(wrapper.find('[data-testid="generic-account-mode"]').exists()).toBe(false)
      await wrapper.get('form#create-account-form input[type="text"]').setValue('acme-chat')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-acme-chat')

      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
      expect(credentials).toMatchObject({
        account_mode: 'pass',
        api_protocol: 'adaptive',
        base_url: 'https://api.acme-chat.example/v1',
        api_base_urls: { chat_completions: 'https://api.acme-chat.example/v1' },
      })
      expect(credentials).not.toHaveProperty('protocol_rules')
    })

    it('falls back to the Kimi default mode after a server-only provider', async () => {
      const wrapper = mountModal()
      await wrapper.get('[data-testid="platform-button-acme_router"]').trigger('click')
      await selectButtonByText(wrapper, 'Kimi')
      await wrapper.get('form#create-account-form input[type="text"]').setValue('kimi')
      await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-kimi')

      await wrapper.get('form#create-account-form').trigger('submit.prevent')
      await flushPromises()

      expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
        account_mode: 'payg',
        base_url: 'https://api.moonshot.cn/v1',
      })
      expect(createAccountMock.mock.calls[0]?.[0]?.credentials).not.toHaveProperty('protocol_rules')
    })
  })

  it('groups the aggregators on their own row below the CN providers', () => {
    const wrapper = mountModal()
    const labels = (testid: string) =>
      wrapper.get(`[data-testid="${testid}"]`).findAll('button').map(button => button.text().trim())
    expect(labels('platform-row-cn')).toEqual(['Kimi', 'Zhipu GLM', 'DeepSeek', 'MiniMax'])
    expect(labels('platform-row-aggregators')).toEqual(['OpenCode', 'Sub2API / New API', 'Command Code', 'Cline', 'Mistral', 'Qwen', 'MiMo', 'Doubao', 'Hunyuan', 'Ollama'])
  })

  it('creates a Cline account without an account type and with only the Chat Completions endpoint', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-button-cline"]').trigger('click')
    // 积分与 ClinePass 共用同一个 Key，按模型计费，不需要选择账号类型。
    expect(wrapper.find('[data-testid="generic-account-mode"]').exists()).toBe(false)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('cline')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-cline')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload?.platform).toBe('cline')
    expect(payload?.credentials).toMatchObject({
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://api.cline.bot/api/v1',
      api_base_urls: { chat_completions: 'https://api.cline.bot/api/v1' },
    })
    expect(payload?.credentials).not.toHaveProperty('protocol_rules')
    expect(payload?.credentials?.api_base_urls).not.toHaveProperty('responses')
    expect(payload?.credentials?.api_base_urls).not.toHaveProperty('anthropic')
  })

  it('creates Qwen with an independent platform and Chat Completions credentials', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-button-qwen"]').trigger('click')
    expect(wrapper.find('[data-testid="generic-account-mode"]').exists()).toBe(false)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Qwen fixture')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('fixture-qwen-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      platform: 'qwen', type: 'apikey',
      credentials: {
        api_key: 'fixture-qwen-key', account_mode: 'payg', api_protocol: 'adaptive',
        base_url: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
        api_base_urls: { chat_completions: 'https://dashscope.aliyuncs.com/compatible-mode/v1' },
      },
    })
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials.api_base_urls).not.toHaveProperty('responses')
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).not.toHaveProperty('model_mapping')
  })

  it.each([['mimo', 'https://api.xiaomimimo.com/v1'], ['doubao', 'https://ark.cn-beijing.volces.com/api/v3'], ['hunyuan', 'https://api.hunyuan.cloud.tencent.com/v1']])('creates %s as an independent Chat Completions platform', async (platform, baseURL) => {
    const wrapper = mountModal()
    await wrapper.get(`[data-testid="platform-button-${platform}"]`).trigger('click')
    expect(wrapper.find('[data-testid="generic-account-mode"]').exists()).toBe(false)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Qwen fixture')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('fixture-qwen-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      platform, type: 'apikey',
      credentials: {
        api_key: 'fixture-qwen-key', account_mode: 'payg', api_protocol: 'adaptive',
        base_url: baseURL,
        api_base_urls: { chat_completions: baseURL },
      },
    })
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials.api_base_urls).not.toHaveProperty('responses')
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).not.toHaveProperty('model_mapping')
  })

  it('saves Qwen cache options and replaces both endpoint fields with the Token Plan preset', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-button-qwen"]').trigger('click')
    await wrapper.get('[data-testid="qwen-session-cache"]').setValue(true)
    await wrapper.get('[data-testid="qwen-strict-affinity"]').setValue(true)
    await wrapper.get('[data-testid="qwen-token-plan-url"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Qwen cache fixture')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('fixture-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      platform: 'qwen', type: 'apikey', credentials: {
        base_url: 'https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1',
        api_base_urls: { chat_completions: 'https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1' },
        qwen_session_cache_enabled: true,
        qwen_strict_session_affinity: true
      }
    })
  })

  it('creates Mistral through the catalog with API key and only its native Chat endpoint', async () => {
    const wrapper = mountModal()
    await wrapper.get('[data-testid="platform-button-mistral"]').trigger('click')
    expect(wrapper.get('[data-testid="platform-button-mistral"]').classes()).toContain('text-orange-600')
    expect(wrapper.find('button.border-orange-500').exists()).toBe(true)
    expect(wrapper.find('button.border-orange-500 .bg-orange-500').exists()).toBe(true)
    expect(wrapper.find('[data-testid="generic-account-mode"]').exists()).toBe(false)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Mistral')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('fixture-mistral-key')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]).toMatchObject({
      platform: 'mistral',
      type: 'apikey',
      credentials: {
        api_key: 'fixture-mistral-key',
        account_mode: 'payg',
        api_protocol: 'adaptive',
        base_url: 'https://api.mistral.ai/v1',
        api_base_urls: { chat_completions: 'https://api.mistral.ai/v1' },
      },
    })
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials.api_base_urls).toEqual({
      chat_completions: 'https://api.mistral.ai/v1',
    })
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials.model_mapping).toHaveProperty('zai-glm-5-3', 'zai-glm-5-3')
  })

  it('submits adaptive Kimi protocol endpoints', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Kimi')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Kimi adaptive')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-kimi')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://api.moonshot.cn/v1',
      api_base_urls: {
        chat_completions: 'https://api.moonshot.cn/v1',
        anthropic: 'https://api.moonshot.cn/anthropic',
        responses: 'https://api.moonshot.cn/v1'
      }
    })
  })

  it('submits adaptive Kimi Coding Plan Responses endpoint', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Kimi')
    await selectButtonByText(wrapper, 'admin.accounts.cnProviders.accountMode.coding')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Kimi coding')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-kimi-coding')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'coding',
      api_protocol: 'adaptive',
      base_url: 'https://api.kimi.com/coding/v1',
      api_base_urls: {
        chat_completions: 'https://api.kimi.com/coding/v1',
        anthropic: 'https://api.kimi.com/coding',
        responses: 'https://api.kimi.com/coding/v1'
      }
    })
  })

  it('submits adaptive MiniMax protocol endpoints', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'MiniMax')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('MiniMax adaptive')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-minimax')

    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://api.minimaxi.com/v1',
      api_base_urls: {
        chat_completions: 'https://api.minimaxi.com/v1',
        anthropic: 'https://api.minimaxi.com/anthropic',
        responses: 'https://api.minimaxi.com/v1'
      }
    })
  })

  it('uses the edited adaptive Chat endpoint when previewing upstream models', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Kimi')
    await wrapper
      .get('[data-testid="cn-adaptive-base-url-chat_completions"]')
      .setValue('https://relay.example.com/v1')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-relay')

    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('syncCredentials')).toMatchObject({
      platform: 'kimi',
      type: 'apikey',
      base_url: 'https://relay.example.com/v1',
      api_key: 'sk-relay'
    })
  })

  it('exposes Agent Identity in the OpenAI authorization methods', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('OpenAI account')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')

    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    expect(flow.props('showManualOption')).toBe(true)
    expect(flow.props('showCodexSessionImportOption')).toBe(true)
    expect(flow.props('showAgentIdentityOption')).toBe(true)
    expect(flow.props('showCodexPatOption')).toBe(true)
    expect(flow.props('initialInputMethod')).toBe('manual')
  })

  it.each([
    ['camelCase', { authMode: 'agentIdentity', agentIdentity: { agentRuntimeId: 'runtime' } }],
    ['nested identity without auth_mode', { agent_identity: { agent_runtime_id: 'runtime' } }],
  ])('accepts backend-compatible %s Agent Identity imports', async (_name, content) => {
    const wrapper = await openCodexImportStep()
    const flow = wrapper.getComponent(OAuthAuthorizationFlowStub)
    flow.vm.inputMethod = 'agent_identity'

    flow.vm.$emit('import-codex-session', JSON.stringify(content))
    await flushPromises()

    expect(importCodexSessionMock).toHaveBeenCalledTimes(1)
  })

  it('sends true explicitly when OpenAI long-context billing is enabled', async () => {
    await submitApiKeyAccount('openai', true)

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(true)
  })

  it('omits the OpenAI setting for non-OpenAI account creation', async () => {
    await submitApiKeyAccount('anthropic')

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBeUndefined()
    // 上游倍率探测已放宽到全部 API-key 平台：非 OpenAI 平台与 OpenAI 一致，默认开启。
    expect(createAccountMock.mock.calls[0]?.[0]?.upstream_billing_probe_enabled).toBe(true)
  })

  it.each([false, true])('saves Anthropic mimic with estimated deduction=%s and clears strip identity', async (deduct) => {
    const wrapper = mountModal()
    expect(wrapper.find('[data-testid="anthropic-mimic-claude-code-toggle"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'admin.accounts.claudeConsole')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('Claude Code relay')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('fixture-only-key')

    const mimic = wrapper.get('[data-testid="anthropic-mimic-claude-code-toggle"]')
    const strip = wrapper.findAll('div.flex.items-center.justify-between')
      .find(row => row.text().includes('admin.accounts.anthropic.stripClaudeCodeIdentityDesc'))!
      .get('button')
    expect(mimic.classes()).not.toContain('bg-primary-600')
    await strip.trigger('click')
    await mimic.trigger('click')
    await flushPromises()
    expect(strip.classes()).not.toContain('bg-primary-600')
    const deduction = wrapper.get('[data-testid="anthropic-mimic-claude-code-deduct-tokens-toggle"]')
    expect(deduction.attributes('aria-checked')).toBe('false')
    if (deduct) {
      await deduction.trigger('click')
    }
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload).toMatchObject({
      platform: 'anthropic', type: 'apikey', extra: { anthropic_mimic_claude_code: true },
    })
    expect(payload.extra).not.toHaveProperty('anthropic_strip_claude_code_identity')
    if (deduct) {
      expect(payload.extra.anthropic_mimic_claude_code_deduct_tokens).toBe(true)
    } else {
      expect(payload.extra).not.toHaveProperty('anthropic_mimic_claude_code_deduct_tokens')
    }
  })

  it('clears the Anthropic mimic switch when changing the account platform', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'admin.accounts.claudeConsole')
    await wrapper.get('[data-testid="anthropic-mimic-claude-code-toggle"]').trigger('click')
    await wrapper.get('[data-testid="anthropic-mimic-claude-code-deduct-tokens-toggle"]').trigger('click')
    await selectButtonByText(wrapper, 'OpenAI')
    expect(wrapper.find('[data-testid="anthropic-mimic-claude-code-toggle"]').exists()).toBe(false)
    await selectButtonByText(wrapper, 'Anthropic')
    await selectButtonByText(wrapper, 'admin.accounts.claudeConsole')
    expect(wrapper.get('[data-testid="anthropic-mimic-claude-code-toggle"]').classes()).not.toContain('bg-primary-600')
    await wrapper.get('[data-testid="anthropic-mimic-claude-code-toggle"]').trigger('click')
    expect(wrapper.get('[data-testid="anthropic-mimic-claude-code-deduct-tokens-toggle"]').attributes('aria-checked')).toBe('false')
  })

  it('sends an explicit disabled state when the non-OpenAI create toggle is turned off', async () => {
    await submitApiKeyAccount('anthropic', false, true)

    expect(createAccountMock.mock.calls[0]?.[0]?.upstream_billing_probe_enabled).toBe(false)
  })

  it('preserves Antigravity account options for every refresh token imported', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Antigravity')
    await wrapper.get('[data-tour="account-form-name"]').setValue('Antigravity import')
    for (const option of ['mixedScheduling', 'allowOverages']) {
      const label = wrapper.findAll('label').find(label => label.text() === `admin.accounts.${option}`)
      if (!label) throw new Error(`Missing ${option} checkbox`)
      await label.get('input').setValue(true)
    }
    await wrapper.get('[data-testid="upstream-request-id-header"]').setValue('x-trace-id')
    await wrapper.get('#create-account-form').trigger('submit.prevent')
    await flushPromises()
    wrapper.getComponent(OAuthAuthorizationFlowStub).vm.$emit('validate-refresh-token', 'test-one\ntest-two')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(2)
    for (const [payload] of createAccountMock.mock.calls) {
      expect(payload.extra).toEqual({
        mixed_scheduling: true,
        cost_multiplier: 0.1,
        allow_overages: true,
        upstream_request_id_header: 'x-trace-id',
      })
    }
    wrapper.unmount()
  })

  it('antigravity upstream 创建默认携带上游倍率探测开关', async () => {
    // antigravity upstream 走独立创建 helper，
    // 也必须与其余 API-key 平台一样默认开启探测并传递开关。
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Antigravity')
    await selectButtonByText(wrapper, 'admin.accounts.types.antigravityApikey')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('antigravity relay')
    const baseInput = wrapper
      .findAll('input')
      .find((candidate) => candidate.attributes('placeholder') === 'https://cloudcode-pa.googleapis.com')
    expect(baseInput).toBeDefined()
    await baseInput?.setValue('https://relay.example')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-upstream')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload?.platform).toBe('antigravity')
    expect(payload?.type).toBe('apikey')
    expect(payload?.upstream_billing_probe_enabled).toBe(true)
    // 创建成功后前端立即发起一次首探（与其他 apikey 平台一致）。
    expect(probeUpstreamBillingMock).toHaveBeenCalledWith(42)
  })

  it('leaves Codex session import billing ownership to the backend', async () => {
    const wrapper = await openCodexImportStep()
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock).toHaveBeenCalledTimes(1)
    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBeUndefined()
  })

  it('leaves Codex PAT import billing ownership to the backend', async () => {
    const wrapper = await openCodexImportStep()
    await wrapper.get('[data-testid="import-codex-pat"]').trigger('click')
    await flushPromises()

    expect(createOpenAICodexPATMock).toHaveBeenCalledTimes(1)
    expect(createOpenAICodexPATMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBeUndefined()
  })

  it('sends explicit true for Codex session import after the toggle is enabled', async () => {
    const wrapper = await openCodexImportStep(1)
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(true)
  })

  it('sends explicit false for Codex session import after the toggle is changed back', async () => {
    const wrapper = await openCodexImportStep(2)
    await wrapper.get('[data-testid="import-codex-session"]').trigger('click')
    await flushPromises()

    expect(importCodexSessionMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('sends explicit true for Codex PAT import after the toggle is enabled', async () => {
    const wrapper = await openCodexImportStep(1)
    await wrapper.get('[data-testid="import-codex-pat"]').trigger('click')
    await flushPromises()

    expect(createOpenAICodexPATMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(true)
  })

  it('sends explicit false for Codex PAT import after the toggle is changed back', async () => {
    const wrapper = await openCodexImportStep(2)
    await wrapper.get('[data-testid="import-codex-pat"]').trigger('click')
    await flushPromises()

    expect(createOpenAICodexPATMock.mock.calls[0]?.[0]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })
})

describe('CreateAccountModal gemini explicit cache upstream switch', () => {
  beforeEach(() => {
    authIsSimpleMode.value = true
    createAccountMock.mockReset().mockResolvedValue({ id: 43, platform: 'gemini', type: 'apikey' })
    probeUpstreamBillingMock.mockReset().mockResolvedValue({})
    syncUpstreamModelsMock.mockReset().mockResolvedValue({ models: [], metadata: {} })
  })

  it('only offers the switch for a custom base url and sends it on create', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Gemini')
    await selectButtonByText(wrapper, 'admin.accounts.gemini.accountType.apiKeyTitle')
    expect(wrapper.find('[data-testid="explicit-cache-upstream-section"]').exists()).toBe(false)

    const baseUrlInput = wrapper
      .findAll('form#create-account-form input[type="text"]')
      .find((input) => (input.element as HTMLInputElement).value === 'https://generativelanguage.googleapis.com')
    expect(baseUrlInput).toBeDefined()
    await baseUrlInput!.setValue('https://upstream.example.com')
    expect(wrapper.find('[data-testid="explicit-cache-upstream-section"]').exists()).toBe(true)

    await wrapper.get('[data-testid="explicit-cache-upstream-toggle"]').trigger('click')
    await wrapper.get('[data-testid="explicit-cache-upstream-max-ttl"]').setValue('1800')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('gemini upstream gateway')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-upstream')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      base_url: 'https://upstream.example.com',
      explicit_cache_upstream: true,
      explicit_cache_upstream_max_ttl_seconds: 1800
    })
  })

  it('only offers the AI Studio tier for the official base url', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Gemini')
    await selectButtonByText(wrapper, 'admin.accounts.gemini.accountType.apiKeyTitle')
    expect(wrapper.find('[data-testid="gemini-oauth-tier"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="gemini-apikey-note"]').exists()).toBe(true)
    await wrapper.get('[data-testid="gemini-apikey-tier"]').setValue('aistudio_paid')

    const baseUrlInput = wrapper
      .findAll('form#create-account-form input[type="text"]')
      .find((input) => (input.element as HTMLInputElement).value === 'https://generativelanguage.googleapis.com')
    expect(baseUrlInput).toBeDefined()
    await baseUrlInput!.setValue('https://upstream.example.com')
    expect(wrapper.find('[data-testid="gemini-apikey-tier"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="gemini-apikey-note"]').exists()).toBe(false)

    await wrapper.get('form#create-account-form input[type="text"]').setValue('gemini relay')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-upstream')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({ base_url: 'https://upstream.example.com' })
    expect(credentials).not.toHaveProperty('tier_id')
  })

  it('shows the OAuth tier fallback only on the OAuth form', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Gemini')
    await selectButtonByText(wrapper, 'admin.accounts.gemini.accountType.oauthTitle')
    expect(wrapper.find('[data-testid="gemini-oauth-tier"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="gemini-apikey-note"]').exists()).toBe(false)
  })

  it('keeps the selected AI Studio tier for the official base url', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Gemini')
    await selectButtonByText(wrapper, 'admin.accounts.gemini.accountType.apiKeyTitle')
    await wrapper.get('[data-testid="gemini-apikey-tier"]').setValue('aistudio_paid')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('gemini official')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('AIza-official')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      base_url: 'https://generativelanguage.googleapis.com',
      tier_id: 'aistudio_paid'
    })
  })
})

describe('CreateAccountModal Vertex API key auth', () => {
  beforeEach(() => {
    authIsSimpleMode.value = true
    createAccountMock.mockReset().mockResolvedValue({ id: 44, platform: 'gemini', type: 'service_account' })
    probeUpstreamBillingMock.mockReset().mockResolvedValue({})
    syncUpstreamModelsMock.mockReset().mockResolvedValue({ models: [], metadata: {} })
  })

  async function openGeminiVertexApiKeyForm() {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'Gemini')
    await selectButtonByText(wrapper, 'admin.accounts.vertexLabel')
    await wrapper.get('[data-testid="vertex-auth-mode-apikey"]').setValue(true)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('vertex api key account')
    await wrapper.get('[data-testid="vertex-api-key-input"]').setValue(' vertex-key ')
    return wrapper
  }

  it('creates a Gemini Vertex account with API key auth and no project for the express endpoint', async () => {
    const wrapper = await openGeminiVertexApiKeyForm()
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const payload = createAccountMock.mock.calls[0]?.[0]
    expect(payload?.platform).toBe('gemini')
    expect(payload?.type).toBe('service_account')
    expect(payload?.credentials).toEqual({
      auth_mode: 'apikey',
      api_key: 'vertex-key',
      location: 'global',
      tier_id: 'vertex'
    })
  })

  it('sends the project id when an API key account targets a project endpoint', async () => {
    const wrapper = await openGeminiVertexApiKeyForm()
    await wrapper.get('[data-testid="vertex-api-key-project-id-input"]').setValue(' my-project ')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock.mock.calls[0]?.[0]?.credentials).toMatchObject({
      auth_mode: 'apikey',
      api_key: 'vertex-key',
      project_id: 'my-project',
      location: 'global'
    })
  })

  it('keeps Anthropic Vertex accounts on Service Account JSON only', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'admin.accounts.vertexLabel')
    expect(wrapper.find('[data-testid="vertex-auth-mode-apikey"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="vertex-api-key-input"]').exists()).toBe(false)
  })
})

describe('explicit upstream channel on account creation', () => {
 it('confirms selected ownership, sends immutable entity ID and verifies binding without duplicating after a failed readback', async () => {
  const w = mountModal(); await selectButtonByText(w, 'admin.accounts.claudeConsole')
  await w.get('form#create-account-form input[type="text"]').setValue('owned account')
  await w.get('form#create-account-form input[type="password"]').setValue('fixture-only-key')
  createAccountMock.mockResolvedValue({ id: 700, name: 'owned account', platform: 'anthropic', type: 'apikey' })
  w.getComponent(UpstreamChannelSelector).vm.$emit('update:modelValue', 7); await flushPromises()
  await w.get('form#create-account-form').trigger('submit.prevent'); await flushPromises(); expect(createAccountMock).not.toHaveBeenCalled()
  await w.get('[data-testid="confirm-create-channel"]').setValue(true)
  vi.mocked(readChannelBindings).mockRejectedValueOnce(new Error('offline'))
  await w.get('form#create-account-form').trigger('submit.prevent'); await flushPromises()
  expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({ upstream_channel_id: 7, confirm_upstream_channel_binding: true }))
  expect(w.emitted('created')).toBeUndefined()
  vi.mocked(readChannelBindings).mockResolvedValue([{ account_id: 700, account_name: 'owned account', channel_id: 7, revision: 1, deleted: false }])
  await w.get('form#create-account-form').trigger('submit.prevent'); await flushPromises()
  expect(createAccountMock).toHaveBeenCalledTimes(1); expect(w.emitted('created')).toHaveLength(1)
 })
 it('supports paging a channel catalog and selecting an entity regardless of account URL', async () => {
  vi.mocked(listUpstreamChannels).mockResolvedValue({ items: [{ id: 7, code: 'supplier', name: '渠道', remark: '', revision: 1, members: 0 }], total: 21 })
  const w = mountModal(); const selector = w.getComponent(UpstreamChannelSelector)
  await selector.get('[data-testid="upstream-channel-select"]').trigger('focus'); await flushPromises()
  await selector.get('[data-testid="upstream-channel-select"]').setValue('7')
  expect(w.find('[data-testid="confirm-create-channel"]').exists()).toBe(true)
 })
})

describe('mature provider import entry', () => {
  it('offers provider selection for OpenAI API Key and Responses accounts', async () => {
    const w = mountModal()
    await selectButtonByText(w, 'OpenAI')
    await selectButtonByText(w, 'API Key')
    expect(w.find('[data-testid="provider-import-mode"]').exists(), 'API Key and Responses accounts must offer provider import').toBe(true)
  })
})

it.each(['new_api', 'sub2api'])('creates an unrestricted %s gateway when models are untouched', async (kind) => {
  const groups = [{ id: 1, name: 'Fixture OpenAI', platform: 'openai', status: 'active', rate_multiplier: 1, require_oauth_only: false }]
  createAccountMock.mockReset().mockResolvedValue({ id: 1003, platform: 'gateway', type: 'gateway' })
  syncUpstreamModelsMock.mockClear()
  vi.mocked(accountsAPI.syncUpstreamModels).mockClear()
  vi.mocked(accountsAPI.syncUpstreamModelsPreview).mockClear()
  const wrapper = mountModal(groups, false, [], true)
  await wrapper.get('[data-testid="platform-button-gateway"]').trigger('click')
  await wrapper.get('[data-tour="account-form-name"]').setValue('Untouched gateway')
  const fields = wrapper.get('[data-testid="gateway-account-fields"]')
  await fields.get('select').setValue(kind)
  await fields.get('input[type="url"]').setValue('https://relay.example.com')
  await fields.get('input[type="password"]').setValue('synthetic-key')
  await wrapper.get('[data-tour="account-form-groups"] input[value="1"]').setValue(true)
  await flushPromises()
  const selector = wrapper.getComponent(ModelWhitelistSelector)
  expect(selector.props('modelValue')).toEqual([])
  expect(selector.props('modelMappings')).toEqual([])
  await wrapper.get('#create-account-form').trigger('submit.prevent')
  await flushPromises()
  expect(createAccountMock).toHaveBeenCalledOnce()
  expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
    platform: 'gateway', type: 'gateway', group_ids: [1],
    credentials: {
      upstream_kind: kind, base_url: 'https://relay.example.com', api_key: 'synthetic-key', model_mapping: {}
    }
  }))
  expect(syncUpstreamModelsMock).not.toHaveBeenCalled()
  expect(accountsAPI.syncUpstreamModels).not.toHaveBeenCalled()
  expect(accountsAPI.syncUpstreamModelsPreview).not.toHaveBeenCalled()
})

it.each(['new_api', 'sub2api'])('creates a %s gateway with editable account models and one calling key', async (kind) => {
  const wrapper = mountModal()
  await wrapper.get('[data-testid="platform-button-gateway"]').trigger('click')
  await wrapper.get('[data-tour="account-form-name"]').setValue('fixture gateway')
  const fields = wrapper.get('[data-testid="gateway-account-fields"]')
  await fields.get('select').setValue(kind)
  await fields.get('input[type="url"]').setValue('https://relay.example.com')
  await fields.get('input[type="password"]').setValue('fixture-only')
  const selector = wrapper.getComponent(ModelWhitelistSelectorStub)
  expect(selector.props('syncCredentials')).toMatchObject({
    platform: 'gateway', type: 'gateway', upstream_kind: kind,
    base_url: 'https://relay.example.com', api_key: 'fixture-only'
  })
  selector.vm.$emit('update:modelValue', ['live'])
  selector.vm.$emit('update:modelMappings', [{ from: 'public', to: 'live' }])
  await flushPromises()
  await wrapper.get('#create-account-form').trigger('submit.prevent')
  await flushPromises()
  expect(createAccountMock).toHaveBeenCalledWith(expect.objectContaining({
    platform: 'gateway',
    type: 'gateway',
    credentials: expect.objectContaining({
      upstream_kind: kind, base_url: 'https://relay.example.com', api_key: 'fixture-only',
      model_mapping: { live: 'live', public: 'live' }
    })
  }))
})

describe('CreateAccountModal Ollama Cloud protocol and quota mode', () => {
  beforeEach(() => {
    createAccountMock.mockReset().mockResolvedValue({ id: 42, platform: 'ollama_cloud', type: 'apikey' })
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  async function selectOllamaCloudPlatform(wrapper: ReturnType<typeof mountModal>) {
    await selectButtonByText(wrapper, 'Ollama')
  }

  it('shows the protocol selector with adaptive defaults when Ollama Cloud is selected', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)

    // 协议选择器出现且默认 adaptive（adaptive 区渲染三个原生端点输入框）
    expect(wrapper.findAll('button').some((b) => b.text().includes('admin.accounts.cnProviders.apiProtocol.adaptive'))).toBe(true)
    expect(wrapper.find('[data-testid="cn-adaptive-base-url-chat_completions"]').exists()).toBe(true)
    expect((wrapper.get('[data-testid="cn-adaptive-base-url-chat_completions"]').element as HTMLInputElement).value).toBe('https://ollama.com/v1')
    // anthropic 端点预设不带 /v1（/v1/v1 静默 404 坑）
    const anthropicUrl = (wrapper.get('[data-testid="cn-adaptive-base-url-anthropic"]').element as HTMLInputElement).value
    expect(anthropicUrl).toBe('https://ollama.com')
    expect(anthropicUrl.includes('/v1')).toBe(false)
    expect((wrapper.get('[data-testid="cn-adaptive-base-url-responses"]').element as HTMLInputElement).value).toBe('https://ollama.com/v1')
  })

  it('submits adaptive ollama_cloud credentials with api_protocol and api_base_urls', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama cloud')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({
      account_mode: 'ollama_legacy',
      api_protocol: 'adaptive',
      base_url: 'https://ollama.com/v1',
      api_base_urls: {
        chat_completions: 'https://ollama.com/v1',
        anthropic: 'https://ollama.com',
        responses: 'https://ollama.com/v1'
      }
    })
    expect('monthly_credit_usd' in credentials).toBe(false)
    // 默认预填平台已定价模型白名单，对齐后端 validateOllamaCloudAccountModelPricingGate 门禁
    expect(credentials?.model_mapping).toBeDefined()
    expect(Object.keys(credentials?.model_mapping as Record<string, string>).length).toBeGreaterThan(0)
  })

  it('prefills the locked anthropic protocol endpoint without the /v1 suffix', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.cnProviders.apiProtocol.anthropic')

    const baseUrlInput = wrapper
      .findAll('form#create-account-form input[type="text"]')
      .map((input) => input.element as HTMLInputElement)
      .find((input) => input.value.startsWith('https://ollama.com'))
    expect(baseUrlInput).toBeDefined()
    expect(baseUrlInput?.value).toBe('https://ollama.com')
    expect(baseUrlInput?.value.includes('/v1')).toBe(false)
  })

  it('submits ollama_credits mode with the monthly credit amount', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.ollamaCloud.accountMode.credits')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama credits')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({
      account_mode: 'ollama_credits',
      api_protocol: 'adaptive',
      monthly_credit_usd: 60
    })
  })

  it('rejects ollama_credits mode without a positive monthly credit', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.ollamaCloud.accountMode.credits')
    await wrapper.get('[data-testid="ollama-monthly-credit-usd"]').setValue('0')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama credits')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).not.toHaveBeenCalled()
  })

  it('applies the 300 USD quick preset to the monthly credit input', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.ollamaCloud.accountMode.credits')
    await wrapper.get('[data-testid="ollama-credit-preset-300"]').trigger('click')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama credits 300')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({
      account_mode: 'ollama_credits',
      monthly_credit_usd: 300
    })
  })

  it('submits a locked protocol with the legacy mode and no credit field', async () => {
    const wrapper = mountModal()
    await selectOllamaCloudPlatform(wrapper)
    await selectButtonByText(wrapper, 'admin.accounts.cnProviders.apiProtocol.chatCompletions')
    await wrapper.get('form#create-account-form input[type="text"]').setValue('ollama cc')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-ollama')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    const credentials = createAccountMock.mock.calls[0]?.[0]?.credentials
    expect(credentials).toMatchObject({
      account_mode: 'ollama_legacy',
      api_protocol: 'chat_completions',
      base_url: 'https://ollama.com/v1'
    })
    expect('monthly_credit_usd' in credentials).toBe(false)
    expect('api_base_urls' in credentials).toBe(false)
  })
})

describe('CreateAccountModal OpenAI ignore default service_tier downgrade', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    createAccountMock.mockResolvedValue({ id: 1 })
  })

  it('defaults OpenAI API key default-tier downgrade override to off and omits it from extra', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')

    const toggle = wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]')
    expect(toggle.attributes('disabled')).toBeDefined()
    expect(toggle.attributes('aria-checked')).toBe('false')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(false)

    await wrapper.get('form#create-account-form input[type="text"]').setValue('Official OpenAI')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-official')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty(
      'openai_ignore_default_service_tier_downgrade'
    )
  })

  it('shows custom Base URL hint and submits openai_ignore_default_service_tier_downgrade when enabled', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')

    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('http://127.0.0.1:8080/v1')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(true)

    const toggle = wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]')
    await toggle.trigger('click')
    expect(toggle.attributes('aria-checked')).toBe('true')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(false)

    await wrapper.get('form#create-account-form input[type="text"]').setValue('Codex Relay')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-relay')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(
      createAccountMock.mock.calls[0]?.[0]?.extra?.openai_ignore_default_service_tier_downgrade
    ).toBe(true)
  })

  it('hides default-tier downgrade override for OpenAI OAuth and non-OpenAI platforms and resets on platform switch', async () => {
    const anthropicWrapper = mountModal()
    expect(
      anthropicWrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)
    anthropicWrapper.unmount()

    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)

    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://relay.example/v1')
    await wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').trigger('click')
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('true')

    await selectButtonByText(wrapper, 'Kimi')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)

    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('false')
  })

  it('resets and omits default-tier downgrade override when switching from OpenAI API Key to OAuth', async () => {
    const wrapper = mountModal()
    await selectButtonByText(wrapper, 'OpenAI')
    await selectButtonByText(wrapper, 'API Key')
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://relay.example/v1')
    await wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').trigger('click')
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('true')

    await selectButtonByText(wrapper, 'OAuth')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)

    await selectButtonByText(wrapper, 'API Key')
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('false')

    await wrapper.get('form#create-account-form input[type="text"]').setValue('Reset Check')
    await wrapper.get('form#create-account-form input[type="password"]').setValue('sk-reset')
    await wrapper.get('form#create-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(createAccountMock).toHaveBeenCalledTimes(1)
    expect(createAccountMock.mock.calls[0]?.[0]?.extra).not.toHaveProperty(
      'openai_ignore_default_service_tier_downgrade'
    )
  })
})

it('creates a supplier account with the shared API key form', async () => {
  const create = vi.spyOn(supplierAccounts, 'create').mockResolvedValue({ id: 8 } as any)
  const wrapper = mountModal([], false, [], false, true)
  await selectButtonByText(wrapper, 'OpenAI')
  await selectButtonByText(wrapper, 'API Key')
  await wrapper.get('[data-tour="account-form-name"]').setValue('Edge')
  await wrapper.get('form#create-account-form input[type="password"]').setValue('test-api-key')
  await wrapper.get('fieldset input[step="any"]').setValue('0.15')
  await wrapper.get('#create-account-form').trigger('submit.prevent')
  await flushPromises()
  expect(create).toHaveBeenCalledWith(expect.objectContaining({ name: 'Edge', type: 'apikey', credentials: expect.objectContaining({ api_key: 'test-api-key' }) }), expect.objectContaining({ declared_rate: 0.15 }))
  expect(wrapper.emitted('created')).toHaveLength(1)
})
