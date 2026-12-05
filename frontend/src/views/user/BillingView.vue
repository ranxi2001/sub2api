<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-6" data-testid="billing-page">
      <div class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <div class="flex items-center gap-2">
            <h1 class="text-xl font-semibold text-gray-900 dark:text-white">{{ t('billing.title') }}</h1>
            <NewFeatureBadge v-if="authStore.isAdmin" :notice-id="NEW_FEATURE_NOTICES.customerBilling" :user-id="authStore.user?.id" />
          </div>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('billing.description') }}</p>
        </div>
        <RouterLink class="btn btn-secondary" to="/usage">{{ t('billing.usage') }}</RouterLink>
      </div>

      <p v-if="authStore.isSimpleMode" class="card p-5" role="status">{{ t('billing.simpleMode') }}</p>
      <template v-else>
        <section class="card p-5 sm:p-6" :aria-label="t('billing.balance')">
          <div class="flex flex-wrap items-center justify-between gap-4">
            <div>
              <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('billing.balance') }}</p>
              <p class="mt-2 break-all text-3xl font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="billing-balance">{{ balance }}</p>
            </div>
            <button class="btn btn-secondary" :disabled="refreshing" @click="refreshBalance(true)">{{ t(refreshing ? 'common.loading' : 'common.refresh') }}</button>
          </div>
          <dl class="mt-5 grid grid-cols-1 gap-4 border-t border-gray-100 pt-4 text-sm dark:border-dark-700 sm:grid-cols-3">
            <div><dt class="text-gray-500 dark:text-gray-400">{{ t('billing.frozen') }}</dt><dd class="mt-1 font-medium tabular-nums" data-testid="billing-frozen">{{ frozenBalance }}</dd></div>
            <div><dt class="text-gray-500 dark:text-gray-400">{{ t('billing.total') }}</dt><dd class="mt-1 font-medium tabular-nums" data-testid="billing-total">{{ totalBalance }}</dd></div>
            <div><dt class="text-gray-500 dark:text-gray-400">{{ t('billing.todayCost') }}</dt><dd class="mt-1 font-medium tabular-nums" data-testid="billing-today">{{ summaryLoading && !stats ? t('common.loading') : stats ? formatCost(stats.today_actual_cost) : '—' }}</dd></div>
          </dl>
          <p class="mt-4 text-xs text-gray-500 dark:text-gray-400">{{ t('billing.period', { timezone: summaryTimezone }) }}</p>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400" data-testid="billing-summary-updated" role="status">{{ summaryLoading ? t('common.loading') : updatedAt ? t('dashboard.snapshotUpdated', { time: snapshotTime }) : t('dashboard.snapshotPending') }}</p>
          <div v-if="summaryError" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">
            {{ t(summaryError) }} <span v-if="stats">{{ t('dashboard.retainedSnapshot') }}</span>
            <button class="btn btn-secondary mt-2" :disabled="summaryLoading" @click="refreshSummary(true)">{{ t('common.tryAgain') }}</button>
          </div>
          <p class="mt-3 text-xs text-gray-500 dark:text-gray-400">{{ t('billing.balanceHint') }}</p>
          <p v-if="balanceError" class="mt-3 text-sm text-red-600 dark:text-red-400" role="alert">{{ t('billing.balanceError') }}</p>
        </section>

        <nav class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3" :aria-label="t('billing.actions')">
          <RouterLink v-if="canRecharge" class="card p-5 transition-colors hover:border-primary-400 focus-visible:ring-2 focus-visible:ring-primary-500" to="/purchase?tab=recharge" data-testid="billing-recharge">
            <span class="font-medium text-primary-600 dark:text-primary-400">{{ t('billing.recharge') }}</span>
            <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">{{ t('billing.rechargeHint') }}</p>
          </RouterLink>
          <RouterLink v-if="subscriptionsEnabled" class="card p-5 transition-colors hover:border-primary-400 focus-visible:ring-2 focus-visible:ring-primary-500" to="/subscriptions" data-testid="billing-subscriptions">
            <span class="font-medium text-gray-900 dark:text-white">{{ t('billing.subscriptions') }}</span>
            <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">{{ t('billing.subscriptionsHint') }}</p>
          </RouterLink>
          <RouterLink v-if="paymentEnabled && subscriptionsEnabled" class="card p-5 transition-colors hover:border-primary-400 focus-visible:ring-2 focus-visible:ring-primary-500" to="/purchase?tab=subscription" data-testid="billing-buy-subscription">
            <span class="font-medium text-gray-900 dark:text-white">{{ t('billing.buySubscription') }}</span>
            <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">{{ t('billing.buySubscriptionHint') }}</p>
          </RouterLink>
        </nav>
        <p v-if="!paymentEnabled" class="text-sm text-gray-500 dark:text-gray-400" role="status">{{ t('billing.paymentUnavailable') }}</p>

        <nav class="flex flex-wrap gap-2 border-b border-gray-200 pb-3 dark:border-dark-600" :aria-label="t('billing.records')">
          <RouterLink v-for="tab in tabs" :key="tab.key" class="btn" :class="activeTab === tab.key ? 'btn-primary' : 'btn-secondary'" :to="{ path: '/billing', query: { tab: tab.key } }" :aria-current="activeTab === tab.key ? 'page' : undefined" :data-testid="`billing-tab-${tab.key}`">{{ tab.label }}</RouterLink>
        </nav>
        <section :aria-label="t(activeTab === 'orders' ? 'billing.orders' : 'billing.redeem')" class="min-w-0">
          <p v-if="activeTab === 'orders'" class="mb-4 text-sm text-gray-500 dark:text-gray-400">{{ t('billing.ordersHint') }}</p>
          <UserOrdersView v-if="activeTab === 'orders' && paymentEnabled" :key="`orders-${authStore.user?.id}`" embedded />
          <RedeemView v-else :key="`redeem-${authStore.user?.id}`" embedded />
        </section>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import AppLayout from '@/components/layout/AppLayout.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useCustomerSummary } from '@/composables/useCustomerSummary'
import { FeatureFlags, resolveFeatureFlag } from '@/utils/featureFlags'

const UserOrdersView = defineAsyncComponent(() => import('./UserOrdersView.vue'))
const RedeemView = defineAsyncComponent(() => import('./RedeemView.vue'))
const { t } = useI18n()
const route = useRoute()
const authStore = useAuthStore()
const appStore = useAppStore()
const { stats, loading: summaryLoading, error: summaryError, updatedAt, refresh: refreshSummary } = useCustomerSummary()
const paymentEnabled = computed(() => appStore.cachedPublicSettings?.payment_enabled === true)
const subscriptionsEnabled = computed(() => resolveFeatureFlag(appStore.cachedPublicSettings, FeatureFlags.subscription))
const canRecharge = computed(() => paymentEnabled.value && appStore.cachedPublicSettings?.payment_balance_disabled !== true)
const formatMoney = (value: number | undefined) => typeof value === 'number' && Number.isFinite(value) ? `$${value.toFixed(2)}` : '—'
const formatCost = (value: number | undefined) => typeof value === 'number' && Number.isFinite(value) ? `$${value.toFixed(4)}` : '—'
const balance = computed(() => formatMoney(authStore.user?.balance))
const frozenBalance = computed(() => formatMoney(authStore.user ? authStore.user.frozen_balance ?? 0 : undefined))
const totalBalance = computed(() => formatMoney(authStore.user ? authStore.user.balance + (authStore.user.frozen_balance ?? 0) : undefined))
const summaryTimezone = computed(() => {
  const settings = appStore.cachedPublicSettings
  if (!settings?.server_timezone || !settings.server_utc_offset) return t('billing.unknownTimezone')
  return `${settings.server_timezone} (UTC${settings.server_utc_offset})`
})
const snapshotTime = computed(() => updatedAt.value ? new Intl.DateTimeFormat(undefined, { dateStyle: 'short', timeStyle: 'long' }).format(updatedAt.value) : '')
const tabs = computed(() => [
  ...(paymentEnabled.value ? [{ key: 'orders', label: t('billing.orders') }] : []),
  { key: 'redeem', label: t('billing.redeem') },
])
const activeTab = computed(() => route.query.tab === 'redeem' || !paymentEnabled.value ? 'redeem' : 'orders')
const refreshing = ref(false)
const balanceError = ref(false)
async function refreshBalance(force = false) {
  if (refreshing.value || !authStore.user || authStore.isSimpleMode) return
  refreshing.value = true
  balanceError.value = false
  try { await authStore.refreshUser() } catch { balanceError.value = true } finally {
    await refreshSummary(force)
    refreshing.value = false
  }
}
onMounted(() => refreshBalance())
</script>
