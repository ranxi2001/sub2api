import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import CatfkRechargeView from '../CatfkRechargeView.vue'

const api = vi.hoisted(() => ({ products: vi.fn(), create: vi.fn(), check: vi.fn(), checkout: vi.fn() }))
const refreshUser = vi.hoisted(() => vi.fn())
const renderQR = vi.hoisted(() => vi.fn())
vi.mock('@/api/catfk', () => ({ catfk: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 42 }, refreshUser }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, args?: { amount?: string }) => args?.amount || key }) }))
vi.mock('qrcode', () => ({ default: { toDataURL: renderQR } }))

let view: ReturnType<typeof mount>
async function open() {
  view = mount(CatfkRechargeView)
  await flushPromises()
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.resetAllMocks()
  sessionStorage.clear()
  refreshUser.mockResolvedValue({})
  renderQR.mockResolvedValue('data:image/png;base64,fixture')
  api.products.mockResolvedValue([
    { goods_key: 'key', name: 'Card', price: 9.9, minimum: 2, stock: 3 },
    { goods_key: 'sold', name: 'Sold', price: 1, minimum: 1, stock: 0 },
  ])
  api.create.mockResolvedValue({ trade_no: 'trade', total_amount: 19.8, payurl: 'https://pay.example.org', qrcode: 'https://qr.alipay.com/fixture' })
  api.check.mockResolvedValue({ status: 'pending' })
  api.checkout.mockImplementation(async (trade_no: string) => ({ trade_no, total_amount: 19.8, payurl: 'https://pay.example.org' }))
})

afterEach(() => {
  view.unmount()
  sessionStorage.clear()
  vi.useRealTimers()
})

describe('Catfk top-up', () => {
  it('enforces stock and minimum, shows checkout, and credits once after payment', async () => {
    await open()
    const [buy, sold] = view.findAll('article button')
    expect(sold.attributes('disabled')).toBeDefined()
    expect(buy.text()).toContain('19.80')
    const input = view.get('article input')
    for (const quantity of ['1', '2.5', '4', '']) {
      await input.setValue(quantity)
      expect(buy.attributes('disabled')).toBeDefined()
    }
    await input.setValue('2')
    await buy.trigger('click')
    await flushPromises()
    expect(api.create).toHaveBeenCalledWith('key', 2)
    expect(renderQR).toHaveBeenCalledWith('https://qr.alipay.com/fixture', { width: 232 })
    expect(api.checkout).not.toHaveBeenCalled()
    expect(view.get('img').attributes('src')).toContain('data:image/png')
    expect(view.get('a').attributes('href')).toBe('https://pay.example.org')
    expect(sessionStorage.getItem('catfk:trade:42')).toBe('trade')
    api.check.mockResolvedValueOnce({ status: 'paid' }).mockResolvedValueOnce({ status: 'redeemed', amount: 15 })
    await vi.advanceTimersByTimeAsync(3000)
    expect(api.check.mock.calls).toEqual([['trade', false], ['trade', false], ['trade', true]])
    expect(view.text()).toContain('$15.0000')
    expect(view.find('a').exists()).toBe(false)
    expect(sessionStorage.getItem('catfk:trade:42')).toBeNull()
    await vi.advanceTimersByTimeAsync(60000)
    expect(refreshUser).toHaveBeenCalledTimes(1)
    expect(api.check).toHaveBeenCalledTimes(3)
  })

  it('keeps the same order and checkout link when the cashier supplies no QR code', async () => {
    api.create.mockResolvedValue({ trade_no: 'trade', total_amount: 19.8, payurl: 'https://pay.example.org' })
    await open()
    await view.get('article button').trigger('click')
    await flushPromises()
    expect(renderQR).not.toHaveBeenCalled()
    expect(view.find('img').exists()).toBe(false)
    expect(view.get('a').attributes('href')).toBe('https://pay.example.org')
    expect(api.check).toHaveBeenCalledWith('trade', false)
    expect(api.create).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(9000)
    expect(api.checkout.mock.calls).toEqual([['trade']])
    api.checkout.mockResolvedValueOnce({ trade_no: 'trade', total_amount: 19.8, payurl: 'https://pay.example.org', qrcode: 'https://qr.alipay.com/retry' })
    await view.get('div.space-y-2.text-sm button').trigger('click')
    await flushPromises()
    expect(renderQR).toHaveBeenCalledWith('https://qr.alipay.com/retry', { width: 232 })
    expect(api.create).toHaveBeenCalledTimes(1)
  })

  it('restores checkout details for the saved pending order without purchasing again', async () => {
    sessionStorage.setItem('catfk:trade:42', 'restored')
    api.checkout.mockResolvedValueOnce({ trade_no: 'restored', total_amount: 10.18, payurl: 'https://pay.example.org', qrcode: 'https://qr.alipay.com/restored' })
    await open()
    expect(api.checkout.mock.calls).toEqual([['restored']])
    expect(view.text()).toContain('10.18')
    expect(view.get('img').attributes('src')).toContain('data:image/png')
    expect(view.get('a').attributes('href')).toBe('https://pay.example.org')
    expect(api.create).not.toHaveBeenCalled()
  })

  it('restores only the current account order and retries delivery without creating another order', async () => {
    sessionStorage.setItem('catfk:trade:42', 'restored')
    sessionStorage.setItem('catfk:trade:43', 'other')
    api.check.mockResolvedValueOnce({ status: 'paid' }).mockRejectedValueOnce(new Error('delivering'))
    await open()
    expect(view.text()).toContain('billing.catfk.checkError')
    expect(api.check).toHaveBeenLastCalledWith('restored', true)
    api.check.mockResolvedValueOnce({ status: 'redeemed', amount: 10 })
    await vi.advanceTimersByTimeAsync(10000)
    expect(api.check).toHaveBeenLastCalledWith('restored', true)
    expect(sessionStorage.getItem('catfk:trade:43')).toBe('other')
    expect(api.create).not.toHaveBeenCalled()
    expect(view.text()).toContain('$10.0000')
  })

  it('supports manual lookup, pause and resume, and cancels timers on unmount', async () => {
    await open()
    await view.get('form input').setValue('manual-order')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.check).toHaveBeenCalledWith('manual-order', false)
    await view.findAll('section button').find(button => button.text() === 'billing.catfk.stop')!.trigger('click')
    await vi.advanceTimersByTimeAsync(30000)
    expect(api.check).toHaveBeenCalledTimes(1)
    await view.findAll('section button').find(button => button.text() === 'billing.catfk.retry')!.trigger('click')
    await flushPromises()
    view.unmount()
    await vi.advanceTimersByTimeAsync(30000)
    expect(api.check).toHaveBeenCalledTimes(2)
  })
})
