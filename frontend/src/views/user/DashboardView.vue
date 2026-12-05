<template>
  <AppLayout>
    <div class="space-y-6">
      <div class="flex flex-wrap items-center justify-between gap-3 text-sm text-gray-600 dark:text-gray-400">
        <div>
          <p>{{ t('dashboard.summaryPeriod', { timezone: summaryTimezone }) }}</p>
          <p>{{ t('dashboard.rangePeriod', { timezone }) }}</p>
          <p role="status" data-testid="summary-updated">{{ loading ? t('common.loading') : updatedAt ? t('dashboard.snapshotUpdated', { time: formatDateTime(new Date(updatedAt).toISOString()) }) : t('dashboard.snapshotPending') }}</p>
        </div>
        <button class="btn btn-secondary" :disabled="loading" @click="refreshAll">{{ t('common.refresh') }}</button>
      </div>

      <div v-if="loading && !stats" data-testid="summary-skeleton" role="status" :aria-label="t('common.loading')" class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <div v-for="n in 4" :key="n" class="card h-36 space-y-4 p-6 motion-safe:animate-pulse" aria-hidden="true">
          <div class="h-4 w-24 rounded bg-gray-200 dark:bg-dark-700" />
          <div class="h-8 w-32 rounded bg-gray-200 dark:bg-dark-700" />
        </div>
      </div>
      <div v-if="error" class="card flex flex-wrap items-center justify-between gap-3 p-4" role="alert" data-testid="summary-error">
        <p>{{ t(error) }} <span v-if="stats">{{ t('dashboard.retainedSnapshot') }}</span></p>
        <button class="btn btn-secondary" :disabled="loading" @click="refresh(true)">{{ t('dashboard.retryLoad') }}</button>
      </div>
      <UserDashboardStats v-if="stats" :stats="stats" :balance="user?.balance || 0" :is-simple="authStore.isSimpleMode" :platform-quotas="quotas" />
      <div v-if="quotaError" role="alert" class="card flex flex-wrap items-center justify-between gap-3 p-4" data-testid="quota-error">
        <p>{{ t('dashboard.quotaLoadError') }}</p>
        <button class="btn btn-secondary" :disabled="loadingQuotas" @click="loadQuotas()">{{ t('dashboard.retryLoad') }}</button>
      </div>

      <UserDashboardQuickActions />
      <section :aria-label="t('dashboard.timeRange')" class="space-y-3">
        <div v-if="chartsError" role="alert" class="card flex flex-wrap items-center justify-between gap-3 p-4" data-testid="charts-error">
          <p>{{ t('dashboard.chartsLoadError') }} <span v-if="charts">{{ t('dashboard.retainedSnapshot') }}</span></p>
          <button class="btn btn-secondary" :disabled="loadingCharts" @click="loadCharts()">{{ t('dashboard.retryLoad') }}</button>
        </div>
        <UserDashboardCharts v-model:startDate="startDate" v-model:endDate="endDate" v-model:granularity="granularity" :loading="loadingCharts" :trend="charts?.trend || []" :models="charts?.models || []" @refresh="refreshAll" />
      </section>
      <div class="space-y-3">
          <div v-if="recentError" role="alert" class="card flex flex-wrap items-center justify-between gap-3 p-4" data-testid="recent-error">
            <p>{{ t('dashboard.recentLoadError') }} <span v-if="recent">{{ t('dashboard.retainedSnapshot') }}</span></p>
            <button class="btn btn-secondary" :disabled="loadingUsage" @click="loadRecent()">{{ t('dashboard.retryLoad') }}</button>
          </div>
          <UserDashboardRecentUsage v-if="!recentError || recent" :data="recent || []" :loading="loadingUsage" :start-date="startDate" :end-date="endDate" />
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { serverTimezoneLabel } from '@/utils/peak-rate'
import { usageAPI } from '@/api/usage'
import { getMyPlatformQuotas } from '@/api/user'
import { useCustomerSummary } from '@/composables/useCustomerSummary'
import { useDashboardRequest } from '@/composables/useDashboardRequest'
import { formatDateLocalInput, formatDateTime } from '@/utils/format'
import AppLayout from '@/components/layout/AppLayout.vue'
import UserDashboardStats from '@/components/user/dashboard/UserDashboardStats.vue'
import UserDashboardCharts from '@/components/user/dashboard/UserDashboardCharts.vue'
import UserDashboardRecentUsage from '@/components/user/dashboard/UserDashboardRecentUsage.vue'
import UserDashboardQuickActions from '@/components/user/dashboard/UserDashboardQuickActions.vue'

const { t } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()
// Public settings and stats both use backend timezone.Location(). The current offset
// is a display label, not a fixed-offset replacement for calendar-day boundaries.
const summaryTimezone = computed(() => {
  const settings = appStore.cachedPublicSettings
  return [settings?.server_timezone, serverTimezoneLabel(settings?.server_utc_offset)].filter(Boolean).join(' · ') || t('dashboard.unknownServerTimezone')
})
const user = computed(() => authStore.user)
const { stats, loading, error, updatedAt, refresh } = useCustomerSummary()
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const startDate = ref(formatDateLocalInput(new Date(Date.now() - 6 * 86400000)))
const endDate = ref(formatDateLocalInput(new Date()))
const granularity = ref('day')

const chartRequest = useDashboardRequest(async (signal) => {
  const params = { start_date: startDate.value, end_date: endDate.value }
  const [trend, models] = await Promise.all([
    usageAPI.getDashboardTrend({ ...params, granularity: granularity.value === 'hour' ? 'hour' : 'day' }, { signal }),
    usageAPI.getDashboardModels(params, { signal })
  ])
  return { trend: trend.trend ?? [], models: models.models ?? [] }
})
const { data: charts, loading: loadingCharts, error: chartsError, load: loadCharts } = chartRequest
const recentRequest = useDashboardRequest(async (signal) => {
  const result = await usageAPI.query({ start_date: startDate.value, end_date: endDate.value, page: 1, page_size: 5, sort_by: 'created_at', sort_order: 'desc' }, { signal })
  return result.items ?? []
})
const { data: recent, loading: loadingUsage, error: recentError, load: loadRecent } = recentRequest
const quotaRequest = useDashboardRequest(async () => (await getMyPlatformQuotas()).platform_quotas ?? [])
const { data: quotas, loading: loadingQuotas, error: quotaError, load: loadQuotas } = quotaRequest

function refreshAll() {
  void refresh(true)
  void authStore.refreshUser().catch(() => { /* Auth owns balance refresh; summary remains independent. */ })
  void loadCharts()
  void loadRecent()
  void loadQuotas()
}

watch([startDate, endDate], () => {
  if (!authStore.isAuthenticated) return
  // Previous range is no longer valid for the selected dates.
  void loadCharts(true)
  void loadRecent(true)
})
watch(granularity, () => { if (authStore.isAuthenticated) void loadCharts(true) })
watch([() => user.value?.id, () => authStore.isAuthenticated], () => {
  chartRequest.reset()
  recentRequest.reset()
  quotaRequest.reset()
  if (!authStore.isAuthenticated) return
  void refresh()
  void loadCharts()
  void loadRecent()
  void loadQuotas()
}, { immediate: true, flush: 'sync' })
</script>
