import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import PaymentView from '../PaymentView.vue'
import { PAYMENT_RECOVERY_STORAGE_KEY } from '@/components/payment/paymentFlow'
import { formatPaymentAmount } from '@/components/payment/currency'
import RechargeCouponPicker from '@/components/payment/RechargeCouponPicker.vue'
import AmountInput from '@/components/payment/AmountInput.vue'
import PaymentMethodSelector from '@/components/payment/PaymentMethodSelector.vue'
import StripeSubtypeSelector from '@/components/payment/StripeSubtypeSelector.vue'
import LotteryRechargeNotice from '@/components/lottery/LotteryRechargeNotice.vue'
import SubscriptionPlanCard from '@/components/payment/SubscriptionPlanCard.vue'
import en from '@/i18n/locales/en'
import zh from '@/i18n/locales/zh'
import type { CheckoutInfoResponse, MethodLimit, SubscriptionPlan } from '@/types/payment'

const routeState = vi.hoisted(() => ({
  path: '/purchase',
  query: {} as Record<string, unknown>,
}))

const routerReplace = vi.hoisted(() => vi.fn())
const routerPush = vi.hoisted(() => vi.fn())
const routerResolve = vi.hoisted(() => vi.fn(() => ({ href: '/payment/stripe?mock=1' })))
const createOrder = vi.hoisted(() => vi.fn())
const refreshUser = vi.hoisted(() => vi.fn())
const fetchActiveSubscriptions = vi.hoisted(() => vi.fn().mockResolvedValue(undefined))
const activeSubscriptionsState = vi.hoisted(() => ({ value: [] as Array<Record<string, unknown>> }))
const showError = vi.hoisted(() => vi.fn())
const showInfo = vi.hoisted(() => vi.fn())
const showWarning = vi.hoisted(() => vi.fn())
const liandongProducts = vi.hoisted(() => vi.fn())
const liandongOrder = vi.hoisted(() => vi.fn())
const getCheckoutInfo = vi.hoisted(() => vi.fn())
const bridgeInvoke = vi.hoisted(() => vi.fn())
const translate = vi.hoisted(() => vi.fn((key: string) => key))
// Public settings live in a reactive holder so tests can flip feature flags after mount
// and exercise the watchers that react to them.
const appStoreState = vi.hoisted(() => ({
  setPublicSettings: (_value: Record<string, unknown> | undefined) => {},
}))

vi.mock('vue-router', async () => {
  const actual = await vi.importActual<typeof import('vue-router')>('vue-router')
  return {
    ...actual,
    useRoute: () => routeState,
    useRouter: () => ({
      replace: routerReplace,
      push: routerPush,
      resolve: routerResolve,
    }),
  }
})

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: translate,
    }),
  }
})

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    user: {
      username: 'demo-user',
      balance: 0,
    },
    refreshUser,
  }),
}))

vi.mock('@/stores/payment', () => ({
  usePaymentStore: () => ({
    createOrder,
  }),
}))

vi.mock('@/stores/subscriptions', () => ({
  useSubscriptionStore: () => ({
    activeSubscriptions: activeSubscriptionsState.value,
    fetchActiveSubscriptions,
  }),
}))

vi.mock('@/stores', async () => {
  const { reactive } = await import('vue')
  const state = reactive({ cachedPublicSettings: undefined as Record<string, unknown> | undefined })
  appStoreState.setPublicSettings = (value) => {
    state.cachedPublicSettings = value
  }
  return {
    useAppStore: () => ({
      showError,
      showInfo,
      showWarning,
      get cachedPublicSettings() {
        return state.cachedPublicSettings
      },
    }),
  }
})

vi.mock('@/api/payment', () => ({
  paymentAPI: {
    getCheckoutInfo,
    liandongProducts,
    liandongOrder,
    liandongReadiness: async () => ({ data: { status: 'ready' } }),
  },
}))

vi.mock('@/utils/device', () => ({
  isMobileDevice: () => true,
}))

function checkoutInfoFixture(overrides: Partial<CheckoutInfoResponse> = {}) {
  const wxpayMethod: MethodLimit = {
    daily_limit: 0,
    daily_used: 0,
    daily_remaining: 0,
    single_min: 0,
    single_max: 0,
    fee_rate: 0,
    available: true,
  }
  const data: CheckoutInfoResponse = {
    methods: {
      wxpay: wxpayMethod,
    },
    global_min: 0,
    global_max: 0,
    plans: [],
    balance_disabled: false,
    balance_recharge_multiplier: 1,
    subscription_usd_to_cny_rate: 0,
    recharge_fee_rate: 0,
    help_text: '',
    help_image_url: '',
    stripe_publishable_key: '',
  }

  return {
    data: { ...data, ...overrides },
  }
}

function checkoutInfoWithPlansFixture(options: {
  checkout?: Partial<CheckoutInfoResponse>
  method?: Partial<MethodLimit>
  plan?: Partial<SubscriptionPlan>
} = {}) {
  const base = checkoutInfoFixture(options.checkout).data
  const plan: SubscriptionPlan = {
    id: 7,
    group_id: 3,
    name: 'Starter',
    description: '',
    price: 128,
    original_price: 0,
    validity_days: 30,
    validity_unit: 'day',
    rate_multiplier: 1,
    daily_limit_usd: null,
    weekly_limit_usd: null,
    monthly_limit_usd: null,
    features: [],
    group_platform: 'openai',
    sort_order: 1,
    for_sale: true,
    group_name: 'OpenAI',
    ...options.plan,
  }

  return {
    data: {
      ...base,
      methods: {
        ...base.methods,
        wxpay: {
          ...base.methods.wxpay,
          ...options.method,
        },
      },
      plans: [plan],
    },
  }
}

function jsapiOrderFixture(resumeToken: string) {
  return {
    order_id: 123,
    amount: 88,
    pay_amount: 88,
    fee_rate: 0,
    expires_at: '2099-01-01T00:10:00.000Z',
    payment_type: 'wxpay',
    out_trade_no: 'sub2_jsapi_123',
    result_type: 'jsapi_ready' as const,
    resume_token: resumeToken,
    jsapi: {
      appId: 'wx123',
      timeStamp: '1712345678',
      nonceStr: 'nonce',
      package: 'prepay_id=wx123',
      signType: 'RSA',
      paySign: 'signed',
    },
  }
}

function oauthOrderFixture() {
  return {
    order_id: 456,
    amount: 128,
    pay_amount: 128,
    fee_rate: 0,
    expires_at: '2099-01-01T00:10:00.000Z',
    payment_type: 'wxpay',
    result_type: 'oauth_required' as const,
    oauth: {
      authorize_url: '/api/v1/auth/oauth/wechat/payment/start?payment_type=wxpay&redirect=%2Fpurchase%3Ffrom%3Dwechat',
      appid: 'wx123',
      scope: 'snsapi_base',
      redirect_url: '/auth/wechat/payment/callback',
    },
  }
}

async function mountSubscriptionConfirm(
  options: Parameters<typeof checkoutInfoWithPlansFixture>[0] = {},
  subscriptions: Array<Record<string, unknown>> = [],
) {
  vi.useRealTimers()
  routeState.path = '/purchase'
  routeState.query = {
    tab: 'subscription',
    group: '3',
  }
  routerReplace.mockReset().mockResolvedValue(undefined)
  routerPush.mockReset().mockResolvedValue(undefined)
  routerResolve.mockClear()
  createOrder.mockReset()
  refreshUser.mockReset()
  fetchActiveSubscriptions.mockReset().mockResolvedValue(undefined)
  activeSubscriptionsState.value = subscriptions
  showError.mockReset()
  showInfo.mockReset()
  showWarning.mockReset()
  getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoWithPlansFixture(options))
  bridgeInvoke.mockReset()
  window.localStorage.clear()
  ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = undefined

  const wrapper = shallowMount(PaymentView, {
    global: {
      stubs: {
        AppLayout: {
          template: '<div><slot /></div>',
        },
        Teleport: true,
        Transition: false,
      },
    },
  })
  await flushPromises()
  await flushPromises()
  return wrapper
}

async function mountSubscriptionPlanList(planCount: number) {
  vi.useRealTimers()
  routeState.path = '/purchase'
  routeState.query = { tab: 'subscription' }
  routerReplace.mockReset().mockResolvedValue(undefined)
  routerPush.mockReset().mockResolvedValue(undefined)
  routerResolve.mockClear()
  createOrder.mockReset()
  refreshUser.mockReset()
  fetchActiveSubscriptions.mockReset().mockResolvedValue(undefined)
  activeSubscriptionsState.value = []
  showError.mockReset()
  showInfo.mockReset()
  showWarning.mockReset()
  const basePlan = checkoutInfoWithPlansFixture().data.plans[0]
  const plans = Array.from({ length: planCount }, (_, index) => ({
    ...basePlan,
    id: index + 1,
    name: `Plan ${index + 1}`,
  }))
  getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture({ plans }))
  bridgeInvoke.mockReset()
  window.localStorage.clear()
  ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = undefined

  const wrapper = shallowMount(PaymentView, {
    global: {
      stubs: {
        AppLayout: {
          template: '<div><slot /></div>',
        },
        Teleport: true,
        Transition: false,
      },
    },
  })
  await flushPromises()
  await flushPromises()
  return wrapper
}

describe('PaymentView help text', () => {
  beforeEach(() => {
    vi.useRealTimers()
    routeState.path = '/purchase'
    routeState.query = {}
    createOrder.mockReset()
    window.localStorage.clear()
  })

  async function mountHelp(help_text: string, help_image_url = '') {
    getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture({ help_text, help_image_url }))
    const wrapper = shallowMount(PaymentView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    return wrapper
  }

  it('renders headings, emphasis, links, and lists in payment help without starting checkout', async () => {
    const wrapper = await mountHelp('## Recharge help\n\n**Read first**\n\n- [Contact support](https://example.com/help)')
    const help = wrapper.get('.markdown-body')
    expect(help.get('h2').text()).toBe('Recharge help')
    expect(help.get('strong').text()).toBe('Read first')
    expect(help.get('li a').attributes('href')).toBe('https://example.com/help')
    expect(createOrder).not.toHaveBeenCalled()
  })

  it('removes scripts, event handlers, and unsafe URLs from rendered help', async () => {
    const wrapper = await mountHelp([
      '<script>alert(1)</script>',
      '<img src="https://example.com/help.png" onerror="alert(1)">',
      '[Unsafe](javascript:alert%281%29)',
      '[Support](https://example.com/help)',
    ].join('\n\n'))
    const help = wrapper.get('.markdown-body')
    expect(help.find('script').exists()).toBe(false)
    expect(help.get('img').attributes('onerror')).toBeUndefined()
    expect(help.findAll('a').map(link => link.attributes('href'))).toEqual([undefined, 'https://example.com/help'])
  })

  it('keeps plain-text soft line breaks and the separate help image preview', async () => {
    const wrapper = await mountHelp('First line\nSecond line', 'https://example.com/help.png')
    const help = wrapper.get('.markdown-body')
    expect(help.get('p').text()).toBe('First line\nSecond line')
    expect(help.find('br').exists()).toBe(false)
    await wrapper.get('img').trigger('click')
    expect(wrapper.findAll('img')).toHaveLength(2)
    expect(wrapper.findAll('img')[1].attributes('src')).toBe('https://example.com/help.png')
  })

  it('keeps image-only help without an empty Markdown container', async () => {
    const wrapper = await mountHelp('', 'https://example.com/help.png')
    expect(wrapper.find('.markdown-body').exists()).toBe(false)
    expect(wrapper.get('img').attributes('src')).toBe('https://example.com/help.png')
  })
})

describe('PaymentView subscription plan grid', () => {
  it.each([3, 4, 6])('keeps %i plans on the existing mobile/tablet/desktop grid', async (planCount) => {
    const wrapper = await mountSubscriptionPlanList(planCount)
    const cards = wrapper.findAllComponents(SubscriptionPlanCard)

    expect(cards).toHaveLength(planCount)
    expect([...(cards[0].element.parentElement?.classList ?? [])]).toEqual(expect.arrayContaining([
      'grid',
      'grid-cols-1',
      'sm:grid-cols-2',
      'lg:grid-cols-3',
    ]))
  })
})

describe('PaymentView subscription renewal mode', () => {
  function activeSubscription() {
    return {
      id: 11,
      user_id: 1,
      group_id: 3,
      starts_at: '2026-09-01T00:00:00Z',
      expires_at: '2026-10-01T00:00:00Z',
      status: 'active',
      daily_usage_usd: 5,
      weekly_usage_usd: 10,
      monthly_usage_usd: 20,
    }
  }

  async function submitSubscription(wrapper: Awaited<ReturnType<typeof mountSubscriptionConfirm>>) {
    const submit = wrapper.findAll('button').find(button => button.text().includes('payment.createOrder'))
    expect(submit).toBeDefined()
    await submit!.trigger('click')
    await flushPromises()
  }

  it('defaults active subscription renewal to restart and submits it', async () => {
    const wrapper = await mountSubscriptionConfirm({}, [activeSubscription()])
    createOrder.mockResolvedValue({})

    const selector = wrapper.get('[data-test="renewal-mode-selector"]')
    expect(selector.findAll('[role="radio"]')[0].attributes('aria-checked')).toBe('true')

    await submitSubscription(wrapper)
    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({ renewal_mode: 'restart' }))
  })

  it('allows extending the current term without restarting quota', async () => {
    const wrapper = await mountSubscriptionConfirm({}, [activeSubscription()])
    createOrder.mockResolvedValue({})

    const radios = wrapper.get('[data-test="renewal-mode-selector"]').findAll('[role="radio"]')
    await radios[1].trigger('click')
    await submitSubscription(wrapper)

    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({ renewal_mode: 'extend' }))
  })

  it('does not show renewal choices for a first subscription purchase', async () => {
    const wrapper = await mountSubscriptionConfirm()
    expect(wrapper.find('[data-test="renewal-mode-selector"]').exists()).toBe(false)
  })
})

describe('PaymentView recharge rate preview', () => {
  it('uses the selected payment method currency in both locale templates', async () => {
    translate.mockClear()
    routeState.path = '/purchase'
    routeState.query = {}
    getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture({
      balance_recharge_multiplier: 0.5,
      methods: {
        stripe: {
          ...checkoutInfoFixture().data.methods.wxpay,
          currency: 'USD',
        },
      },
    }))

    const wrapper = shallowMount(PaymentView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    wrapper.getComponent(AmountInput).vm.$emit('update:modelValue', 10)
    await flushPromises()

    expect(translate).toHaveBeenCalledWith('payment.rechargeRatePreviewSettlement', {
      currency: 'USD', amount: '0.50', settlement: 'USD',
    })
    appStoreState.setPublicSettings({ billing_settlement_currency: 'CNY' })
    await flushPromises()
    expect(translate).toHaveBeenCalledWith('payment.rechargeRatePreviewSettlement', {
      currency: 'USD', amount: '0.50', settlement: 'CNY',
    })
    expect(en.payment.rechargeRatePreviewSettlement).toBe('Current rate: 1 {currency} = {amount} {settlement}')
    expect(zh.payment.rechargeRatePreviewSettlement).toBe('当前倍率：1 {currency} = {amount} {settlement}')
    wrapper.unmount()
    appStoreState.setPublicSettings(undefined)
  })
})

describe('PaymentView subscription confirmation amounts', () => {
  it('shows converted CNY pay amount using the subscription rate, not the balance multiplier', async () => {
    const wrapper = await mountSubscriptionConfirm({
      checkout: {
        balance_recharge_multiplier: 0.14,
        subscription_usd_to_cny_rate: 7.15,
      },
      method: {
        currency: 'CNY',
      },
      plan: {
        price: 9.99,
        original_price: 12.99,
      },
    })

    const text = wrapper.text()
    const convertedPrice = formatPaymentAmount(71.43, 'CNY')
    const convertedOriginalPrice = formatPaymentAmount(92.88, 'CNY')

    expect(text).toContain(convertedPrice)
    expect(text).toContain(convertedOriginalPrice)
    expect(text).not.toContain(formatPaymentAmount(9.99, 'CNY'))
    // 换算必须使用订阅汇率（×7.15），而不是余额倍率（÷0.14 = 71.36）
    expect(text).not.toContain(formatPaymentAmount(71.36, 'CNY'))
    expect(wrapper.findAll('button').some(button => button.text().includes(convertedPrice))).toBe(true)
  })

  it('keeps plan price when the subscription rate is not configured or payment currency is not CNY', async () => {
    // opt-in 回归锁：即使余额倍率已配置，未配置订阅汇率时 CNY 订阅仍按 price 直付
    const cnyWrapper = await mountSubscriptionConfirm({
      checkout: {
        balance_recharge_multiplier: 0.14,
        subscription_usd_to_cny_rate: 0,
      },
      method: {
        currency: 'CNY',
      },
      plan: {
        price: 7.99,
      },
    })

    expect(cnyWrapper.text()).toContain(formatPaymentAmount(7.99, 'CNY'))
    expect(cnyWrapper.text()).not.toContain(formatPaymentAmount(57.07, 'CNY'))
    expect(cnyWrapper.text()).not.toContain(formatPaymentAmount(57.13, 'CNY'))

    const usdWrapper = await mountSubscriptionConfirm({
      checkout: {
        subscription_usd_to_cny_rate: 7.15,
      },
      method: {
        currency: 'USD',
      },
      plan: {
        price: 7.99,
        original_price: 9.99,
      },
    })

    expect(usdWrapper.text()).toContain(formatPaymentAmount(7.99, 'USD'))
    expect(usdWrapper.text()).toContain(formatPaymentAmount(9.99, 'USD'))
  })

  it('adds fee rate after CNY rate conversion to match backend pay_amount', async () => {
    const wrapper = await mountSubscriptionConfirm({
      checkout: {
        subscription_usd_to_cny_rate: 7.15,
        recharge_fee_rate: 2.5,
      },
      method: {
        currency: 'CNY',
      },
      plan: {
        price: 9.99,
      },
    })

    const text = wrapper.text()
    const convertedPrice = formatPaymentAmount(71.43, 'CNY')
    const fee = formatPaymentAmount(1.79, 'CNY')
    const total = formatPaymentAmount(73.22, 'CNY')

    expect(text).toContain(convertedPrice)
    expect(text).toContain(fee)
    expect(text).toContain(total)
    expect(wrapper.findAll('button').some(button => button.text().includes(total))).toBe(true)
  })
})

describe('PaymentView payment recovery', () => {
  beforeEach(() => {
    vi.useRealTimers()
    routeState.path = '/purchase'
    routeState.query = {}
    routerReplace.mockReset().mockResolvedValue(undefined)
    routerPush.mockReset().mockResolvedValue(undefined)
    routerResolve.mockClear()
    createOrder.mockReset()
    refreshUser.mockReset()
    fetchActiveSubscriptions.mockReset().mockResolvedValue(undefined)
    showError.mockReset()
    showInfo.mockReset()
    showWarning.mockReset()
    bridgeInvoke.mockReset()
    window.localStorage.clear()
    ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = undefined
  })

  it('restores a custom EasyPay method as the selected payment method', async () => {
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({
      methods: {
        wxpay: checkoutInfoFixture().data.methods.wxpay,
        ldc: {
          daily_limit: 0,
          daily_used: 0,
          daily_remaining: 0,
          single_min: 0,
          single_max: 0,
          fee_rate: 0,
          available: true,
          display_name: 'LDC Pay',
        },
      },
    }))
    window.localStorage.setItem(PAYMENT_RECOVERY_STORAGE_KEY, JSON.stringify({
      orderId: 888,
      amount: 66,
      qrCode: 'ldc-qr',
      expiresAt: '2099-01-01T00:10:00.000Z',
      paymentType: 'ldc',
      payUrl: 'https://pay.example.com/ldc',
      outTradeNo: 'sub2_ldc_888',
      clientSecret: '',
      intentId: '',
      currency: '',
      countryCode: '',
      paymentEnv: '',
      payAmount: 66,
      orderType: 'balance',
      paymentMode: 'popup',
      resumeToken: '',
      createdAt: Date.now(),
    }))

    const wrapper = shallowMount(PaymentView, {
      global: {
        stubs: {
          AppLayout: {
            template: '<div><slot /></div>',
          },
          PaymentStatusPanel: {
            template: '<button data-test="payment-done" @click="$emit(\'done\')" />',
          },
          PaymentMethodSelector: {
            props: ['selected'],
            template: '<div data-test="method-selector">{{ selected }}</div>',
          },
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()
    await wrapper.find('[data-test="payment-done"]').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-test="method-selector"]').text()).toBe('ldc')
  })
})

describe('PaymentView WeChat JSAPI flow', () => {
  beforeEach(() => {
    routeState.path = '/purchase'
    routeState.query = {
      wechat_resume: '1',
      wechat_resume_token: 'resume-token-123',
    }
    routerReplace.mockReset().mockResolvedValue(undefined)
    routerPush.mockReset().mockResolvedValue(undefined)
    routerResolve.mockClear()
    createOrder.mockReset()
    refreshUser.mockReset()
    fetchActiveSubscriptions.mockReset().mockResolvedValue(undefined)
    showError.mockReset()
    showInfo.mockReset()
    showWarning.mockReset()
    getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture())
    bridgeInvoke.mockReset()
    window.localStorage.clear()
    ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = {
      invoke: bridgeInvoke,
    }
  })

  it('resets payment state and redirects to /payment/result after JSAPI reports success', async () => {
    createOrder.mockResolvedValue(jsapiOrderFixture('resume-token-123'))
    bridgeInvoke.mockImplementation((_action, _payload, callback) => {
      callback({ err_msg: 'get_brand_wcpay_request:ok' })
    })

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(routerReplace).toHaveBeenCalledWith({ path: '/purchase', query: {} })
    expect(routerPush).toHaveBeenCalledWith({
      path: '/payment/result',
      query: {
        order_id: '123',
        out_trade_no: 'sub2_jsapi_123',
        resume_token: 'resume-token-123',
      },
    })
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBeNull()
  })

  it('resets payment state when JSAPI reports cancellation', async () => {
    createOrder.mockResolvedValue(jsapiOrderFixture('resume-token-cancel'))
    bridgeInvoke.mockImplementation((_action, _payload, callback) => {
      callback({ err_msg: 'get_brand_wcpay_request:cancel' })
    })

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(showInfo).toHaveBeenCalledWith('payment.qr.cancelled')
    expect(routerPush).not.toHaveBeenCalled()
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBeNull()
  })

  it('clears stale recovery state when JSAPI never becomes available', async () => {
    vi.useFakeTimers()
    createOrder.mockResolvedValue(jsapiOrderFixture('resume-token-missing-bridge'))
    ;(window as Window & { WeixinJSBridge?: { invoke: typeof bridgeInvoke } }).WeixinJSBridge = undefined

    const wrapper = shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })

    await flushPromises()
    await vi.advanceTimersByTimeAsync(4000)
    await flushPromises()
    await flushPromises()

    expect(showError).toHaveBeenCalledWith(
      'payment.errors.wechatJsapiUnavailable payment.errors.wechatOpenInWeChatHint',
    )
    expect(routerPush).not.toHaveBeenCalled()
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBeNull()
    expect(wrapper.html()).not.toContain('payment-status-panel-stub')
  })

  it('clears a stale recovery snapshot before handling wechat resume callback params', async () => {
    createOrder.mockRejectedValueOnce(new Error('resume failed'))
    window.localStorage.setItem(PAYMENT_RECOVERY_STORAGE_KEY, JSON.stringify({
      orderId: 999,
      amount: 66,
      qrCode: 'stale-qr',
      expiresAt: '2099-01-01T00:10:00.000Z',
      paymentType: 'alipay',
      payUrl: 'https://pay.example.com/stale',
      outTradeNo: 'stale-out-trade-no',
      clientSecret: '',
      intentId: '',
      currency: '',
      countryCode: '',
      paymentEnv: '',
      payAmount: 66,
      orderType: 'balance',
      paymentMode: 'popup',
      resumeToken: '',
      createdAt: Date.UTC(2099, 0, 1, 0, 0, 0),
    }))

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({
      wechat_resume_token: 'resume-token-123',
    }))
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toBeNull()
  })

  it('keeps subscription resume context for token-only WeChat callbacks', async () => {
    routeState.query = {
      wechat_resume: '1',
      wechat_resume_token: 'resume-subscription-7',
      payment_type: 'wxpay_direct',
      order_type: 'subscription',
      plan_id: '7',
    }
    getCheckoutInfo.mockResolvedValue(checkoutInfoWithPlansFixture())
    createOrder.mockResolvedValue(oauthOrderFixture())

    const originalLocation = window.location
    const locationState = {
      href: 'http://localhost/purchase',
      origin: 'http://localhost',
    }
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: locationState,
    })

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(routerReplace).toHaveBeenCalledWith({ path: '/purchase', query: {} })
    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({
      payment_type: 'wxpay',
      order_type: 'subscription',
      plan_id: 7,
      wechat_resume_token: 'resume-subscription-7',
    }))
    expect(locationState.href).toContain('/api/v1/auth/oauth/wechat/payment/start?')
    expect(new URL(locationState.href, 'http://localhost').searchParams.get('redirect')).toBe(
      '/purchase?from=wechat&payment_type=wxpay&order_type=subscription&plan_id=7&renewal_mode=restart',
    )

    Object.defineProperty(window, 'location', {
      configurable: true,
      value: originalLocation,
    })
  })

  it('falls back to QR flow when mobile WeChat payment is unavailable', async () => {
    routeState.query = {
      wechat_resume: '1',
      wechat_resume_token: 'resume-token-h5',
      payment_type: 'wxpay_direct',
    }
    createOrder
      .mockRejectedValueOnce({ reason: 'WECHAT_H5_NOT_AUTHORIZED' })
      .mockResolvedValueOnce({
        order_id: 778,
        amount: 88,
        pay_amount: 88,
        fee_rate: 0,
        expires_at: '2099-01-01T00:10:00.000Z',
        payment_type: 'wxpay',
        qr_code: 'weixin://wxpay/bizpayurl?pr=fallback-native',
        out_trade_no: 'sub2_qr_778',
      })

    shallowMount(PaymentView, {
      global: {
        stubs: {
          Teleport: true,
          Transition: false,
        },
      },
    })
    await flushPromises()
    await flushPromises()

    expect(createOrder).toHaveBeenNthCalledWith(1, expect.objectContaining({
      payment_type: 'wxpay',
      is_mobile: true,
      wechat_resume_token: 'resume-token-h5',
    }))
    expect(createOrder).toHaveBeenNthCalledWith(2, expect.objectContaining({
      payment_type: 'wxpay',
      is_mobile: false,
      payment_source: 'hosted_redirect',
    }))
    expect(showWarning).toHaveBeenCalledWith('payment.errors.mobilePaymentFallbackToQr')
    expect(showError).not.toHaveBeenCalled()
    expect(window.localStorage.getItem(PAYMENT_RECOVERY_STORAGE_KEY)).toContain('weixin://wxpay/bizpayurl?pr=fallback-native')
  })
})

describe('PaymentView subscription feature flag', () => {
  afterEach(() => {
    appStoreState.setPublicSettings(undefined)
  })

  function tabLabels(wrapper: Awaited<ReturnType<typeof mountSubscriptionPlanList>>) {
    return wrapper
      .findAll('button')
      .map((button) => button.text())
      .filter((text) => text === 'payment.tabTopUp' || text === 'payment.tabSubscribe')
  }

  it('shows the lottery notice only on the top-up tab before checkout', async () => {
    const wrapper = await mountSubscriptionPlanList(2)
    expect(wrapper.findComponent(LotteryRechargeNotice).exists()).toBe(false)
    await wrapper.findAll('button').find(button => button.text() === 'payment.tabTopUp')!.trigger('click')
    expect(wrapper.getComponent(LotteryRechargeNotice).props('source')).toBe('recharge')
    await wrapper.findAll('button').find(button => button.text() === 'payment.tabSubscribe')!.trigger('click')
    expect(wrapper.findComponent(LotteryRechargeNotice).exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps the notice visible with no online payment methods without enabling checkout', async () => {
    routeState.query = {}
    getCheckoutInfo.mockReset().mockResolvedValue(checkoutInfoFixture({ methods: {} }))
    const wrapper = shallowMount(PaymentView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' } } },
    })
    await flushPromises()
    expect(wrapper.getComponent(LotteryRechargeNotice).props('source')).toBe('recharge')
    expect(wrapper.text()).toContain('payment.notAvailable')
    expect(wrapper.findComponent(AmountInput).exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps the top-up / subscribe switcher when subscription_enabled is absent (opt-out default)', async () => {
    const wrapper = await mountSubscriptionPlanList(2)

    expect(tabLabels(wrapper)).toEqual(['payment.tabTopUp', 'payment.tabSubscribe'])
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(2)
  })

  it('drops the subscribe tab, hides the switcher and ignores ?tab=subscription when subscriptions are disabled', async () => {
    appStoreState.setPublicSettings({ subscription_enabled: false })
    const wrapper = await mountSubscriptionPlanList(2)

    expect(tabLabels(wrapper)).toEqual([])
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(0)
    expect(wrapper.text()).toContain('payment.rechargeAccount')
  })

  it('shows an unavailable notice instead of a doomed top-up form when balance recharge is disabled too', async () => {
    appStoreState.setPublicSettings({ subscription_enabled: false })
    const wrapper = await mountSubscriptionConfirm({ checkout: { balance_disabled: true } })

    expect(tabLabels(wrapper)).toEqual([])
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(0)
    expect(wrapper.text()).not.toContain('payment.confirmSubscription')
    expect(wrapper.text()).not.toContain('payment.rechargeAccount')
    expect(wrapper.text()).toContain('payment.billingUnavailable')
    wrapper.unmount()
  })

  it('falls back from the subscribe tab to top-up when the flag flips off after mount', async () => {
    const wrapper = await mountSubscriptionPlanList(2)
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(2)

    appStoreState.setPublicSettings({ subscription_enabled: false })
    await flushPromises()

    expect(tabLabels(wrapper)).toEqual([])
    expect(wrapper.findAllComponents(SubscriptionPlanCard)).toHaveLength(0)
    expect(wrapper.text()).toContain('payment.rechargeAccount')
    wrapper.unmount()
  })

  it('enters the subscribe tab when a subscription-only site turns subscriptions back on', async () => {
    appStoreState.setPublicSettings({ subscription_enabled: false })
    const wrapper = await mountSubscriptionConfirm({ checkout: { balance_disabled: true } })
    expect(wrapper.text()).toContain('payment.billingUnavailable')

    appStoreState.setPublicSettings({ subscription_enabled: true })
    await flushPromises()

    expect(wrapper.text()).not.toContain('payment.billingUnavailable')
    expect(wrapper.text()).not.toContain('payment.rechargeAccount')
    expect(wrapper.findAllComponents(SubscriptionPlanCard).length).toBeGreaterThan(0)
    wrapper.unmount()
  })
})


describe('PaymentView Liandong', () => {
  async function mountShop(faces: number[], feeRate = 0) {
    vi.useRealTimers()
    routeState.query = {}
    window.localStorage.clear()
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({ methods: {}, balance_recharge_multiplier: 2 }))
    liandongProducts.mockResolvedValueOnce({ data: {
      channel: 'WeixinNative', faces, display_name: 'WeChat Shop', prices: { 20: 1850 }, fee_rate: feeRate,
    } })
    const wrapper = shallowMount(PaymentView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, LiandongNative: false, Teleport: true,
    } } })
    await flushPromises()
    return wrapper
  }

  it('hides the channel when the catalog has no faces', async () => {
    const wrapper = await mountShop([])
    expect(wrapper.findComponent(PaymentMethodSelector).exists()).toBe(false)
    expect(wrapper.find('[data-testid="ld-native"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('excludes coupons when the customer pays the channel fee', async () => {
    const wrapper = await mountShop([20], 2)
    expect(wrapper.findComponent(RechargeCouponPicker).exists()).toBe(false)
    wrapper.unmount()
  })

  it('supports a standalone channel and requires a face before quoting in yuan', async () => {
    const wrapper = await mountShop([20])
    expect(wrapper.getComponent(PaymentMethodSelector).props('methods')).toContainEqual(
      expect.objectContaining({ type: 'liandong', display_name: 'WeChat Shop' }),
    )
    const input = wrapper.getComponent(AmountInput)
    expect(input.props('fixedOnly')).toBe(true)
    expect(input.props('amounts')).toEqual([20])
    const order = wrapper.get('[data-testid="ld-order"]')
    expect(order.attributes('disabled')).toBeDefined()
    expect(liandongOrder).not.toHaveBeenCalled()
    input.vm.$emit('update:modelValue', 20)
    await flushPromises()
    expect(order.attributes('disabled')).toBeUndefined()
    expect(order.text()).toContain('¥18.50')
    const picker = wrapper.getComponent(RechargeCouponPicker)
    expect(picker.props('amount')).toBe(10)
    expect(picker.props('method')).toBe('liandong')
    picker.vm.$emit('change', 7, null, true)
    await flushPromises()
    expect(order.attributes('disabled')).toBeDefined()
    picker.vm.$emit('change', 7, { pay_amount: 9 }, false)
    await flushPromises()
    expect(order.text()).toContain('¥9.00')
    wrapper.unmount()
  })
})

describe('PaymentView provider and method fees', () => {
  const baseMethod = checkoutInfoFixture().data.methods.wxpay

  async function mountRecharge(methods: CheckoutInfoResponse['methods'], extra: Partial<CheckoutInfoResponse> = {}) {
    vi.useRealTimers()
    routeState.path = '/purchase'
    routeState.query = {}
    appStoreState.setPublicSettings(undefined)
    window.localStorage.clear()
    getCheckoutInfo.mockResolvedValue(checkoutInfoFixture({ methods, recharge_fee_rate: 2, ...extra }))
    createOrder.mockReset().mockResolvedValue({})
    const wrapper = shallowMount(PaymentView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, Teleport: true, Transition: false,
    } } })
    await flushPromises()
    wrapper.findComponent(AmountInput).vm.$emit('update:modelValue', 100)
    await flushPromises()
    return wrapper
  }

  it('waives the full method fee at the threshold, and restores it below or on another network', async () => {
    const rates = { ...baseMethod, fee_rate: 3, fee_rate_min: 3, fee_rate_max: 4 }
    const wrapper = await mountRecharge({ alipay: rates, 'usdt.trc20': rates }, {
      recharge_fee_waiver_min: 100, usdt_recharge_fee_waiver_min: 200,
    })
    const banner = () => wrapper.get('[data-testid="waiver-threshold"]').text()
    expect(banner()).toContain('payment.waiverApplied')
    expect(wrapper.find('[data-testid="fee-range-hint"]').exists()).toBe(false)
    const options = () => wrapper.findComponent(PaymentMethodSelector).props('methods')
    expect(options().find(m => m.type === 'alipay')?.fee_rate_max).toBe(0)
    expect(options().find(m => m.type === 'usdt.trc20')?.fee_rate_max).toBe(4)
    wrapper.findComponent(AmountInput).vm.$emit('update:modelValue', 99.99)
    await flushPromises()
    expect(banner()).toContain('payment.waiverFrom')
    expect(wrapper.find('[data-testid="fee-range-hint"]').exists()).toBe(true)
    wrapper.findComponent(PaymentMethodSelector).vm.$emit('select', 'usdt.trc20')
    wrapper.findComponent(AmountInput).vm.$emit('update:modelValue', 200)
    await flushPromises()
    expect(banner()).toContain('payment.waiverApplied')
    expect(options().find(m => m.type === 'usdt.trc20')?.fee_rate_max).toBe(0)
    wrapper.unmount()
  })

  it('changes the fee with the selected method and keeps explicit zero free', async () => {
    const wrapper = await mountRecharge({
      alipay: { ...baseMethod, fee_rate: 0.6, fee_rate_min: 0.6, fee_rate_max: 0.6 },
      wxpay: { ...baseMethod, fee_rate: 0, fee_rate_min: 0, fee_rate_max: 0 },
    })
    expect(wrapper.text()).toContain(formatPaymentAmount(100.6, 'CNY'))
    wrapper.findComponent(PaymentMethodSelector).vm.$emit('select', 'wxpay')
    await flushPromises()
    expect(wrapper.text()).not.toContain(formatPaymentAmount(102, 'CNY'))
    expect(wrapper.text()).not.toContain(formatPaymentAmount(100.6, 'CNY'))
    const submit = wrapper.findAll('button').find(b => b.text().includes('payment.createOrder'))!
    expect(submit.text()).toContain(formatPaymentAmount(100, 'CNY'))
  })

  it('shows a payable range instead of quoting the cheapest provider as a fixed price', async () => {
    const wrapper = await mountRecharge({ alipay: { ...baseMethod, fee_rate: 0.6, fee_rate_min: 0.6, fee_rate_max: 3 } })
    expect(wrapper.text()).toContain(`${formatPaymentAmount(100.6, 'CNY')} – ${formatPaymentAmount(103, 'CNY')}`)
    expect(wrapper.find('[data-testid="fee-range-hint"]').exists()).toBe(true)
  })

  it('selects a Stripe subtype before creating an order without changing its provider route', async () => {
    const wrapper = await mountRecharge({ stripe: { ...baseMethod, currency: 'USD', fee_rate: 1, fee_rate_min: 1, fee_rate_max: 3,
      sub_methods: {
        card: { fee_rate: 3, fee_rate_min: 3, fee_rate_max: 3 },
        wxpay: { fee_rate: 1, fee_rate_min: 1, fee_rate_max: 1 },
      },
    } })
    expect(wrapper.text()).toContain(formatPaymentAmount(103, 'USD'))
    wrapper.findComponent(StripeSubtypeSelector).vm.$emit('update:modelValue', 'wxpay')
    await flushPromises()
    expect(wrapper.text()).toContain(formatPaymentAmount(101, 'USD'))
    const submit = wrapper.findAll('button').find(b => b.text().includes('payment.createOrder'))!
    await submit.trigger('click')
    await flushPromises()
    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({ payment_type: 'stripe', payment_subtype: 'wxpay', amount: 100 }))
  })

  it('uses each subscription method fee when checking its payable limit', async () => {
    const wrapper = await mountSubscriptionConfirm({
      checkout: { recharge_fee_rate: 2, recharge_fee_waiver_min: 1, methods: {
        alipay: { ...baseMethod, single_max: 101, fee_rate: 3, fee_rate_min: 3, fee_rate_max: 3 },
        wxpay: { ...baseMethod, single_max: 101, fee_rate: 0, fee_rate_min: 0, fee_rate_max: 0 },
      } },
      plan: { price: 100 },
    })
    const methods = wrapper.findComponent(PaymentMethodSelector).props('methods')
    expect(methods.find(m => m.type === 'alipay')?.available).toBe(false)
    expect(methods.find(m => m.type === 'wxpay')?.available).toBe(true)
  })

  it('blocks an amount with excess decimals after switching the payment currency', async () => {
    const wrapper = await mountRecharge({
      alipay: { ...baseMethod, currency: 'CNY' },
      wxpay: { ...baseMethod, currency: 'JPY' },
    })
    wrapper.findComponent(AmountInput).vm.$emit('update:modelValue', 100.5)
    await flushPromises()
    wrapper.findComponent(PaymentMethodSelector).vm.$emit('select', 'wxpay')
    await flushPromises()
    expect(wrapper.text()).toContain('payment.amountPrecision')
    const submit = wrapper.findAll('button').find(b => b.text().includes('payment.createOrder'))!
    expect(submit.attributes('disabled')).toBeDefined()
    await submit.trigger('click')
    await flushPromises()
    expect(createOrder).not.toHaveBeenCalled()
  })

  it('keeps Stripe selected when another subtype fits the limit so the user can choose it', async () => {
    const wrapper = await mountRecharge({
      alipay: { ...baseMethod, single_max: 100, fee_rate: 0, fee_rate_min: 0, fee_rate_max: 0 },
      stripe: { ...baseMethod, single_max: 100, fee_rate: 0, fee_rate_min: 0, fee_rate_max: 10,
        sub_methods: {
          card: { fee_rate: 10, fee_rate_min: 10, fee_rate_max: 10 },
          alipay: { fee_rate: 0, fee_rate_min: 0, fee_rate_max: 0 },
        },
      },
    })
    const selector = wrapper.findComponent(PaymentMethodSelector)
    expect(selector.props('methods').find(m => m.type === 'stripe')?.available).toBe(true)
    selector.vm.$emit('select', 'stripe')
    await flushPromises()
    expect(selector.props('selected')).toBe('stripe')
    const submit = wrapper.findAll('button').find(b => b.text().includes('payment.createOrder'))!
    expect(submit.attributes('disabled')).toBeDefined()
    wrapper.findComponent(StripeSubtypeSelector).vm.$emit('update:modelValue', 'alipay')
    await flushPromises()
    expect(submit.attributes('disabled')).toBeUndefined()
    await submit.trigger('click')
    await flushPromises()
    expect(createOrder).toHaveBeenCalledWith(expect.objectContaining({ payment_type: 'stripe', payment_subtype: 'alipay' }))
  })
})
