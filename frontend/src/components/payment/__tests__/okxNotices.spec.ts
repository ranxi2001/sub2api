import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { nextTick } from 'vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import PaymentProviderDialog from '../PaymentProviderDialog.vue'
import ProviderCard from '../ProviderCard.vue'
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

describe('OKX UID announcement at provider entries', () => {
  it.each(['card', 'dialog'])('dismisses from the %s without editing the provider and persists across sessions', async (entry) => {
    const oldId = NEW_FEATURE_NOTICES.binanceUIDPayment
    const okxId = NEW_FEATURE_NOTICES.okxUIDPayment
    const feesId = NEW_FEATURE_NOTICES.paymentProviderFees
    localStorage.setItem('sub2api:new-feature-notices:v1:41', JSON.stringify([oldId]))
    const pinia = createPinia()
    const card = mount(ProviderCard, {
      props: {
        userId: 41,
        provider: {
          id: 1, provider_key: 'okx_pay', name: 'OKX UID',
          config: { receiverId: '123456' }, supported_types: ['okx_pay'],
          enabled: true, payment_mode: '', refund_enabled: false, allow_user_refund: false,
          limits: '', sort_order: 0,
        },
        enabled: true,
        availableTypes: [{ value: 'okx_pay', label: 'OKX UID' }],
      },
      global: { plugins: [pinia] },
    })
    const dialog = mount(PaymentProviderDialog, {
      props: {
        userId: 41, show: true, saving: false, editing: null,
        allKeyOptions: [{ value: 'okx_pay', label: 'OKX UID' }],
        enabledKeyOptions: [{ value: 'okx_pay', label: 'OKX UID' }],
        allPaymentTypes: [{ value: 'okx_pay', label: 'OKX UID' }], redirectLabel: 'Redirect',
      },
      global: {
        plugins: [pinia],
        stubs: {
          BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
          Select: true, ToggleSwitch: true,
        },
      },
    })
    ;(dialog.vm as unknown as { reset: (key: string) => void }).reset('okx_pay')
    await nextTick()
    expect(isNoticeVisible(card, okxId)).toBe(true)
    expect(isNoticeVisible(dialog, okxId)).toBe(true)
    expect(isNoticeVisible(card, feesId)).toBe(true)
    expect(isNoticeVisible(dialog, feesId)).toBe(true)
    const badgeToDismiss = findNoticeBadge(entry === 'card' ? card : dialog, okxId)
    expect(badgeToDismiss).toBeDefined()
    await badgeToDismiss!.get('[data-testid="new-feature-badge"]').trigger('click')
    await nextTick()
    expect(isNoticeVisible(card, okxId)).toBe(false)
    expect(isNoticeVisible(dialog, okxId)).toBe(false)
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
    for (const noticeId of [oldId, okxId, feesId, futureId]) {
      const badge = mount(NewFeatureBadge, {
        props: { userId: 41, noticeId }, global: { plugins: [newSession] },
      })
      expect(badge.find('[data-testid="new-feature-badge"]').exists()).toBe([feesId, futureId].includes(noticeId))
    }
    for (const noticeId of [okxId, feesId]) {
      const otherAdmin = mount(NewFeatureBadge, {
        props: { userId: 42, noticeId }, global: { plugins: [newSession] },
      })
      expect(otherAdmin.find('[data-testid="new-feature-badge"]').exists()).toBe(true)
    }
  })
})

describe('OKX UID provider form', () => {
  it('offers only the UID method and marks all API credentials and the proxy as sensitive', () => {
    expect(getDefaultSupportedTypes('okx_pay')).toEqual(['okx_pay'])
    const fields = getProviderConfigFields('okx_pay', {})
    expect(fields.filter(f => f.sensitive).map(f => f.key)).toEqual(['apiKey', 'secretKey', 'passphrase', 'proxyUrl'])
    expect(fields.find(f => f.key === 'proxyUrl')).toMatchObject({ optional: true, clearable: true })
    expect(fields.map(f => f.key)).toEqual(['orderTimeoutMinutes', 'currency', 'apiKey', 'secretKey', 'passphrase', 'receiverId', 'proxyUrl'])
  })
})
