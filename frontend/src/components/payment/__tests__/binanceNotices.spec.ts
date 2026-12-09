import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { nextTick } from 'vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import PaymentProviderDialog from '../PaymentProviderDialog.vue'
import ProviderCard from '../ProviderCard.vue'
import RateSettings from '../BinanceUIDRateSettings.vue'
import { bepusdtAPI } from '@/api/admin/bepusdt'
import { flushPromises } from '@vue/test-utils'
import { getDefaultSupportedTypes, getProviderConfigFields } from '../providerConfig'

vi.mock('@/api/admin/bepusdt', () => ({ bepusdtAPI: { get: vi.fn(), saveSettings: vi.fn(), saveRatePolicy: vi.fn(), syncRates: vi.fn() } }))

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)
beforeEach(() => localStorage.clear())

function findNoticeBadge(wrapper: VueWrapper, noticeId: string) {
  return wrapper.findAllComponents(NewFeatureBadge).find(badge => badge.props('noticeId') === noticeId)
}

function isNoticeVisible(wrapper: VueWrapper, noticeId: string) {
  return findNoticeBadge(wrapper, noticeId)?.find('[data-testid="new-feature-badge"]').exists() ?? false
}

describe('Binance UID announcement at provider entries', () => {
  it.each(['card', 'dialog'])('dismisses from the %s without editing the provider and persists across sessions', async (entry) => {
    const oldId = NEW_FEATURE_NOTICES.protocolFeatureSwitches
    const binanceId = NEW_FEATURE_NOTICES.binanceUIDPayment
    const feesId = NEW_FEATURE_NOTICES.paymentProviderFees
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([oldId]))
    const pinia = createPinia()
    const card = mount(ProviderCard, {
      props: {
        userId: 41,
        provider: {
          id: 1, provider_key: 'binance_pay', name: 'Binance UID',
          config: { receiverId: '123456' }, supported_types: ['binance_pay'],
          enabled: true, payment_mode: '', refund_enabled: false, allow_user_refund: false,
          limits: '', sort_order: 0,
        },
        enabled: true,
        availableTypes: [{ value: 'binance_pay', label: 'Binance UID' }],
      },
      global: { plugins: [pinia] },
    })
    const dialog = mount(PaymentProviderDialog, {
      props: {
        userId: 41, show: true, saving: false, editing: null,
        allKeyOptions: [{ value: 'binance_pay', label: 'Binance UID' }],
        enabledKeyOptions: [{ value: 'binance_pay', label: 'Binance UID' }],
        allPaymentTypes: [{ value: 'binance_pay', label: 'Binance UID' }], redirectLabel: 'Redirect',
      },
      global: {
        plugins: [pinia],
        stubs: {
          BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
          Select: true, ToggleSwitch: true,
        },
      },
    })
    ;(dialog.vm as unknown as { reset: (key: string) => void }).reset('binance_pay')
    await nextTick()
    expect(isNoticeVisible(card, binanceId)).toBe(true)
    expect(isNoticeVisible(dialog, binanceId)).toBe(true)
    expect(isNoticeVisible(card, feesId)).toBe(true)
    expect(isNoticeVisible(dialog, feesId)).toBe(true)
    const badgeToDismiss = findNoticeBadge(entry === 'card' ? card : dialog, binanceId)
    expect(badgeToDismiss).toBeDefined()
    await badgeToDismiss!.get('[data-testid="new-feature-badge"]').trigger('click')
    await nextTick()
    expect(isNoticeVisible(card, binanceId)).toBe(false)
    expect(isNoticeVisible(dialog, binanceId)).toBe(false)
    expect(isNoticeVisible(card, feesId)).toBe(true)
    expect(isNoticeVisible(dialog, feesId)).toBe(true)
    for (const event of ['toggleField', 'toggleType', 'edit', 'delete']) {
      expect(card.emitted(event)).toBeUndefined()
    }
    expect(dialog.emitted('save')).toBeUndefined()
    card.unmount()
    dialog.unmount()

    const newSession = createPinia()
    const futureId = 'future-payment-announcement-C'
    for (const noticeId of [oldId, binanceId, feesId, futureId]) {
      const badge = mount(NewFeatureBadge, {
        props: { userId: 41, noticeId }, global: { plugins: [newSession] },
      })
      expect(badge.find('[data-testid="new-feature-badge"]').exists()).toBe([feesId, futureId].includes(noticeId))
    }
    for (const noticeId of [binanceId, feesId]) {
      const otherAdmin = mount(NewFeatureBadge, {
        props: { userId: 42, noticeId }, global: { plugins: [newSession] },
      })
      expect(otherAdmin.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
    }
  })
})

describe('Binance UID provider form', () => {
  it('offers the optional proxy and keeps its URL sensitive and clearable', () => {
    expect(getDefaultSupportedTypes('binance_pay')).toEqual(['binance_pay'])
    const fields = getProviderConfigFields('binance_pay', {})
    expect(fields.filter(f => f.sensitive).map(f => f.key)).toEqual(['apiKey', 'secretKey', 'proxyUrl'])
    expect(fields.find(f => f.key === 'proxyUrl')).toMatchObject({ optional: true, clearable: true })
    expect(fields.map(f => f.key)).toEqual(['orderTimeoutMinutes', 'currency', 'apiKey', 'secretKey', 'proxyUrl', 'receiverId', 'receiveLink'])
  })
})

describe('Binance proxy editing and notice', () => {
  const provider = {
    id: 7, provider_key: 'binance_pay', name: 'Mock Binance',
    config: { receiverId: '123', currency: 'USD' }, supported_types: ['binance_pay'],
    enabled: true, payment_mode: '', refund_enabled: false, allow_user_refund: false, limits: '', sort_order: 0,
  }
  function open(pinia = createPinia()) {
    const view = mount(PaymentProviderDialog, { props: {
      userId: 41, show: true, saving: false, editing: provider,
      allKeyOptions: [{ value: 'binance_pay', label: 'Binance UID' }],
      enabledKeyOptions: [{ value: 'binance_pay', label: 'Binance UID' }],
      allPaymentTypes: [{ value: 'binance_pay', label: 'Binance UID' }], redirectLabel: 'Redirect',
    }, global: { plugins: [pinia], stubs: {
      BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' }, Select: true, ToggleSwitch: true,
    } } })
    ;(view.vm as unknown as { loadProvider: (value: typeof provider) => void }).loadProvider(provider)
    return view
  }
  it('omits a blank proxy to preserve it, submits replacements, and explicitly clears it', async () => {
    const view = open(); await nextTick()
    await view.get('form').trigger('submit')
    expect((view.emitted('save')![0][0] as { config: Record<string, string> }).config).not.toHaveProperty('proxyUrl')
    await view.get('input[aria-label="admin.settings.payment.field_proxyUrl"]').setValue('http://fixture:password@proxy.example:8080')
    await view.get('form').trigger('submit')
    expect((view.emitted('save')![1][0] as { config: Record<string, string> }).config.proxyUrl).toBe('http://fixture:password@proxy.example:8080')
    await view.get('[data-testid="clear-proxyUrl"]').setValue(true)
    await view.get('form').trigger('submit')
    expect((view.emitted('save')![2][0] as { config: Record<string, string> }).config.proxyUrl).toBe('')
  })
  it('shows the new notice independently of UID payment and persists dismissal', async () => {
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([NEW_FEATURE_NOTICES.binanceUIDPayment]))
    const pinia = createPinia()
    const first = open(pinia), second = open(pinia)
    await nextTick()
    const notice = NEW_FEATURE_NOTICES.binanceUIDPaymentProxy
    expect(isNoticeVisible(first, NEW_FEATURE_NOTICES.binanceUIDPayment)).toBe(false)
    expect(isNoticeVisible(first, notice)).toBe(true)
    expect(isNoticeVisible(second, notice)).toBe(true)
    await findNoticeBadge(first, notice)!.get('[data-testid="new-feature-badge"]').trigger('click')
    await nextTick()
    expect(isNoticeVisible(first, notice)).toBe(false)
    expect(isNoticeVisible(second, notice)).toBe(false)
    const refreshed = open(createPinia()); await nextTick()
    expect(isNoticeVisible(refreshed, notice)).toBe(false)
    const future = mount(NewFeatureBadge, { props: { userId: 41, noticeId: 'future-proxy-notice' }, global: { plugins: [createPinia()] } })
    expect(future.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
  })
})

describe('Binance UID shared rate configuration', () => {
  it('loads the existing chain settings and saves the same API and policy endpoints', async () => {
    vi.mocked(bepusdtAPI.get).mockResolvedValue({ data: {
      settings: { rate_sync_coingecko_api_url: 'https://rates.example.invalid', rate_sync_interval: '600' },
      secret_configured: { rate_sync_coingecko_api_key: true }, rate_policies: [], wallets: [], rates: [], stats: {},
    } } as Awaited<ReturnType<typeof bepusdtAPI.get>>)
    const view = mount(RateSettings, { props: { userId: 41 }, global: {
      plugins: [createPinia()], stubs: { CryptoRateSettings: { template: '<button data-testid="rate-save" @click="$emit(\'save\', {crypto: \'USDT\', fiat: \'CNY\', source: \'manual\', fixed_rate: \'6.6\', adjustment: \'0\', trade_type: \'\'})">save</button>' } },
    } })
    const details = view.get('details')
    ;(details.element as HTMLDetailsElement).open = true
    await details.trigger('toggle'); await flushPromises()
    expect(view.get('#binance-rate-api').element).toHaveProperty('value', 'https://rates.example.invalid')
    await view.get('#binance-rate-api').setValue('https://new-rates.example.invalid')
    await view.get('button.btn-primary').trigger('click'); await flushPromises()
    expect(bepusdtAPI.saveSettings).toHaveBeenCalledWith(expect.objectContaining({ rate_sync_coingecko_api_url: 'https://new-rates.example.invalid', rate_sync_coingecko_api_key: '' }))
    await view.get('[data-testid="rate-save"]').trigger('click'); await flushPromises()
    expect(bepusdtAPI.saveRatePolicy).toHaveBeenCalledWith(expect.objectContaining({ crypto: 'USDT', fiat: 'CNY', source: 'manual', fixed_rate: '6.6' }))
  })
})
