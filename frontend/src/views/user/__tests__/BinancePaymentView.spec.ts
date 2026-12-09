import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import BinancePaymentView from '../BinancePaymentView.vue'
import QRCode from 'qrcode'
import { RouterLinkStub } from '@vue/test-utils'

vi.mock('qrcode', () => ({ default: { toDataURL: vi.fn(async () => 'data:image/png;base64,fixture') } }))

const mocks = vi.hoisted(() => ({ getOrder: vi.fn(), verifyOrder: vi.fn(), claimBinanceOrder: vi.fn() }))
vi.mock('@/api/payment', () => ({ paymentAPI: mocks }))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: { order_id: '42' } }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const makeOrder = (status = 'PENDING') => ({
  id: 42, out_trade_no: 'sub2_binance_42', status, amount: 10, payment_type: 'binance_pay',
  expires_at: new Date(Date.now() + 60_000).toISOString(),
  binance_pay: { receiver_id: '123456', exact_amount: '10.00', reference:'S2fixture', receive_link: 'https://app.binance.com/uni-qr/fixture' }
})
let wrapper: ReturnType<typeof mount> | undefined
const open = () => { wrapper = mount(BinancePaymentView, { global: { stubs: { RouterLink: RouterLinkStub } } }); return wrapper }
beforeEach(() => { vi.useFakeTimers(); vi.resetAllMocks(); vi.mocked(QRCode.toDataURL).mockResolvedValue('data:image/png;base64,fixture'); mocks.getOrder.mockResolvedValue({ data: makeOrder() }) })
afterEach(() => { wrapper?.unmount(); wrapper = undefined; vi.useRealTimers() })

describe('Binance payment', () => {
  it.each(['PENDING', 'COMPLETED', 'EXPIRED'])('returns to recharge without the missing /payment route for %s', async (status) => {
    mocks.getOrder.mockResolvedValue({ data: makeOrder(status) })
    const view = open(); await flushPromises()
    const links = view.findAllComponents(RouterLinkStub)
    expect(links[0].props('to')).toEqual({ name: 'PurchaseSubscription' })
    expect(view.find('[data-testid="binance-back-to-dashboard"]').exists()).toBe(status === 'COMPLETED')
    if (status === 'COMPLETED') expect(links[1].props('to')).toEqual({ name: 'Dashboard' })
  })
  it('displays two decimals and stops polling after crediting', async () => {
    const view = open(); await flushPromises()
    expect(view.get('[data-testid="binance-exact-amount"]').text()).toContain('10.00')
    expect(view.text()).toContain('123456')
    expect(view.find('[data-testid="binance-receive-qr"]').exists()).toBe(true)
    expect(view.find('a[target="_blank"]').attributes('href')).toBe('https://app.binance.com/uni-qr/fixture')
    expect(view.text()).not.toContain('exchangeRate')
    expect(view.text()).not.toContain('1 USDT =')
    mocks.verifyOrder.mockResolvedValue({ data: makeOrder('COMPLETED') })
    await vi.advanceTimersByTimeAsync(10_000); await flushPromises()
    expect(mocks.verifyOrder).toHaveBeenCalledWith('sub2_binance_42')
    expect(view.text()).toContain('payment.binancePay.success')
    expect(view.find('[data-testid="binance-exact-amount"]').exists()).toBe(false)
    expect(view.find('[data-testid="binance-receive-qr"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(mocks.verifyOrder).toHaveBeenCalledTimes(1)
  })
  it('verifies a pasted Binance order ID for the current order', async () => {
    mocks.claimBinanceOrder.mockResolvedValue({ data: makeOrder('COMPLETED') })
    const view = open(); await flushPromises()
    await view.get('input[inputmode="numeric"]').setValue('123456789012345678')
    await view.get('details button').trigger('click'); await flushPromises()
    expect(mocks.claimBinanceOrder).toHaveBeenCalledWith(42, '123456789012345678')
    expect(view.text()).toContain('payment.binancePay.success')
  })
  it('hides payment instructions at expiry but still checks delayed receipts', async () => {
    const order = makeOrder(); order.expires_at = new Date(Date.now() + 5000).toISOString()
    mocks.getOrder.mockResolvedValue({ data: order }); mocks.verifyOrder.mockResolvedValue({ data: order })
    const view = open(); await flushPromises(); await vi.advanceTimersByTimeAsync(10_000)
    expect(view.text()).toContain('payment.binancePay.expired')
    expect(view.find('[data-testid="binance-exact-amount"]').exists()).toBe(false)
    expect(view.find('[data-testid="binance-receive-qr"]').exists()).toBe(false)
    expect(mocks.verifyOrder).toHaveBeenCalledOnce()
  })
  it.each(['CANCELLED', 'FAILED', 'REFUNDED'])('does not invite payment for %s orders', async (status) => {
    mocks.getOrder.mockResolvedValue({ data: makeOrder(status) })
    const view = open(); await flushPromises()
    expect(view.text()).toContain(`payment.status.${status.toLowerCase()}`)
    expect(view.find('[data-testid="binance-exact-amount"]').exists()).toBe(false)
    expect(view.find('[data-testid="binance-receive-qr"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(30_000); expect(mocks.verifyOrder).not.toHaveBeenCalled()
  })
  it('rejects an amount exceeding two decimals', async () => {
    const order = makeOrder(); order.binance_pay.exact_amount = '10.001'; mocks.getOrder.mockResolvedValue({ data: order })
    const view = open(); await flushPromises()
    expect(view.find('[data-testid="binance-exact-amount"]').exists()).toBe(false)
    expect(view.find('[data-testid="binance-receive-qr"]').exists()).toBe(false)
    expect(view.text()).toContain('payment.binancePay.invalid')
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
    expect(view.text()).toContain('payment.binancePay.error')
    await vi.advanceTimersByTimeAsync(10_000)
    expect(view.text()).toContain('payment.binancePay.success')
  })
})
