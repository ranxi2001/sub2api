<template>
  <section class="space-y-4 border-t border-gray-200 pt-5 dark:border-dark-600">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h3 class="font-medium">{{ t(`${prefix}.rates`) }}</h3>
      <button type="button" class="btn btn-secondary" :disabled="busy" @click="$emit('sync')">{{ t(`${prefix}.syncRates`) }}</button>
    </div>
    <p class="text-xs text-gray-500">{{ t(`${prefix}.ratesHint`) }}</p>
    <form class="space-y-4" @submit.prevent="save">
      <div class="grid gap-3 sm:grid-cols-2">
        <div><label :for="`${idPrefix}crypto-rate-coin`" class="input-label">{{ t(`${prefix}.coin`) }}</label><select :id="`${idPrefix}crypto-rate-coin`" v-model="form.crypto" class="input" :disabled="busy"><option v-for="coin in coins" :key="coin">{{ coin }}</option></select></div>
        <div><label :for="`${idPrefix}crypto-rate-fiat`" class="input-label">{{ t(`${prefix}.fiat`) }}</label><select :id="`${idPrefix}crypto-rate-fiat`" v-model="form.fiat" class="input" :disabled="busy"><option v-for="fiat in fiats" :key="fiat">{{ fiat }}</option></select></div>
      </div>
      <div>
        <label :for="`${idPrefix}crypto-rate-source`" class="input-label">{{ t(`${prefix}.rateChannel`) }} <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.cryptoRateBinance" :user-id="userId" /> <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.cryptoRateC2CDual" :user-id="userId" /></label>
        <select :id="`${idPrefix}crypto-rate-source`" v-model="form.source" class="input" :disabled="busy">
          <option value="coingecko">CoinGecko</option><option value="binance_c2c">{{ t(`${prefix}.binanceC2C`) }}</option><option value="c2c_dual">{{ t(`${prefix}.c2cDual`) }}</option><option value="manual">{{ t(`${prefix}.lockedRate`) }}</option>
        </select>
      </div>
      <div v-if="form.source === 'binance_c2c' || form.source === 'c2c_dual'">
        <label :for="`${idPrefix}crypto-rate-direction`" class="input-label">{{ t(`${prefix}.c2cDirection`) }}</label>
        <select :id="`${idPrefix}crypto-rate-direction`" v-model="form.trade_type" class="input" :disabled="busy"><option value="SELL">{{ t(`${prefix}.c2cSell`) }}</option><option value="BUY">{{ t(`${prefix}.c2cBuy`) }}</option></select>
        <p class="mt-1 text-xs text-gray-500">{{ t(`${prefix}.c2cHint`) }}</p>
      </div>
      <div v-if="form.source === 'manual'">
        <label :for="`${idPrefix}crypto-rate-fixed`" class="input-label">{{ t(`${prefix}.lockedRate`) }} <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.cryptoRateLock" :user-id="userId" /></label>
        <input :id="`${idPrefix}crypto-rate-fixed`" v-model="form.fixed_rate" type="number" min="0.00000001" max="1000000000" step="any" class="input" :disabled="busy" />
        <p class="mt-1 text-xs text-gray-500">{{ t(`${prefix}.lockedRateHint`) }}</p>
      </div>
      <div v-else>
        <label :for="`${idPrefix}crypto-rate-adjustment`" class="input-label">{{ t(`${prefix}.rateAdjustment`) }} <NewFeatureBadge v-if="userId != null" :notice-id="NEW_FEATURE_NOTICES.cryptoRateAdjustment" :user-id="userId" /></label>
        <input :id="`${idPrefix}crypto-rate-adjustment`" v-model="form.adjustment" type="number" min="-1000000000" max="1000000000" step="any" class="input" placeholder="-0.05" :disabled="busy" />
        <p class="mt-1 text-xs text-gray-500">{{ t(`${prefix}.rateAdjustmentHint`) }}</p>
      </div>
      <div v-if="selected" class="space-y-1 rounded-lg bg-gray-50 p-4 text-sm dark:bg-dark-800" data-testid="saved-rate">
        <p class="font-medium">{{ t(`${prefix}.savedRate`) }} · {{ sourceLabel(selected.source) }}</p>
        <p>{{ t(`${prefix}.baseRate`) }}: {{ selected.base_rate || '—' }} {{ selected.fiat }}/{{ selected.crypto }}</p>
        <p>{{ t(`${prefix}.effectiveRate`) }}: {{ selected.effective_rate || '—' }} {{ selected.fiat }}/{{ selected.crypto }}</p>
        <p v-if="selected.source !== 'manual'">{{ t(`${prefix}.rateAdjustment`) }}: {{ selected.adjustment }}</p>
        <p v-if="selected.quoted_at" class="text-xs text-gray-500">{{ t(`${prefix}.quoteTime`) }}: {{ new Date(selected.quoted_at).toLocaleString() }}</p>
        <p v-if="selected.error" role="alert" class="text-red-600">{{ selected.error }}</p>
      </div>
      <p v-else class="text-sm text-gray-500">{{ t(`${prefix}.noRateQuote`) }}</p>
      <button type="submit" class="btn btn-primary" :disabled="busy || !valid">{{ t('common.save') }}</button>
    </form>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import type { CryptoRatePolicy, CryptoRatePolicyView } from '@/api/admin/bepusdt'
const props = withDefaults(defineProps<{ policies: CryptoRatePolicyView[]; busy: boolean; userId?: number | null; idPrefix?: string }>(), { idPrefix: '' })
const emit = defineEmits<{ save: [policy: CryptoRatePolicy]; sync: [] }>()
const { t } = useI18n()
const prefix = 'admin.settings.payment'
const coins = ['USDT', 'USDC', 'TRX', 'ETH', 'BNB', 'GRAM']
const fiats = ['CNY', 'USD', 'EUR', 'GBP', 'JPY']
const form = reactive<CryptoRatePolicy>({ crypto: 'USDT', fiat: 'CNY', source: 'coingecko', adjustment: '0', fixed_rate: '', trade_type: 'SELL' })
const selected = computed(() => props.policies.find(p => p.crypto === form.crypto && p.fiat === form.fiat))
watch([() => form.crypto, () => form.fiat, () => props.policies], () => {
  const p = selected.value
  Object.assign(form, { source: p?.source || 'coingecko', adjustment: p?.adjustment || '0', fixed_rate: p?.fixed_rate || '', trade_type: p?.trade_type || 'SELL' })
}, { immediate: true })
const valid = computed(() => {
  const value = String(form.source === 'manual' ? form.fixed_rate : form.adjustment)
  const n = Number(value)
  return /^[+-]?\d+(\.\d{1,8})?$/.test(value) && Number.isFinite(n) && Math.abs(n) <= 1e9 && (form.source !== 'manual' || n > 0)
})
function sourceLabel(source: string) { return source === 'manual' ? t(`${prefix}.lockedRate`) : source === 'c2c_dual' ? t(`${prefix}.c2cDual`) : source === 'binance_c2c' ? t(`${prefix}.binanceC2C`) : 'CoinGecko' }
function save() {
  if (!valid.value || props.busy) return
  emit('save', { ...form, fixed_rate: form.source === 'manual' ? String(form.fixed_rate) : '', adjustment: form.source === 'manual' ? '0' : String(form.adjustment), trade_type: form.source === 'binance_c2c' || form.source === 'c2c_dual' ? form.trade_type : '' })
}
</script>
