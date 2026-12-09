<template>
  <main class="min-h-screen bg-gray-50 px-4 py-10 text-gray-900 dark:bg-dark-950 dark:text-gray-100">
    <section class="mx-auto max-w-lg rounded-2xl border border-gray-200 bg-white p-6 shadow-sm dark:border-dark-700 dark:bg-dark-900">
      <div class="mb-6 flex items-center gap-3">
        <span class="rounded-xl bg-amber-400 px-3 py-2 font-bold text-gray-950">U</span>
        <h1 class="text-xl font-semibold">{{ t('payment.binancePay.title') }}</h1>
      </div>
      <p v-if="loading" role="status">{{ t('common.loading') }}</p>
      <template v-else-if="order?.binance_pay">
        <p v-if="complete" class="rounded-lg bg-green-50 p-4 font-medium text-green-800 dark:bg-green-950 dark:text-green-200" role="status">{{ t('payment.binancePay.success') }}</p>
        <p v-else-if="expired" class="rounded-lg bg-amber-50 p-4 text-amber-900 dark:bg-amber-950 dark:text-amber-200" role="status">{{ t('payment.binancePay.expired') }}</p>
        <p v-else-if="order.status !== 'PENDING'" role="status">{{ t(`payment.status.${order.status.toLowerCase()}`) }}</p>
        <p v-else role="status" class="text-sm text-gray-500 dark:text-gray-400">{{ t('payment.binancePay.waiting') }}</p>
        <template v-if="canPay">
          <div v-if="qrImage" class="my-5 flex flex-col items-center gap-3" data-testid="binance-receive-qr">
            <p class="text-sm">{{ t('payment.binancePay.scan') }}</p>
            <img :src="qrImage" :alt="t('payment.binancePay.scan')" width="240" height="240" class="rounded-xl bg-white p-2" />
            <a :href="order.binance_pay.receive_link" target="_blank" rel="noopener noreferrer" class="btn btn-secondary">{{ t('payment.binancePay.openApp') }}</a>
          </div>
          <p class="my-5 text-sm leading-6">{{ t('payment.binancePay.instructions') }}</p>
          <div class="space-y-5 rounded-xl bg-gray-50 p-4 dark:bg-dark-800">
            <div>
              <p class="mb-1 text-sm text-gray-500 dark:text-gray-400">{{ t('payment.binancePay.amount') }}</p>
              <div class="flex flex-wrap items-center justify-between gap-2">
                <p data-testid="binance-exact-amount" class="break-all font-mono text-2xl font-bold">{{ order.binance_pay.exact_amount }} <span class="text-base">USDT</span></p>
                <button class="btn btn-secondary btn-sm" @click="copy(order.binance_pay.exact_amount)">{{ t('payment.binancePay.copy') }}</button>
              </div>
            </div>
            <div>
              <p class="mb-1 text-sm text-gray-500 dark:text-gray-400">{{ t('payment.binancePay.receiver') }}</p>
              <div class="flex items-center justify-between gap-2">
                <p class="break-all font-mono text-xl font-semibold">{{ order.binance_pay.receiver_id }}</p>
                <button class="btn btn-secondary btn-sm" @click="copy(order.binance_pay.receiver_id)">{{ t('payment.binancePay.copy') }}</button>
              </div>
            </div>
          </div>
          <div class="mt-4 text-sm">
            <p>{{ t('payment.binancePay.reference') }}</p>
            <div class="mt-1 flex items-center justify-between gap-2">
              <span class="break-all font-mono">{{ order.binance_pay.reference }}</span>
              <button class="btn btn-secondary btn-sm" @click="copy(order.binance_pay.reference)">{{ t('payment.binancePay.copy') }}</button>
            </div>
          </div>
          <p class="mt-4 text-sm leading-6 text-amber-800 dark:text-amber-200">{{ t('payment.binancePay.amountNote') }}</p>
        </template>
        <dl class="my-5 space-y-2 text-sm">
          <div class="flex justify-between gap-3"><dt>{{ t('payment.binancePay.credited') }}</dt><dd>USD {{ order.amount.toFixed(2) }}</dd></div>
          <div class="flex justify-between gap-3"><dt>{{ t('payment.binancePay.expires') }}</dt><dd>{{ new Date(order.expires_at).toLocaleString() }}</dd></div>
        </dl>
        <details v-if="!complete" class="my-4 rounded-lg border border-gray-200 p-3 dark:border-dark-700">
          <summary class="cursor-pointer text-sm">{{ t('payment.binancePay.paidHelp') }}</summary>
          <p class="my-3 text-sm text-gray-500">{{ t('payment.binancePay.claimHint') }}</p>
          <input v-model="receiptId" class="input" inputmode="numeric" maxlength="32" :aria-label="t('payment.binancePay.receiptId')" :placeholder="t('payment.binancePay.receiptId')" />
          <button class="btn btn-secondary mt-3 w-full" :disabled="checking || !/^[0-9]{6,32}$/.test(receiptId)" @click="claimReceipt">{{ t('payment.binancePay.claim') }}</button>
        </details>
        <button v-if="!complete" class="btn btn-primary w-full" :disabled="checking" @click="checkPayment">{{ t('payment.binancePay.check') }}</button>
      </template>
      <p v-else-if="!loading" role="alert" class="text-red-600 dark:text-red-400">{{ t('payment.binancePay.invalid') }}</p>
      <p v-if="error" class="mt-4 text-sm text-red-600 dark:text-red-400" role="alert">{{ error }}</p>
      <p v-if="copyNotice" class="mt-3 text-sm" role="status">{{ copyNotice }}</p>
      <div class="mt-6 flex flex-wrap gap-4">
        <RouterLink :to="{ name: 'PurchaseSubscription' }" data-testid="binance-back-to-recharge" class="text-sm text-primary-600 dark:text-primary-400">{{ t('payment.binancePay.back') }}</RouterLink>
        <RouterLink v-if="complete" :to="{ name: 'Dashboard' }" data-testid="binance-back-to-dashboard" class="text-sm text-primary-600 dark:text-primary-400">{{ t('payment.binancePay.backToDashboard') }}</RouterLink>
      </div>
    </section>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import QRCode from 'qrcode'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { paymentAPI } from '@/api/payment'
import type { PaymentOrder } from '@/types/payment'

const qrImage = ref(''), receiptId = ref('')
const route = useRoute()
const { t } = useI18n()
const order = ref<PaymentOrder | null>(null)
const loading = ref(true), checking = ref(false), error = ref(''), copyNotice = ref('')
const now = ref(Date.now())
let disposed = false
let poll: ReturnType<typeof setTimeout> | undefined
let clock: ReturnType<typeof setInterval> | undefined
const complete = computed(() => order.value?.status === 'COMPLETED')
const expired = computed(() => order.value?.status === 'EXPIRED' || order.value?.status === 'PENDING' && Date.parse(order.value.expires_at) <= now.value)
const canPay = computed(() => order.value?.status === 'PENDING' && !expired.value)

watch(() => order.value?.binance_pay?.receive_link, async (link) => {
  qrImage.value = ''
  if (!link || !/^https:\/\/app\.binance\.com\/uni-qr\/[^\s]+$/.test(link)) return
  try {
    const rendered = await QRCode.toDataURL(link, { width: 240, margin: 2, errorCorrectionLevel: 'M' })
    if (!disposed && order.value?.binance_pay?.receive_link === link) qrImage.value = rendered
  } catch { /* UID and exact amount remain usable when local QR rendering fails. */ }
})

function acceptOrder(value: PaymentOrder) {
  if (value.payment_type !== 'binance_pay' || !value.binance_pay || !/^\d+\.\d{2}$/.test(value.binance_pay.exact_amount) || !/^\d+$/.test(value.binance_pay.receiver_id)) {
    throw new Error('invalid order')
  }
  order.value = value
}

function schedulePoll() {
  if (poll) clearTimeout(poll)
  if (disposed || !order.value || complete.value || ['FAILED', 'CANCELLED', 'REFUNDED'].includes(order.value.status)) return
  // Keep checking recently expired orders for payments made before the deadline.
  if (now.value > Date.parse(order.value.expires_at) + 5 * 60_000) return
  poll = setTimeout(checkPayment, 10_000)
}

async function checkPayment() {
  if (!order.value || checking.value || disposed) return
  checking.value = true
  error.value = ''
  try {
    const { data } = await paymentAPI.verifyOrder(order.value.out_trade_no)
    if (!disposed) acceptOrder(data)
  } catch {
    if (!disposed) error.value = t('payment.binancePay.error')
  } finally {
    if (!disposed) { checking.value = false; schedulePoll() }
  }
}

async function claimReceipt() {
  if (!order.value || checking.value) return
  checking.value = true; error.value = ''
  try {
    const { data } = await paymentAPI.claimBinanceOrder(order.value.id, receiptId.value)
    if (!disposed) acceptOrder(data)
  } catch (cause) { if (!disposed) error.value = (cause as { message?: string }).message || t('payment.binancePay.error') }
  finally { if (!disposed) { checking.value = false; schedulePoll() } }
}

async function copy(value: string) {
  try { await navigator.clipboard.writeText(value); copyNotice.value = t('payment.binancePay.copied') }
  catch { copyNotice.value = t('payment.binancePay.copyError') }
}

onMounted(async () => {
  clock = setInterval(() => { now.value = Date.now() }, 1000)
  try {
    const id = Number(route.query.order_id)
    if (!Number.isSafeInteger(id) || id <= 0) throw new Error('invalid order id')
    const { data } = await paymentAPI.getOrder(id)
    if (!disposed) { acceptOrder(data); schedulePoll() }
  } catch {
    if (!disposed) error.value = t('payment.binancePay.error')
  } finally { if (!disposed) loading.value = false }
})
onUnmounted(() => { disposed = true; clearTimeout(poll); clearInterval(clock) })
</script>
