<template>
  <section class="mx-3 mb-3 shrink-0 rounded-xl border border-gray-200 bg-gray-50 p-3 dark:border-dark-700 dark:bg-dark-800" :aria-label="t('nav.customerSummary.title')" :aria-busy="loading" data-testid="customer-sidebar-summary">
    <!-- Adapted from 7c17e8a AppSidebar's compact balance/today-used card and quick links. -->
    <dl class="space-y-2 text-sm">
      <div class="flex items-baseline justify-between gap-2">
        <dt class="text-gray-500 dark:text-dark-300">{{ t('nav.customerSummary.balance') }}</dt>
        <dd class="font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="sidebar-balance">{{ money(authStore.user?.balance) }}</dd>
      </div>
      <div class="flex items-baseline justify-between gap-2">
        <dt class="text-gray-500 dark:text-dark-300">{{ t('nav.customerSummary.today') }}</dt>
        <dd class="font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="sidebar-today-cost">{{ money(stats?.today_actual_cost) }}</dd>
      </div>
    </dl>
    <p class="mt-2 text-xs leading-relaxed text-gray-500 dark:text-dark-400">{{ dayBoundary }}</p>
    <div class="mt-1 flex items-center justify-between gap-1 text-xs text-gray-500 dark:text-dark-400">
      <span v-if="updatedAt !== null">{{ t('nav.customerSummary.updated', { time: updatedTime }) }}</span>
      <span v-else>{{ loading ? t('common.loading') : t('nav.customerSummary.notLoaded') }}</span>
      <button type="button" class="flex min-h-8 min-w-8 items-center justify-center rounded focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 disabled:opacity-50" :disabled="loading" :aria-label="t('nav.customerSummary.refresh')" @click="refresh(true)">
        <Icon name="refresh" size="sm" />
      </button>
    </div>
    <p v-if="error" role="status" class="mt-1 text-xs text-amber-700 dark:text-amber-300">{{ t(error) }} {{ stats ? t('nav.customerSummary.stale') : '' }}</p>
    <div class="mt-2 flex gap-2">
      <router-link v-if="showPurchase" to="/purchase" class="flex min-h-11 min-w-0 flex-1 items-center justify-center rounded-lg bg-primary-600 px-2 text-sm font-medium text-white hover:bg-primary-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 focus-visible:ring-offset-2" @click="$emit('navigate', '/purchase')">{{ purchaseLabel }}</router-link>
      <router-link to="/usage" class="flex min-h-11 flex-1 items-center justify-center rounded-lg border border-gray-300 px-2 text-sm font-medium text-gray-700 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:border-dark-600 dark:text-dark-200" @click="$emit('navigate', '/usage')">{{ t('nav.usage') }}</router-link>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useCustomerSummary } from '@/composables/useCustomerSummary'
import Icon from '@/components/icons/Icon.vue'

defineProps<{ showPurchase: boolean; purchaseLabel: string }>()
defineEmits<{ navigate: [path: string] }>()
const { t, locale } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()
const dayBoundary = computed(() => {
  const settings = appStore.cachedPublicSettings
  return settings?.server_timezone
    ? t('nav.customerSummary.knownDayBoundary', { timezone: settings.server_timezone, offset: settings.server_utc_offset || '' })
    : t('nav.customerSummary.dayBoundary')
})
const { stats, loading, error, updatedAt, refresh } = useCustomerSummary()
const updatedTime = computed(() => updatedAt.value === null ? '' : new Date(updatedAt.value).toLocaleTimeString(locale.value))
function money(value: unknown): string {
  return typeof value === 'number' && Number.isFinite(value)
    ? new Intl.NumberFormat(locale.value, { style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 4 }).format(value)
    : '—'
}
onMounted(() => { void refresh() })
</script>
