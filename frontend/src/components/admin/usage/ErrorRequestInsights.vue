<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import DOMPurify from 'dompurify'
import { Chart as ChartJS, ArcElement, Tooltip, Legend } from 'chart.js'
import { Doughnut } from 'vue-chartjs'
import type { OpsErrorInsights } from '@/api/admin/ops'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
const authStore = useAuthStore()
ChartJS.register(ArcElement, Tooltip, Legend)
const props = defineProps<{ data: OpsErrorInsights | null; loading: boolean; failed: boolean }>()
const detailsHTML = computed(() => DOMPurify.sanitize(props.data?.details_html ?? '', {
  ALLOWED_TAGS: ['p', 'table', 'thead', 'tbody', 'tr', 'th', 'td', 'br', 'a'],
  ALLOWED_ATTR: ['href', 'cellspacing', 'cellpadding', 'scope'],
}))
const { t } = useI18n()
const colors = ['#6366f1', '#f59e0b', '#ef4444', '#14b8a6', '#8b5cf6', '#3b82f6', '#ec4899', '#84cc16', '#f97316', '#06b6d4', '#94a3b8']
const charts = computed(() => (['types', 'accounts', 'groups', 'models'] as const).map(dimension => {
  const buckets = (props.data?.[dimension] ?? []).map((bucket, index) => ({
    ...bucket,
    label: bucket.key === '__other__' ? t('errorInsights.other') : !bucket.key ? t(`errorInsights.${dimension === 'accounts' || dimension === 'groups' ? 'unassigned' : 'unknown'}`) : bucket.label,
    color: colors[index % colors.length],
    percent: props.data?.total ? (bucket.count / props.data.total * 100).toFixed(1) : '0.0',
  }))
  return { dimension, buckets, chart: { labels: buckets.map(b => b.label), datasets: [{ data: buckets.map(b => b.count), backgroundColor: buckets.map(b => b.color), borderWidth: 0 }] } }
}))
const options = { responsive: true, maintainAspectRatio: false, cutout: '62%', plugins: { legend: { display: false } } }
</script>

<template>
  <section data-testid="error-request-insights" aria-live="polite" :aria-busy="loading" class="space-y-4">
    <div>
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('errorInsights.title') }} <NewFeatureBadge v-if="authStore.isAdmin" :notice-id="NEW_FEATURE_NOTICES.opsErrorReportDetails" :user-id="authStore.user?.id" /> <span v-if="data && !loading" class="ml-2 text-sm font-normal text-gray-500 dark:text-gray-400">{{ t('errorInsights.total', { count: data.total }) }}</span></h2>
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('errorInsights.hint') }}</p>
    </div>
    <p v-if="failed" role="alert" class="card p-6 text-red-600">{{ t('errorInsights.failed') }}</p>
    <div v-else class="grid grid-cols-1 gap-4 xl:grid-cols-2">
      <article v-for="chart in charts" :key="chart.dimension" class="card p-5">
        <h3 class="mb-4 text-sm font-semibold text-gray-900 dark:text-white">{{ t(`errorInsights.${chart.dimension}`) }}</h3>
        <div v-if="loading" class="flex h-56 items-center justify-center text-sm text-gray-500">{{ t('common.loading') }}</div>
        <div v-else-if="!data?.total" class="flex h-56 items-center justify-center text-sm text-gray-500">{{ t('common.noData') }}</div>
        <div v-else class="flex flex-col items-center gap-5 sm:flex-row">
          <div class="h-48 w-48 shrink-0"><Doughnut :data="chart.chart" :options="options" :aria-label="t(`errorInsights.${chart.dimension}`)" /></div>
          <ul class="max-h-64 w-full min-w-0 space-y-2 overflow-auto text-xs">
            <li v-for="bucket in chart.buckets" :key="bucket.key" class="flex items-center gap-2 text-gray-600 dark:text-gray-300">
              <span class="h-2 w-2 shrink-0 rounded-full" :style="{ backgroundColor: bucket.color }" />
              <span class="min-w-0 flex-1 truncate" :title="bucket.label">{{ bucket.label }}</span>
              <span class="tabular-nums">{{ bucket.count }}</span><span class="w-12 text-right tabular-nums">{{ bucket.percent }}%</span>
            </li>
          </ul>
        </div>
      </article>
    </div>
    <section v-if="!failed && !loading && data?.details_html" class="card overflow-x-auto p-5" data-testid="error-report-details">
      <p class="mb-2 text-sm font-semibold">{{ data.site_name }}</p>
      <!-- Server-generated table: all metadata and URLs escaped by the shared renderer. -->
      <div v-html="detailsHTML" />
    </section>
  </section>
</template>
