<template>
  <main class="okx-page">
    <div class="okx-shell">
      <nav class="okx-nav" :aria-label="t('payment.okxPay.navigation')">
        <RouterLink :to="{ name: 'PurchaseSubscription' }" class="okx-back">
          <Icon name="arrowLeft" size="sm" aria-hidden="true" />{{ t('payment.okxPay.back') }}
        </RouterLink>
        <span v-if="order" class="okx-order-id">{{ t('payment.okxPay.orderNumber', { id: order.id }) }}</span>
      </nav>

      <header class="okx-header">
        <span class="okx-brand" aria-hidden="true">OKX</span>
        <div>
          <h1>{{ t('payment.okxPay.title') }}</h1>
          <p>{{ t('payment.okxPay.subtitle') }}</p>
        </div>
      </header>

      <section v-if="loading" class="okx-empty" role="status" :aria-label="t('common.loading')" aria-busy="true">
        <Icon name="refresh" class="okx-spin" aria-hidden="true" />
        <p>{{ t('common.loading') }}</p>
      </section>
      <section v-else-if="!order" class="okx-empty" role="alert">
        <Icon name="exclamationCircle" size="xl" aria-hidden="true" />
        <h2>{{ t('payment.okxPay.invalid') }}</h2>
        <p>{{ error }}</p>
      </section>
      <div v-else class="okx-checkout">
        <section class="okx-summary" :aria-label="t('payment.okxPay.orderSummary')">
          <div class="okx-summary-top">
            <span class="okx-asset">USDT</span>
            <span class="okx-state" :class="{ 'okx-state-done': complete }" role="status">
              <span class="okx-dot" aria-hidden="true" />{{ statusLabel }}
            </span>
          </div>
          <div class="okx-amount-block">
            <p class="okx-eyebrow">{{ t(canPay ? 'payment.okxPay.amount' : 'payment.okxPay.orderAmount') }}</p>
            <p :data-testid="canPay ? 'okx-exact-amount' : 'okx-order-amount'" class="okx-amount">
              {{ order.okx_pay!.exact_amount }}<span>USDT</span>
            </p>
            <button v-if="canPay" type="button" class="okx-copy-amount" data-testid="copy-amount" :aria-label="t('payment.okxPay.copyAmount')" @click="copy('amount', order.okx_pay!.exact_amount)">
              <Icon :name="copiedField === 'amount' ? 'check' : 'copy'" size="sm" aria-hidden="true" />
              {{ t(copiedField === 'amount' ? 'payment.okxPay.copied' : 'payment.okxPay.copyAmount') }}
            </button>
          </div>
          <dl class="okx-order-details">
            <div><dt>{{ t('payment.okxPay.method') }}</dt><dd>{{ t('payment.okxPay.transferMethod') }}</dd></div>
            <div v-if="order.order_type !== 'subscription'"><dt>{{ t('payment.okxPay.credited') }}</dt><dd>USD {{ order.amount.toFixed(2) }}</dd></div>
            <div v-else><dt>{{ t('payment.okxPay.orderType') }}</dt><dd>{{ t('payment.okxPay.subscription') }}</dd></div>
            <div><dt>{{ t('payment.okxPay.expires') }}</dt><dd>{{ new Date(order.expires_at).toLocaleString() }}</dd></div>
          </dl>
          <div v-if="canPay" class="okx-deadline" :class="{ 'okx-deadline-urgent': remainingSeconds <= 60 }">
            <div><span><Icon name="clock" size="sm" aria-hidden="true" />{{ t('payment.okxPay.timeLeft') }}</span><strong data-testid="okx-countdown">{{ countdown }}</strong></div>
            <p>{{ t('payment.okxPay.deadlineHint') }}</p>
          </div>
        </section>

        <section class="okx-payment" :aria-label="t('payment.okxPay.transferMethod')">
          <template v-if="canPay">
            <div class="okx-section-heading"><span class="okx-step-number">1</span><h2>{{ t('payment.okxPay.copyRecipient') }}</h2></div>
            <div class="okx-recipient">
              <span class="okx-field-label">{{ t('payment.okxPay.receiver') }}</span>
              <p class="okx-uid" data-testid="okx-uid">{{ order.okx_pay!.receiver_id }}</p>
              <button type="button" class="okx-button okx-button-primary" data-testid="copy-uid" :aria-label="t('payment.okxPay.copyUid')" @click="copy('uid', order.okx_pay!.receiver_id)">
                <Icon :name="copiedField === 'uid' ? 'check' : 'copy'" size="sm" aria-hidden="true" />
                {{ t(copiedField === 'uid' ? 'payment.okxPay.copied' : 'payment.okxPay.copyUid') }}
              </button>
            </div>
            <div class="okx-guide">
              <div class="okx-section-heading"><span class="okx-step-number">2</span><h2>{{ t('payment.okxPay.transferTitle') }}</h2></div>
              <p>{{ t('payment.okxPay.transferPath') }}</p>
              <p>{{ t('payment.okxPay.transferHint') }}</p>
            </div>
            <div class="okx-notice"><Icon name="infoCircle" size="sm" aria-hidden="true" /><p>{{ t('payment.okxPay.amountNote') }}</p></div>
          </template>
          <div v-else class="okx-result" :class="{ 'okx-result-success': complete }">
            <span class="okx-result-icon"><Icon :name="complete ? 'check' : processing ? 'refresh' : expired ? 'clock' : 'infoCircle'" size="xl" :class="{ 'okx-spin': processing }" aria-hidden="true" /></span>
            <h2>{{ complete ? t('payment.okxPay.success') : expired ? t('payment.okxPay.expiredTitle') : statusLabel }}</h2>
            <p>{{ t(complete ? 'payment.okxPay.successHint' : processing ? 'payment.okxPay.processingHint' : expired ? 'payment.okxPay.expired' : 'payment.okxPay.closedHint') }}</p>
            <RouterLink v-if="complete" :to="{ name: 'Dashboard' }" class="okx-button okx-button-primary">{{ t('payment.okxPay.home') }}<Icon name="arrowRight" size="sm" aria-hidden="true" /></RouterLink>
          </div>
          <div v-if="canCheck" class="okx-check">
            <button type="button" class="okx-button okx-button-secondary" data-testid="check-payment" :disabled="checking" @click="checkPayment">
              <Icon name="refresh" size="sm" :class="{ 'okx-spin': checking }" aria-hidden="true" />
              {{ t(checking ? 'payment.okxPay.checking' : 'payment.okxPay.check') }}
            </button>
            <p>{{ t(autoPolling ? 'payment.okxPay.autoCheck' : 'payment.okxPay.manualCheck') }}</p>
          </div>
          <p v-if="error" class="okx-error" role="alert">{{ error }}</p>
          <p class="sr-only" role="status" aria-live="polite">{{ copyNotice }}</p>
        </section>
      </div>
      <footer v-if="canPay" class="okx-footer"><Icon name="infoCircle" size="sm" aria-hidden="true" />{{ t('payment.okxPay.footerHint') }}</footer>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { paymentAPI } from '@/api/payment'
import type { PaymentOrder } from '@/types/payment'
import Icon from '@/components/icons/Icon.vue'

const route = useRoute()
const { t } = useI18n()
const order = ref<PaymentOrder | null>(null)
const loading = ref(true), checking = ref(false), error = ref(''), copyNotice = ref('')
const copiedField = ref<'uid' | 'amount' | null>(null)
const now = ref(Date.now())
let disposed = false
let poll: ReturnType<typeof setTimeout> | undefined
let clock: ReturnType<typeof setInterval> | undefined
let copyTimer: ReturnType<typeof setTimeout> | undefined
const complete = computed(() => order.value?.status === 'COMPLETED')
const expired = computed(() => order.value?.status === 'EXPIRED' || order.value?.status === 'PENDING' && Date.parse(order.value.expires_at) <= now.value)
const processing = computed(() => ['PAID', 'RECHARGING'].includes(order.value?.status || ''))
const canPay = computed(() => order.value?.status === 'PENDING' && !expired.value)
const canCheck = computed(() => !!order.value && ['PENDING', 'EXPIRED', 'CANCELLED', 'PAID', 'RECHARGING'].includes(order.value.status))
const autoPolling = computed(() => !!order.value && !complete.value && !['FAILED', 'CANCELLED', 'REFUNDED'].includes(order.value.status) && now.value <= Date.parse(order.value.expires_at) + 5 * 60_000)
const remainingSeconds = computed(() => Math.max(0, Math.ceil((Date.parse(order.value?.expires_at || '') - now.value) / 1000)))
const countdown = computed(() => `${String(Math.floor(remainingSeconds.value / 60)).padStart(2, '0')}:${String(remainingSeconds.value % 60).padStart(2, '0')}`)
const statusLabel = computed(() => {
  if (complete.value) return t('payment.okxPay.success')
  if (expired.value) return t('payment.okxPay.expiredTitle')
  if (processing.value) return t('payment.okxPay.processing')
  if (canPay.value) return t('payment.okxPay.waiting')
  return t(`payment.status.${order.value?.status.toLowerCase()}`)
})

function acceptOrder(value: PaymentOrder) {
  if (value.payment_type !== 'okx_pay' || !value.okx_pay || !/^\d+\.\d{2}$/.test(value.okx_pay.exact_amount) || !/^[1-9]\d*$/.test(value.okx_pay.receiver_id) || !Number.isFinite(Date.parse(value.expires_at))) {
    throw new Error('invalid order')
  }
  order.value = value
}

function schedulePoll() {
  if (poll) clearTimeout(poll)
  // Keep checking recently expired orders for payments made before the deadline.
  if (disposed || !autoPolling.value) return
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
    if (!disposed) error.value = t('payment.okxPay.error')
  } finally {
    if (!disposed) { checking.value = false; schedulePoll() }
  }
}

async function copy(field: 'uid' | 'amount', value: string) {
  if (error.value === t('payment.okxPay.copyError')) error.value = ''
  copyNotice.value = ''
  copiedField.value = null
  clearTimeout(copyTimer)
  try {
    await navigator.clipboard.writeText(value)
    if (disposed) return
    copiedField.value = field
    copyNotice.value = t('payment.okxPay.copied')
    copyTimer = setTimeout(() => { copiedField.value = null }, 2000)
  } catch {
    if (!disposed) { copyNotice.value = t('payment.okxPay.copyError'); error.value = copyNotice.value }
  }
}

onMounted(async () => {
  clock = setInterval(() => { now.value = Date.now() }, 1000)
  try {
    const id = Number(route.query.order_id)
    if (!Number.isSafeInteger(id) || id <= 0) throw new Error('invalid order id')
    const { data } = await paymentAPI.getOrder(id)
    if (!disposed) { acceptOrder(data); schedulePoll() }
  } catch {
    if (!disposed) error.value = t('payment.okxPay.error')
  } finally { if (!disposed) loading.value = false }
})
onUnmounted(() => { disposed = true; clearTimeout(poll); clearInterval(clock); clearTimeout(copyTimer) })
</script>

<style scoped>
.okx-page { min-height: 100vh; padding: 40px 24px 32px; background: #f5f6f8; color: #171b23; }
.okx-shell { max-width: 940px; margin: 0 auto; }
.okx-nav { display: flex; align-items: center; justify-content: space-between; gap: 16px; font-size: 13px; color: #636c7a; }
.okx-back { display: inline-flex; align-items: center; gap: 8px; padding: 8px 0; }
.okx-back:hover { color: #171b23; }
.okx-order-id { font-variant-numeric: tabular-nums; }
.okx-header { display: flex; align-items: center; gap: 18px; margin: 34px 0 26px; }
.okx-brand { display: grid; place-items: center; width: 64px; height: 64px; flex-shrink: 0; border-radius: 18px; background: #171b23; color: #fff; font-size: 21px; font-weight: 850; letter-spacing: -1px; }
.okx-header h1 { margin: 0; font-size: 28px; font-weight: 700; letter-spacing: -.7px; line-height: 1.35; }
.okx-header p { margin: 6px 0 0; font-size: 14px; color: #697180; }
.okx-checkout { display: grid; grid-template-columns: minmax(0, .95fr) minmax(0, 1.05fr); border: 1px solid #e1e5eb; border-radius: 24px; overflow: hidden; background: white; box-shadow: 0 16px 48px -24px #20304726; }
.okx-summary { padding: 32px; background: #171b23; color: #fff; display: flex; flex-direction: column; min-width: 0; }
.okx-summary-top { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.okx-asset { font-size: 14px; font-weight: 650; letter-spacing: 1px; }
.okx-state { display: inline-flex; align-items: center; gap: 7px; border: 1px solid #ffffff24; padding: 6px 10px; border-radius: 99px; color: #dae0e9; font-size: 12px; }
.okx-dot { height: 6px; width: 6px; border-radius: 50%; background: #c3cedd; }
.okx-state-done { color: #bef3d6; }
.okx-state-done .okx-dot { background: #70d99c; }
.okx-amount-block { padding: 44px 0 34px; }
.okx-eyebrow { color: #b6c0cf; font-size: 13px; margin: 0 0 12px; }
.okx-amount { display: flex; align-items: baseline; gap: 10px; flex-wrap: wrap; margin: 0; font-size: clamp(32px, 4vw, 50px); line-height: 1.2; font-weight: 650; letter-spacing: -1.6px; font-variant-numeric: tabular-nums; overflow-wrap: anywhere; }
.okx-amount span { font-size: 15px; letter-spacing: 0; color: #b6c0cf; font-weight: 500; }
.okx-copy-amount { display: inline-flex; align-items: center; gap: 8px; min-height: 44px; padding: 9px 12px; margin-top: 20px; border: 1px solid #ffffff35; border-radius: 10px; color: #edf2fa; font-size: 13px; background: #ffffff09; }
.okx-copy-amount:hover { background: #ffffff18; }
.okx-order-details { border-top: 1px solid #ffffff24; padding-top: 22px; margin: auto 0 0; display: grid; gap: 16px; font-size: 13px; }
.okx-order-details div { display: flex; justify-content: space-between; align-items: baseline; gap: 16px; }
.okx-order-details dt { color: #b6c0cf; flex-shrink: 0; }
.okx-order-details dd { text-align: right; margin: 0; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.okx-deadline { margin-top: 28px; padding: 16px; border-radius: 12px; background: #ffffff08; border: 1px solid #ffffff18; }
.okx-deadline > div { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
.okx-deadline span { display: inline-flex; align-items: center; gap: 7px; font-size: 13px; color: #c9d3e1; }
.okx-deadline strong { font-size: 21px; font-weight: 600; font-variant-numeric: tabular-nums; letter-spacing: 1px; }
.okx-deadline p { margin: 7px 0 0; color: #aab5c5; font-size: 12px; }
.okx-deadline-urgent strong { color: #fbd38d; }
.okx-payment { padding: 32px; min-width: 0; }
.okx-section-heading { display: flex; align-items: center; gap: 10px; }
.okx-step-number { width: 24px; height: 24px; display: grid; place-items: center; border: 1px solid #dce1e8; border-radius: 8px; color: #626d7c; font-size: 12px; font-weight: 650; flex-shrink: 0; }
.okx-section-heading h2 { font-size: 15px; font-weight: 650; margin: 0; }
.okx-recipient { margin: 18px 0 26px; padding: 20px; background: #f6f7f9; border: 1px solid #e8ebef; border-radius: 14px; }
.okx-field-label { font-size: 12px; color: #6a7482; }
.okx-uid { margin: 8px 0 18px; font-family: ui-monospace, monospace; font-size: clamp(17px, 2vw, 21px); font-weight: 600; letter-spacing: .3px; overflow-wrap: anywhere; user-select: all; }
.okx-button { display: flex; align-items: center; justify-content: center; gap: 8px; width: 100%; min-height: 46px; padding: 12px 16px; font-weight: 600; font-size: 14px; line-height: 1.4; border-radius: 10px; transition: background .15s; }
.okx-button-primary { color: white; background: #171b23; border: 1px solid #171b23; }
.okx-button-primary:hover { background: #303744; }
.okx-button-secondary { color: #353e4a; background: white; border: 1px solid #dce1e8; }
.okx-button-secondary:hover { background: #f5f6f8; }
.okx-button:disabled { opacity: .6; cursor: wait; }
.okx-button:focus-visible, .okx-copy-amount:focus-visible, .okx-back:focus-visible { outline: 3px solid #32a789; outline-offset: 4px; }
.okx-guide > p { font-size: 13px; line-height: 1.8; color: #626d7c; margin: 12px 0 0 34px; }
.okx-guide > p + p { margin-top: 5px; }
.okx-notice { display: flex; align-items: flex-start; gap: 9px; margin-top: 22px; padding: 13px; background: #fffbeb; border: 1px solid #f2e6be; border-radius: 10px; color: #846124; }
.okx-notice svg { flex-shrink: 0; margin-top: 2px; }
.okx-notice p { margin: 0; font-size: 12px; line-height: 1.75; }
.okx-check { padding-top: 22px; }
.okx-check > p { margin: 10px 0 0; text-align: center; font-size: 12px; color: #737e8d; line-height: 1.7; }
.okx-error { color: #bb3030; font-size: 13px; line-height: 1.7; margin: 16px 0 0; }
.okx-result { text-align: center; padding: 44px 4px 26px; }
.okx-result-icon { display: inline-grid; place-items: center; width: 66px; height: 66px; border-radius: 50%; background: #f0f2f5; color: #687587; }
.okx-result h2 { font-size: 23px; margin: 20px 0 10px; font-weight: 650; }
.okx-result > p { margin: 0 0 28px; font-size: 14px; line-height: 1.8; color: #687587; }
.okx-result-success .okx-result-icon { background: #e8f7ef; color: #168352; }
.okx-empty { padding: 72px 24px; border-radius: 24px; background: white; border: 1px solid #e1e5eb; text-align: center; color: #687587; }
.okx-empty > svg { margin: 0 auto 16px; }
.okx-empty h2 { font-size: 19px; color: #353e4a; }
.okx-footer { display: flex; justify-content: center; align-items: center; gap: 7px; margin-top: 24px; font-size: 12px; line-height: 1.7; color: #737e8d; }
.okx-footer svg { flex-shrink: 0; }
.okx-spin { animation: okx-rotate 1.3s linear infinite; }
@keyframes okx-rotate { to { transform: rotate(360deg); } }
.dark .okx-page { background: #101318; color: #e3e8ef; }
.dark .okx-header p, .dark .okx-nav, .dark .okx-footer { color: #9aa5b5; }
.dark .okx-back:hover { color: #fff; }
.dark .okx-checkout, .dark .okx-empty { background: #1b2028; border-color: #303743; }
.dark .okx-summary { background: #12161c; }
.dark .okx-recipient { background: #242a34; border-color: #343e4c; }
.dark .okx-field-label, .dark .okx-guide > p, .dark .okx-result > p, .dark .okx-check > p { color: #aab5c4; }
.dark .okx-step-number { border-color: #45505e; color: #aab5c4; }
.dark .okx-button-primary { background: #eef2f7; color: #171b23; border-color: #eef2f7; }
.dark .okx-button-primary:hover { background: #dce5f0; }
.dark .okx-button-secondary { background: #242a34; color: #e3e8ef; border-color: #45505e; }
.dark .okx-button-secondary:hover { background: #303845; }
.dark .okx-notice { background: #302a1d; border-color: #594a2a; color: #dec690; }
.dark .okx-error { color: #fda4a4; }
.dark .okx-result-icon { background: #303845; color: #c2ccda; }
.dark .okx-result-success .okx-result-icon { background: #193c2d; color: #80d6a7; }
.dark .okx-empty h2 { color: #e3e8ef; }
@media (max-width: 700px) {
  .okx-page { padding: 20px 16px 24px; }
  .okx-header { margin: 22px 0; gap: 12px; }
  .okx-brand { width: 48px; height: 48px; border-radius: 13px; font-size: 18px; }
  .okx-header h1 { font-size: 23px; }
  .okx-header p { font-size: 12px; }
  .okx-checkout { grid-template-columns: minmax(0, 1fr); border-radius: 18px; }
  .okx-summary, .okx-payment { padding: 24px; }
  .okx-amount-block { padding: 22px 0 18px; }
  .okx-copy-amount { margin-top: 12px; min-height: 40px; }
  .okx-amount { font-size: 42px; }
  .okx-order-details { gap: 10px; padding-top: 14px; font-size: 12px; }
  .okx-order-details div:first-child { display: none; }
  .okx-deadline { margin-top: 16px; padding: 12px; }
  .okx-deadline p { display: none; }
  .okx-result { padding: 24px 0; }
}
@media (prefers-reduced-motion: reduce) { .okx-spin { animation: none; } .okx-button { transition: none; } }
</style>
