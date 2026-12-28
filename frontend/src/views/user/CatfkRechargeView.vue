<template>
  <AppLayout>
    <div class="mx-auto max-w-5xl space-y-6 py-2 text-gray-900 dark:text-white sm:py-5">
      <header class="space-y-2">
        <h1 class="text-2xl font-semibold tracking-tight">{{ t('billing.catfk.title') }}</h1>
        <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('billing.catfk.hint') }}</p>
      </header>

      <section v-if="trade" class="card mx-auto max-w-lg space-y-5 p-6 text-center">
        <div class="space-y-1">
          <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('billing.catfk.order') }}</p>
          <p class="break-all font-mono text-sm">{{ trade }}</p>
        </div>
        <p v-if="credited !== null" role="status" class="rounded-xl bg-green-50 p-4 text-lg font-semibold text-green-700 dark:bg-green-950 dark:text-green-200">
          {{ t('billing.catfk.success', { amount: `$${credited.toFixed(4)}` }) }}
        </p>
        <template v-else>
          <template v-if="payment && !paid && payment.total_amount > 0">
            <p class="text-3xl font-bold tabular-nums">¥{{ payment.total_amount.toFixed(2) }}</p>
            <div v-if="qrImage" class="space-y-2 text-sm">
              <img :src="qrImage" :alt="t('billing.catfk.scan')" width="232" height="232" class="mx-auto rounded-xl" />
              <p>{{ t('billing.catfk.scan') }}</p>
            </div>
            <a v-if="payment.payurl" class="btn btn-primary w-full" :href="payment.payurl" target="_blank" rel="noopener noreferrer">
              {{ t('billing.catfk.open') }}
            </a>
          </template>
          <p v-if="!paid && checkoutLoading" role="status" class="text-sm text-gray-500">{{ t('billing.catfk.qrLoading') }}</p>
          <div v-else-if="!paid && qrFailed" class="space-y-2 text-sm">
            <p role="alert">{{ t('billing.catfk.qrUnavailable') }}</p>
            <button class="btn btn-secondary" @click="loadCheckout">{{ t('billing.catfk.qrRetry') }}</button>
          </div>
          <p role="status" class="text-sm text-gray-600 dark:text-gray-300">
            {{ t(paid ? 'billing.catfk.paid' : payment?.total_amount === 0 ? 'billing.catfk.confirming' : 'billing.catfk.waiting') }}
          </p>
          <p v-if="checkError || paused" role="alert" class="text-sm text-amber-700 dark:text-amber-300">
            {{ t(checkError ? 'billing.catfk.checkError' : 'billing.catfk.paused') }}
          </p>
          <div class="flex flex-wrap justify-center gap-3">
            <button class="btn btn-secondary" :disabled="checking" @click="resume">{{ t('billing.catfk.retry') }}</button>
            <button v-if="!paused" class="btn btn-secondary" @click="pause">{{ t('billing.catfk.stop') }}</button>
          </div>
        </template>
        <button v-if="credited !== null || paused" class="btn btn-secondary" :disabled="checking" @click="backToShop">{{ t('common.back') }}</button>
      </section>

      <template v-else>
        <p v-if="loading" role="status">{{ t('common.loading') }}</p>
        <div v-else-if="!products.length" class="card space-y-4 p-6 text-center">
          <p role="status">{{ t(loadError ? 'billing.catfk.loadError' : 'billing.catfk.empty') }}</p>
          <button class="btn btn-secondary" @click="loadProducts">{{ t('common.retry') }}</button>
        </div>
        <div v-else class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <article v-for="item in products" :key="item.goods_key" class="card flex flex-col gap-4 p-5">
            <h2 class="break-words text-lg font-semibold">{{ item.name }}</h2>
            <div class="flex items-baseline justify-between gap-2">
              <span class="text-2xl font-bold tabular-nums text-primary-600 dark:text-primary-400">¥{{ item.price.toFixed(2) }}</span>
              <span class="text-sm text-gray-500 dark:text-gray-400">
                {{ item.stock != null ? t('billing.catfk.stock', { count: item.stock }) : t(`billing.catfk.stockStatus.${item.stock_status}`) }}
              </span>
            </div>
            <label class="flex items-center justify-between gap-2 text-sm">
              {{ t('billing.catfk.quantity') }}
              <input v-model.number="item.quantity" type="number" class="input max-w-24" :min="item.minimum" :max="item.stock"
                :disabled="creating || !item.available" @input="resetQuote(item)" />
            </label>
            <div v-if="item.coupon_enabled && item.available" class="flex gap-2">
              <input v-model.trim="item.coupon" class="input min-w-0 flex-1" type="text" autocomplete="off" maxlength="128"
                :placeholder="t('billing.catfk.coupon')" :aria-label="t('billing.catfk.coupon')" :disabled="creating"
                @input="resetQuote(item)" @keydown.enter.prevent="applyCoupon(item)" />
              <button v-if="item.quote" class="btn btn-secondary" :disabled="creating" @click="item.coupon = ''; resetQuote(item)">
                {{ t('billing.catfk.remove') }}
              </button>
              <button v-else class="btn btn-secondary" :disabled="creating || item.quoting || !item.coupon || !validQuantity(item)" @click="applyCoupon(item)">
                {{ item.quoting ? t('billing.catfk.checking') : t('billing.catfk.apply') }}
              </button>
            </div>
            <div v-if="item.quote" role="status" class="flex flex-wrap justify-between gap-1 text-sm tabular-nums">
              <span class="text-gray-500 dark:text-gray-400">{{ t('billing.catfk.original') }} ¥{{ item.quote.original_amount.toFixed(2) }}</span>
              <span class="text-primary-600 dark:text-primary-400">{{ t('billing.catfk.discount') }} −¥{{ item.quote.coupon_price.toFixed(2) }}</span>
            </div>
            <p v-if="item.error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ item.error }}</p>
            <button class="btn btn-primary mt-auto w-full" :disabled="creating || !canPay(item)" @click="create(item)">
              {{ t(!item.available ? 'billing.catfk.soldOut' : item.quote?.total_amount === 0 ? 'billing.catfk.confirm' : 'billing.catfk.pay') }}
              <span v-if="canPay(item)" class="ml-2">¥{{ (item.quote?.total_amount ?? item.price * item.quantity).toFixed(2) }}</span>
            </button>
          </article>
        </div>
        <form class="flex flex-wrap items-center gap-3" @submit.prevent="recover">
          <input v-model.trim="previousTrade" class="input max-w-xs" :aria-label="t('billing.catfk.order')" :placeholder="t('billing.catfk.order')" maxlength="128" />
          <button class="btn btn-secondary" :disabled="creating || !validTrade(previousTrade)">{{ t('billing.catfk.retry') }}</button>
        </form>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import QRCode from 'qrcode'
import AppLayout from '@/components/layout/AppLayout.vue'
import { catfk, type CatfkPayment, type CatfkProduct, type CatfkQuote } from '@/api/catfk'
import { useAuthStore } from '@/stores/auth'

type Card = CatfkProduct & { available: boolean; quantity: number; coupon: string; quote?: CatfkQuote; quoting?: boolean; error?: string }
const { t } = useI18n()
const auth = useAuthStore()
const storageKey = `catfk:trade:${auth.user?.id}`
const products = ref<Card[]>([])
const loading = ref(false)
const loadError = ref(false)
const creating = ref(false)
const previousTrade = ref('')
const trade = ref('')
const payment = ref<CatfkPayment>()
const qrImage = ref('')
const qrFailed = ref(false)
const checkoutLoading = ref(false)
let checkoutGeneration = 0
const checking = ref(false)
const checkError = ref(false)
const paused = ref(false)
const paid = ref(false)
const credited = ref<number | null>(null)
let timer: ReturnType<typeof setTimeout> | undefined
let deadline = 0
let disposed = false

const validTrade = (value: string) => /^[A-Za-z0-9_-]{1,128}$/.test(value)
const validQuantity = (item: Card) => item.available && Number.isSafeInteger(item.quantity) && item.quantity >= item.minimum && (item.stock == null || item.quantity <= item.stock)
const canPay = (item: Card) => validQuantity(item) && !item.quoting && (!item.coupon || !!item.quote)

async function loadProducts() {
  loading.value = true
  loadError.value = false
  products.value = []
  try {
    products.value = (await catfk.products()).map(item => ({
      ...item, quantity: item.minimum, coupon: '',
      available: item.stock != null ? item.stock >= item.minimum : item.stock_status !== 'unavailable',
    }))
  } catch {
    loadError.value = true
  } finally {
    loading.value = false
  }
}

function resetQuote(item: Card) {
  item.quote = undefined
  item.error = undefined
}

function purchaseError(error: unknown, fallback: string) {
  const reason = (error as { reason?: string } | null)?.reason
  if (reason === 'CATFK_INVALID_COUPON') return t('billing.catfk.invalidCoupon')
  if (reason === 'CATFK_PRICE_CHANGED') return t('billing.catfk.priceChanged')
  if (reason === 'CATFK_INVALID_PRODUCT') return t('billing.catfk.unavailable')
  return fallback
}

async function applyCoupon(item: Card) {
  if (creating.value || item.quoting || !item.coupon || !validQuantity(item)) return
  const { coupon, quantity } = item
  const current = () => coupon === item.coupon && quantity === item.quantity
  resetQuote(item)
  item.quoting = true
  try {
    const quote = await catfk.quote(item.goods_key, quantity, coupon)
    if (current()) item.quote = quote
  } catch (error) {
    if (current()) item.error = purchaseError(error, t('billing.catfk.quoteError'))
  } finally {
    item.quoting = false
  }
}

async function create(item: Card) {
  if (creating.value || !canPay(item)) return
  creating.value = true
  item.error = undefined
  try {
    payment.value = item.quote
      ? await catfk.create(item.goods_key, item.quantity, { coupon_code: item.coupon, expected_total: item.quote.total_amount })
      : await catfk.create(item.goods_key, item.quantity)
    trade.value = payment.value.trade_no
    try { sessionStorage.setItem(storageKey, trade.value) } catch { previousTrade.value = trade.value }
    if (disposed) return
    resume()
    if (payment.value.total_amount > 0) void loadCheckout()
  } catch (error) {
    item.quote = undefined
    item.error = purchaseError(error, t('billing.catfk.createError'))
  } finally {
    creating.value = false
  }
}

async function loadCheckout() {
  const current = trade.value
  if (!current || checkoutLoading.value || disposed || paid.value || credited.value !== null) return
  const generation = ++checkoutGeneration
  const active = () => generation === checkoutGeneration && current === trade.value && !disposed && !paid.value && credited.value === null
  checkoutLoading.value = true
  qrFailed.value = false
  try {
    let details = payment.value
    if (!details?.qrcode) {
      const fetched = await catfk.checkout(current)
      if (!active()) return
      if (fetched.trade_no !== current || (details && fetched.total_amount !== details.total_amount)) {
        qrFailed.value = true
        return
      }
      details = { ...fetched, payurl: details?.payurl || fetched.payurl }
      payment.value = details
    }
    if (details.total_amount === 0) return
    if (!details.qrcode) {
      qrFailed.value = true
      return
    }
    const image = await QRCode.toDataURL(details.qrcode, { width: 232 })
    if (active()) qrImage.value = image
  } catch {
    if (active()) qrFailed.value = true
  } finally {
    if (generation === checkoutGeneration) checkoutLoading.value = false
  }
}

function recover() {
  if (creating.value || !validTrade(previousTrade.value)) return
  trade.value = previousTrade.value
  resume()
}

function pause() {
  clearTimeout(timer)
  paused.value = true
}

function resume() {
  if (checking.value) return
  clearTimeout(timer)
  paused.value = false
  deadline = Date.now() + 10 * 60_000
  void check()
}

async function check() {
  checking.value = true
  checkError.value = false
  try {
    let order = await catfk.check(trade.value, paid.value)
    // Restore checkout details on the first pending result, not on every poll.
    if (order.status === 'pending' && !payment.value && !qrFailed.value && !paused.value) void loadCheckout()
    if (order.status === 'paid' && !paid.value) {
      paid.value = true
      // Finish crediting even if the user just left the page or stopped polling.
      order = await catfk.check(trade.value, true)
    }
    if (order.status === 'redeemed') {
      credited.value = order.amount
      forgetTrade()
      void auth.refreshUser().catch(() => undefined)
      return
    }
  } catch {
    checkError.value = true
  } finally {
    checking.value = false
  }
  if (disposed || paused.value) return
  if (Date.now() >= deadline) pause()
  else timer = setTimeout(check, checkError.value ? 10000 : 3000)
}

function forgetTrade() {
  try {
    if (sessionStorage.getItem(storageKey) === trade.value) sessionStorage.removeItem(storageKey)
  } catch { return }
}

function backToShop() {
  pause()
  checkoutGeneration++
  checkoutLoading.value = false
  forgetTrade()
  previousTrade.value = credited.value === null ? trade.value : ''
  trade.value = ''
  payment.value = undefined
  paid.value = false
  credited.value = null
  qrImage.value = ''
  qrFailed.value = false
  void loadProducts()
}

onMounted(() => {
  try { previousTrade.value = sessionStorage.getItem(storageKey) || '' } catch { previousTrade.value = '' }
  if (validTrade(previousTrade.value)) recover()
  else void loadProducts()
})
onUnmounted(() => {
  disposed = true
  pause()
})
</script>
