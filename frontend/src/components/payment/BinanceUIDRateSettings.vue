<template>
  <details class="card" @toggle="onToggle">
    <summary class="cursor-pointer px-6 py-4 font-medium text-gray-900 dark:text-white">
      {{ t(`${prefix}.binanceRateTitle`) }}
      <NewFeatureBadge v-if="userId != null" :notice-id="noticeId || NEW_FEATURE_NOTICES.binanceUIDPayment" :user-id="userId" class="ml-2" />
    </summary>
    <div class="space-y-4 border-t border-gray-100 p-6 dark:border-dark-700">
      <p class="text-sm text-gray-500 dark:text-gray-400">{{ t(`${prefix}.binanceRateHint`) }}</p>
      <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
      <template v-if="loaded">
        <div><label for="binance-rate-api" class="input-label">{{ t(`${prefix}.rateSource`) }}</label><input id="binance-rate-api" v-model="settings.rate_sync_coingecko_api_url" class="input" :disabled="busy" /></div>
        <div><label for="binance-rate-key" class="input-label">CoinGecko API Key</label><input id="binance-rate-key" v-model="settings.rate_sync_coingecko_api_key" type="password" class="input" :disabled="busy" autocomplete="new-password" :placeholder="secretConfigured ? t('admin.accounts.leaveEmptyToKeep') : ''" /></div>
        <div><label for="binance-rate-interval" class="input-label">{{ t(`${prefix}.rateInterval`) }}</label><input id="binance-rate-interval" v-model="settings.rate_sync_interval" type="number" min="60" max="86400" class="input" :disabled="busy" /></div>
        <button type="button" class="btn btn-primary" :disabled="busy" @click="run(() => bepusdtAPI.saveSettings({ ...settings }))">{{ t('common.save') }}</button>
        <CryptoRateSettings id-prefix="binance-uid-" :policies="policies" :busy="busy" :user-id="userId" @save="savePolicy" @sync="run(bepusdtAPI.syncRates)" />
      </template>
      <p v-else role="status">{{ t('common.loading') }}</p>
    </div>
  </details>
</template>
<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { bepusdtAPI, type CryptoRatePolicy, type CryptoRatePolicyView } from '@/api/admin/bepusdt'
import CryptoRateSettings from './CryptoRateSettings.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
defineProps<{ userId?: number | null; noticeId?: string }>()
const { t } = useI18n(), prefix = 'admin.settings.payment'
const settings = reactive<Record<string, string>>({ rate_sync_coingecko_api_url: '', rate_sync_coingecko_api_key: '', rate_sync_interval: '3600' })
const loaded = ref(false), busy = ref(false), error = ref(''), secretConfigured = ref(false)
const policies = ref<CryptoRatePolicyView[]>([])
async function load() {
  const { data } = await bepusdtAPI.get()
  for (const key of Object.keys(settings)) settings[key] = key === 'rate_sync_coingecko_api_key' ? '' : data.settings[key] || settings[key]
  secretConfigured.value = data.secret_configured.rate_sync_coingecko_api_key === true
  policies.value = data.rate_policies || []
  loaded.value = true
}
async function run(action?: () => Promise<unknown>) {
  if (busy.value) return
  busy.value = true; error.value = ''
  try { if (action) await action(); await load() }
  catch (cause) { error.value = (cause as { message?: string }).message || t(`${prefix}.collectionError`) }
  finally { busy.value = false }
}
function savePolicy(policy: CryptoRatePolicy) { return run(() => bepusdtAPI.saveRatePolicy(policy)) }
function onToggle(event: Event) { if ((event.target as HTMLDetailsElement).open && !loaded.value) void run() }
</script>
