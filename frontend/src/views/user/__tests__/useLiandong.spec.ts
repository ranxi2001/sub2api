import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { useLiandong } from '../useLiandong'

const api = vi.hoisted(() => ({
  liandongProducts: vi.fn(), liandongReadiness: vi.fn(), liandongOrder: vi.fn(),
  liandongCheck: vi.fn(), liandongCancel: vi.fn(),
}))
vi.mock('@/api/payment', () => ({ paymentAPI: api }))
vi.mock('qrcode', () => ({ default: { toDataURL: vi.fn(async () => 'image') } }))
const refresh = vi.fn(async () => {})
const qr = 'weixin://wxpay/bizpayurl?pr=abc123'
let dispose: () => void

async function setupCheckout() {
  let checkout!: ReturnType<typeof useLiandong>
  const wrapper = mount({ setup() { checkout = useLiandong(refresh); return () => null } })
  dispose = () => wrapper.unmount()
  await checkout.load(42)
  await checkout.probe()
  return checkout
}

beforeEach(() => {
  vi.clearAllMocks()
  sessionStorage.clear()
  vi.useFakeTimers()
  api.liandongProducts.mockResolvedValue({ data: { channel: 'WeixinNative', faces: [20] } })
  api.liandongReadiness.mockResolvedValue({ data: { status: 'ready' } })
  api.liandongOrder.mockResolvedValue({ data: { trade_no: 'trade', total_amount: 18, qrcode: qr } })
})
afterEach(() => { dispose(); vi.useRealTimers() })

describe('useLiandong', () => {
  it.each(['disabled', 'unconfigured', 'proxy_error', 'auth_expired', 'challenge', 'offline', 'failed'])('blocks %s', async status => {
    api.liandongReadiness.mockResolvedValue({ data: { status } })
    const checkout = await setupCheckout()
    await checkout.start(20, 18)
    expect(checkout.state.readiness).toBe(status)
    expect(api.liandongOrder).not.toHaveBeenCalled()
  })

  it('blocks unsupported faces and duplicate orders and waits for redemption', async () => {
    const { state, start, check } = await setupCheckout()
    await start(0, 18)
    await start(10, 18)
    expect(api.liandongOrder).not.toHaveBeenCalled()
    await start(20, 18, 7)
    await start(20, 18, 7)
    expect(api.liandongOrder).toHaveBeenCalledTimes(1)
    expect(api.liandongOrder).toHaveBeenCalledWith(20, 18, 7)
    expect(state.qr).toBe('image')
    api.liandongCancel.mockResolvedValue({ data: { status: 'paid' } })
    await check(true)
    await check(true)
    expect(api.liandongCancel).toHaveBeenCalledTimes(1)
    expect(state.qr).toBe('')
    expect(refresh).not.toHaveBeenCalled()
    api.liandongCheck.mockResolvedValue({ data: { status: 'redeemed', amount: 21 } })
    await vi.advanceTimersByTimeAsync(2500)
    expect(state.credited).toBe(21)
    expect(refresh).toHaveBeenCalledTimes(1)
    expect(sessionStorage.getItem('liandong:pending:42')).toBeNull()
    await vi.advanceTimersByTimeAsync(10000)
    expect(api.liandongCheck).toHaveBeenCalledTimes(1)
  })

  it('restores only the order reference and total, then closes it', async () => {
    sessionStorage.setItem('liandong:pending:42', JSON.stringify({ trade: 'old', total: 20 }))
    api.liandongCheck.mockResolvedValue({ data: { status: 'pending', native_qr: qr } })
    const { state, check } = await setupCheckout()
    expect(state.qr).toBe('image')
    api.liandongCancel.mockResolvedValue({ data: { status: 'closed' } })
    await check(true)
    expect(state.pending).toBeUndefined()
    expect(state.qr).toBe('')
    expect(refresh).not.toHaveBeenCalled()
  })

  it('never renders mismatched totals or non-WeChat QR codes', async () => {
    const { start, state } = await setupCheckout()
    await start(20, 19)
    expect(state.qr).toBe('')
    api.liandongOrder.mockResolvedValue({ data: { trade_no: 'trade', total_amount: 18, qrcode: 'https://example.com' } })
    await start(20, 18)
    expect(state.qr).toBe('')
    expect(state.status).toBe('orderFailed')
  })
})
