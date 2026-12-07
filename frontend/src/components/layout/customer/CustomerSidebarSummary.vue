<template>
  <section class="mx-3 mb-2 shrink-0 space-y-1.5 border-b border-gray-200 pb-3 dark:border-dark-700" :aria-label="t('nav.customerSummary.title')" :aria-busy="loading" data-testid="customer-sidebar-summary">
    <!-- Compact balance card adapted from kiss-kedaya/sub2api AppSidebar. -->
    <router-link to="/billing" class="block rounded-lg border border-gray-200 bg-white px-3 py-2.5 transition-colors hover:bg-gray-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:border-dark-700 dark:bg-dark-800 dark:hover:bg-dark-700" @click="$emit('navigate', '/billing')">
      <dl class="space-y-1 text-[12.5px] leading-5">
        <div class="flex min-w-0 items-center justify-between gap-2">
          <dt class="truncate text-gray-500 dark:text-dark-300">{{ t('nav.customerSummary.balance') }}</dt>
          <dd class="shrink-0 font-mono font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="sidebar-balance">{{ money(authStore.user?.balance) }}</dd>
        </div>
        <div class="flex min-w-0 items-center justify-between gap-2">
          <dt class="truncate text-gray-500 dark:text-dark-300">{{ t('nav.customerSummary.today') }}</dt>
          <dd class="shrink-0 font-mono font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="sidebar-today-cost">{{ money(stats?.today_actual_cost) }}</dd>
        </div>
      </dl>
    </router-link>
    <div class="flex gap-1.5">
      <router-link v-if="showPurchase" to="/purchase" class="flex min-h-11 sm:min-h-9 min-w-0 flex-1 items-center justify-center gap-2 rounded-lg bg-primary-600 px-2 text-xs font-medium text-white hover:bg-primary-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 focus-visible:ring-offset-2" @click="$emit('navigate', '/purchase')"><Icon name="dollar" size="sm" class="shrink-0" />{{ purchaseLabel }}</router-link>
      <router-link to="/usage" class="flex min-h-11 sm:min-h-9 min-w-0 flex-1 items-center justify-center gap-2 rounded-lg border border-gray-200 bg-white px-2 text-xs font-medium text-gray-700 hover:bg-gray-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:border-dark-700 dark:bg-dark-800 dark:text-dark-200" @click="$emit('navigate', '/usage')"><Icon name="chart" size="sm" class="shrink-0" />{{ t('nav.customerSummary.usage') }}</router-link>
    </div>
    <div v-if="error" role="status" class="flex items-center justify-between gap-2 text-xs text-amber-700 dark:text-amber-300">
      <span>{{ stats ? t('nav.customerSummary.stale') : t(error) }}</span>
      <button type="button" class="shrink-0 rounded p-1 underline" :disabled="loading" @click="refresh(true)">{{ t('common.retry') }}</button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useCustomerSummary } from '@/composables/useCustomerSummary'
import Icon from '@/components/icons/Icon.vue'

defineProps<{ showPurchase: boolean; purchaseLabel: string }>()
defineEmits<{ navigate: [path: string] }>()
const { t } = useI18n()
const authStore = useAuthStore()
const { stats, loading, error, refresh } = useCustomerSummary()
const formatter = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 2 })
function money(value: unknown): string {
  return typeof value === 'number' && Number.isFinite(value) ? formatter.format(value) : '—'
}
onMounted(() => { void refresh() })
</script>
