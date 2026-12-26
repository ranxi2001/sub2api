import { onBeforeUnmount, reactive } from 'vue'
import QRCode from 'qrcode'
import { paymentAPI, type LiandongCatalog, type LiandongReadiness } from '@/api/payment'

interface PendingOrder {
  trade: string
  total: number
}

const validTrade = /^[A-Za-z0-9_-]{1,128}$/
async function renderQR(raw: string) {
  if (!/^weixin:\/\/wxpay\/bizpayurl\?pr=[A-Za-z0-9_-]{4,180}$/.test(raw)) throw new Error('Invalid QR')
  return QRCode.toDataURL(raw, { width: 448, margin: 4 })
}

export function useLiandong(refresh: () => Promise<unknown>) {
  const state = reactive({
    catalog: undefined as LiandongCatalog | undefined,
    readiness: 'checking' as LiandongReadiness | 'checking',
    pending: undefined as PendingOrder | undefined,
    busy: false,
    qr: '',
    paid: false,
    status: '',
    credited: 0,
  })
  let disposed = false
  let key = ''
  let timer: ReturnType<typeof setTimeout> | undefined
  let deadline = 0
  function persist() {
    if (!key) return
    try {
      if (state.pending) sessionStorage.setItem(key, JSON.stringify(state.pending))
      else sessionStorage.removeItem(key)
    } catch { /* Storage may be disabled. */ }
  }

  async function load(userId?: number) {
    if (userId) {
      key = 'liandong:pending:' + userId
      try {
        const order = JSON.parse(sessionStorage.getItem(key) || 'null')
        if (typeof order?.trade === 'string' && validTrade.test(order.trade) && Number.isFinite(order.total) && order.total > 0) {
          state.pending = { trade: order.trade, total: order.total }
          deadline = Date.now() + 600000
          void check()
        }
      } catch { /* Ignore malformed orders. */ }
    }
    await reload()
  }

  async function reload() {
    try {
      const { data } = await paymentAPI.liandongProducts()
      if (!disposed) state.catalog = data?.channel === 'WeixinNative' && data.faces?.length ? data : undefined
    } catch {
      state.catalog = undefined
    }
  }

  async function probe() {
    state.readiness = 'checking'
    try {
      const { data } = await paymentAPI.liandongReadiness()
      if (!disposed) state.readiness = data.status
    } catch {
      state.readiness = 'failed'
    }
  }

  function schedule() {
    clearTimeout(timer)
    if (disposed || !state.pending) return
    if (Date.now() < deadline) timer = setTimeout(() => check(), 2500)
    else {
      state.qr = ''
      state.status = 'checkFailed'
    }
  }

  async function start(face: number, total: number, couponId = 0) {
    if (disposed || state.busy || state.pending || state.readiness !== 'ready' ||
        !state.catalog?.faces.includes(face) || !Number.isFinite(total) || total <= 0) return
    state.busy = true
    state.status = ''
    try {
      const { data } = await paymentAPI.liandongOrder(face, total, couponId)
      if (typeof data.trade_no !== 'string' || !validTrade.test(data.trade_no) || data.total_amount !== total) throw new Error('Invalid order')
      state.pending = { trade: data.trade_no, total }
      persist()
      deadline = Date.now() + 600000
      state.qr = await renderQR(data.qrcode)
      state.status = 'scan'
    } catch {
      state.status = 'orderFailed'
    } finally {
      state.busy = false
      schedule()
    }
  }

  async function check(cancel = false) {
    if (disposed || !state.pending || state.busy || (cancel && state.paid)) return
    state.busy = true
    clearTimeout(timer)
    const { trade } = state.pending
    try {
      const { data } = await (cancel ? paymentAPI.liandongCancel(trade) : paymentAPI.liandongCheck(trade))
      if (disposed) return
      if (data.status === 'pending' && !state.paid) {
        if (data.native_qr) state.qr = await renderQR(data.native_qr)
        state.status = state.qr ? 'scan' : 'checkFailed'
        return
      }
      state.qr = ''
      if (data.status === 'paid' || data.status === 'pending') {
        state.paid = true
        state.status = 'paid'
        return
      }
      if (data.status !== 'closed' && data.status !== 'redeemed') throw new Error('Unknown payment status')
      state.pending = undefined
      persist()
      state.paid = false
      state.status = data.status
      if (data.status === 'redeemed') {
        state.credited = data.amount
        await refresh().catch(() => {})
      }
    } catch {
      state.qr = ''
      state.status = 'checkFailed'
    } finally {
      state.busy = false
      schedule()
    }
  }

  onBeforeUnmount(() => { disposed = true; clearTimeout(timer) })
  return { state, load, reload, probe, start, check }
}
