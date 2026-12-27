<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import type { useLiandong } from './useLiandong'

const props = defineProps<{
  checkout: ReturnType<typeof useLiandong>
  face: number
  couponId: number
  couponPay?: number
}>()
const { t } = useI18n()
const { state, probe, start, check, reload } = props.checkout
const total = computed(() => {
  const catalog = state.catalog
  if (!catalog?.faces.includes(props.face)) return 0
  if (props.couponId) return props.couponPay ?? 0
  return (catalog.prices?.[props.face] ?? Math.round(props.face * (100 + catalog.fee_rate))) / 100
})
async function retry() {
  await Promise.all([reload(), probe()])
}
onMounted(() => { if (!state.pending) void probe() })
</script>

<template>
  <section class="card space-y-3 p-5 text-center" data-testid="ld-native">
    <template v-if="state.pending">
      <p class="text-xl font-bold">{{ t('payment.actualPay') }} ¥{{ state.pending.total.toFixed(2) }}</p>
      <img v-if="state.qr" :src="state.qr" class="mx-auto w-56 max-w-full" :alt="t('payment.liandong.scan')" />
      <div class="flex flex-wrap justify-center gap-2">
        <button type="button" class="btn btn-secondary" :disabled="state.busy" @click="check()">{{ t('common.refresh') }}</button>
        <button v-if="!state.paid" type="button" class="btn btn-secondary" :disabled="state.busy" @click="check(true)">{{ t('payment.liandong.cancel') }}</button>
      </div>
    </template>
    <template v-else-if="state.status === 'redeemed' || state.status === 'closed'">
      <button type="button" class="btn btn-secondary" @click="state.status = ''; retry()">{{ t('payment.liandong.again') }}</button>
    </template>
    <template v-else>
      <p v-if="state.readiness !== 'ready'" role="status">{{ t('payment.liandong.' + state.readiness) }}</p>
      <button v-if="state.readiness !== 'checking' && (state.readiness !== 'ready' || state.status === 'orderFailed')"
        type="button" class="btn btn-secondary" @click="retry">{{ t('common.refresh') }}</button>
      <p v-if="!face" class="text-sm text-gray-500">{{ t('payment.liandong.choose') }}</p>
      <button type="button" class="btn btn-primary w-full" data-testid="ld-order"
        :disabled="state.busy || state.readiness !== 'ready' || total <= 0"
        @click="start(face, total, couponId)">
        {{ t(state.busy ? 'common.processing' : 'payment.createOrder') }}
        <span v-if="total > 0">¥{{ total.toFixed(2) }}</span>
      </button>
    </template>
    <p v-if="state.status" role="status">{{ t('payment.liandong.' + state.status, { amount: state.credited.toFixed(2) }) }}</p>
  </section>
</template>
