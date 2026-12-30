<template>
  <section class="mx-3 mb-3 shrink-0 rounded-xl border border-gray-200 bg-white px-2.5 py-3 dark:border-dark-700 dark:bg-dark-800" data-testid="customer-sidebar-summary">
    <!-- Compact balance card styled after the New API console sidebar (Xi 2026-12-21):
         balance (VIP auto-credit outstanding as a same-line suffix), today's usage,
         top-up / usage shortcuts. No explanatory text, timestamps or refresh button. -->
    <dl class="space-y-2 text-sm">
      <div class="flex items-baseline justify-between gap-1">
        <dt class="shrink-0 text-gray-500 dark:text-dark-300">{{ t('nav.customerSummary.balance') }}</dt>
        <dd class="flex min-w-0 items-baseline justify-end gap-1">
          <span class="shrink-0 whitespace-nowrap font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="sidebar-balance">{{ money(authStore.user?.balance, false) }}</span>
          <span v-if="outstanding !== null" class="min-w-0 truncate text-[11px] tabular-nums leading-4 tracking-tight text-amber-600 dark:text-amber-400" data-testid="sidebar-outstanding">{{ t('nav.customerSummary.outstanding', { amount: money(outstanding) }) }}</span>
        </dd>
      </div>
      <div class="flex items-baseline justify-between gap-2">
        <dt class="text-gray-500 dark:text-dark-300">{{ t('nav.customerSummary.today') }}</dt>
        <dd class="font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="sidebar-today-cost">{{ money(stats?.today_actual_cost) }}</dd>
      </div>
    </dl>
    <div class="mt-3 flex gap-2">
      <router-link :to="topUpTarget" class="flex min-h-10 flex-1 items-center justify-center rounded-lg bg-primary-600 px-2 text-sm font-medium text-white hover:bg-primary-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 focus-visible:ring-offset-2" @click="$emit('navigate', topUpTarget)">{{ t('nav.customerSummary.topUp') }}</router-link>
      <router-link to="/usage" class="flex min-h-10 flex-1 items-center justify-center rounded-lg border border-gray-300 px-2 text-sm font-medium text-gray-700 hover:bg-gray-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:border-dark-600 dark:text-dark-200 dark:hover:bg-dark-700" @click="$emit('navigate', '/usage')">{{ t('nav.customerSummary.usageButton') }}</router-link>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { settlementSymbol, historicalAmountPrefix } from '@/utils/settlementCurrency'
import { useCustomerSummary } from '@/composables/useCustomerSummary'
import { getMyAutoCredit } from '@/api/autoCredit'

const props = defineProps<{ showPurchase: boolean }>()
defineEmits<{ navigate: [path: string] }>()
const { t, locale } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()
const { stats, refresh } = useCustomerSummary()
// Recharge page when paid top-up is available; otherwise the redemption page.
const topUpTarget = computed(() => (props.showPurchase ? '/purchase' : '/redeem'))
// VIP auto-credit amount still owed; stays hidden when the endpoint is
// unavailable, the feature is off, or nothing is outstanding.
const outstanding = ref<number | null>(null)
function money(value: unknown, historical = true): string {
  // The product renders amounts with a plain $ symbol (see the dashboard and
  // UserAutoCredit); Intl currency formatting would print US$ under zh locales.
  return typeof value === 'number' && Number.isFinite(value)
    ? (historical ? historicalAmountPrefix(appStore.cachedPublicSettings?.billing_settlement_currency) : settlementSymbol(appStore.cachedPublicSettings?.billing_settlement_currency)) + new Intl.NumberFormat(locale.value, { minimumFractionDigits: 2, maximumFractionDigits: 4 }).format(value)
    : '—'
}
onMounted(() => {
  void refresh()
  void getMyAutoCredit()
    .then(state => {
      const amount = Number(state?.outstanding)
      outstanding.value = Number.isFinite(amount) && amount !== 0 ? amount : null
    })
    .catch(() => { outstanding.value = null })
})
</script>
