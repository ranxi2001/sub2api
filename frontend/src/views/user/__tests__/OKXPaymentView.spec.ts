import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import OKXPaymentView from '../OKXPaymentView.vue'


const mocks = vi.hoisted(() => ({ getOrder: vi.fn(), verifyOrder: vi.fn() }))
vi.mock('@/api/payment', () => ({ paymentAPI: mocks }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: { order_id: '42' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const makeOrder = (status = 'PENDING') => ({
  id: 42, out_trade_no: 'sub2_okx_42', status, amount: 10, payment_type: 'okx_pay',
  expires_at: new Date(Date.now() + 60_000).toISOString(),
  okx_pay: { receiver_id: '123456', exact_amount: '10.00', reference:'S2fixture' }
})
let wrapper: ReturnType<typeof mount> | undefined
const open = () => { wrapper = mount(OKXPaymentView, { global: { stubs: { RouterLink: { props: ['to'], template: '<a :data-route="to.name"><slot /></a>' } } } }); return wrapper }
beforeEach(() => { vi.useFakeTimers(); vi.resetAllMocks(); mocks.getOrder.mockResolvedValue({ data: makeOrder() }) })
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.useRealTimers() })

describe('OKX payment', () => {
  it('displays two decimals and stops polling after crediting', async () => {
    const view = open(); await flushPromises()
    expect(view.get('[data-testid="okx-exact-amount"]').text()).toContain('10.00')
    expect(view.text()).toContain('123456')
    expect(view.get('[data-route="PurchaseSubscription"]').exists()).toBe(true)
    expect(view.text()).not.toContain('exchangeRate')
    expect(view.text()).not.toContain('1 USDT =')
    mocks.verifyOrder.mockResolvedValue({ data: makeOrder('COMPLETED') })
    await vi.advanceTimersByTimeAsync(10_000); await flushPromises()
    expect(mocks.verifyOrder).toHaveBeenCalledWith('sub2_okx_42')
    expect(view.text()).toContain('payment.okxPay.success')
    expect(view.get('[data-route="Dashboard"]').exists()).toBe(true)
    expect(view.find('[data-testid="okx-exact-amount"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(mocks.verifyOrder).toHaveBeenCalledTimes(1)
  })
  it('hides payment instructions at expiry but still checks delayed receipts', async () => {
    const order = makeOrder(); order.expires_at = new Date(Date.now() + 5000).toISOString()
    mocks.getOrder.mockResolvedValue({ data: order }); mocks.verifyOrder.mockResolvedValue({ data: order })
    const view = open(); await flushPromises(); await vi.advanceTimersByTimeAsync(10_000)
    expect(view.text()).toContain('payment.okxPay.expired')
    expect(view.find('[data-testid="okx-exact-amount"]').exists()).toBe(false)
    expect(mocks.verifyOrder).toHaveBeenCalledOnce()
  })
  it.each(['CANCELLED', 'FAILED', 'REFUNDED'])('does not invite payment for %s orders', async (status) => {
    mocks.getOrder.mockResolvedValue({ data: makeOrder(status) })
    const view = open(); await flushPromises()
    expect(view.text()).toContain(`payment.status.${status.toLowerCase()}`)
    expect(view.find('[data-testid="okx-exact-amount"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(30_000); expect(mocks.verifyOrder).not.toHaveBeenCalled()
  })
  it('rejects an amount exceeding two decimals', async () => {
    const order = makeOrder(); order.okx_pay.exact_amount = '10.001'; mocks.getOrder.mockResolvedValue({ data: order })
    const view = open(); await flushPromises()
    expect(view.find('[data-testid="okx-exact-amount"]').exists()).toBe(false)
    expect(view.text()).toContain('payment.okxPay.invalid')
  })
  it('does not start polling if the page is left before loading completes', async () => {
    let resolve!: (value: unknown) => void
    mocks.getOrder.mockReturnValue(new Promise(r => { resolve = r }))
    open(); wrapper?.unmount(); wrapper = undefined
    resolve({ data: makeOrder() }); await flushPromises(); await vi.advanceTimersByTimeAsync(30_000)
    expect(mocks.verifyOrder).not.toHaveBeenCalled()
  })
  it('retains the order and retries after a failed status check', async () => {
    mocks.verifyOrder.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({ data: makeOrder('COMPLETED') })
    const view = open(); await flushPromises(); await vi.advanceTimersByTimeAsync(10_000)
    expect(view.text()).toContain('payment.okxPay.error')
    await vi.advanceTimersByTimeAsync(10_000)
    expect(view.text()).toContain('payment.okxPay.success')
    expect(view.get('[data-route="Dashboard"]').exists()).toBe(true)
  })
})
