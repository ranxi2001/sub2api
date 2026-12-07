<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OpsErrorInsightDetail, OpsErrorInsights } from '@/api/admin/ops'
import Icon from '@/components/icons/Icon.vue'

const props = defineProps<{ data: OpsErrorInsights }>()
const { t, locale } = useI18n()
const selected = ref('all')
const showAll = ref(false)
const rows = computed(() => props.data.details ?? [])
const section = (row: OpsErrorInsightDetail) => row.class === 'unknown' ? 'unknown' : row.account_id == null ? 'unassigned' : 'assigned'
const tabs = computed(() => ['all', 'assigned', 'unassigned', 'unknown'].map(key => ({
  key,
  count: rows.value.filter(row => key === 'all' || section(row) === key).length,
})))
const visibleRows = computed(() => {
  if (!showAll.value) return [...rows.value].sort((a, b) => b.count - a.count).slice(0, 3)
  return rows.value.filter(row => selected.value === 'all' || section(row) === selected.value)
})
const number = (value: number) => new Intl.NumberFormat(locale.value).format(value)
const percent = (value: number) => props.data.total ? (value / props.data.total * 100).toFixed(1) : '0.0'
const category = (row: OpsErrorInsightDetail) => ['provider', 'request', 'canceled', 'unknown', 'stream_error'].includes(row.class) ? row.class : 'platform'
const time = (value: string) => {
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? t('errorInsights.unknown') : date.toISOString().slice(0, 19).replace('T', ' ')
}
// Keep the server's fixed-window query intact, but never bind executable URLs.
const reportLink = (value?: string) => {
  if (!value || (!value.startsWith('/admin/usage?') && !/^https?:\/\//i.test(value))) return undefined
  try {
    const url = new URL(value, window.location.origin)
    return ['http:', 'https:'].includes(url.protocol) && url.pathname === '/admin/usage' && url.searchParams.get('tab') === 'errors' ? value : undefined
  } catch { return undefined }
}
</script>

<template>
  <section class="report card overflow-hidden" data-testid="error-report-details">
    <div class="flex flex-wrap items-start justify-between gap-3 px-5 py-5 sm:px-6">
      <div>
        <h3 class="text-base font-semibold text-gray-900 dark:text-white">{{ t('errorInsights.detailsTitle') }}</h3>
        <p class="mt-1 text-xs leading-5 text-gray-500 dark:text-gray-400">{{ t('errorInsights.detailsSubtitle') }}</p>
      </div>
      <a v-if="reportLink(data.report_url)" :href="reportLink(data.report_url)" class="report-link shrink-0">
        {{ t('errorInsights.allRecords') }} <Icon name="arrowRight" size="sm" aria-hidden="true" />
      </a>
    </div>

    <div v-if="showAll" class="flex flex-wrap gap-1 border-y border-gray-100 bg-gray-50/70 px-4 py-2 dark:border-dark-700 dark:bg-dark-900/30" role="group" :aria-label="t('errorInsights.sectionsLabel')">
      <button v-for="tab in tabs" :key="tab.key" type="button" :aria-pressed="selected === tab.key" :data-testid="`error-section-${tab.key}`" class="filter-button" :class="{ active: selected === tab.key }" @click="selected = tab.key">
        {{ t(`errorInsights.sections.${tab.key}`) }} <span class="ml-1.5 text-xs tabular-nums opacity-70">{{ tab.count }}</span>
      </button>
    </div>

    <div class="report-columns hidden gap-x-5 bg-gray-50/50 px-6 py-3 text-xs font-medium text-gray-500 dark:bg-dark-900/20 dark:text-gray-400 lg:grid" aria-hidden="true">
      <span>{{ t('errorInsights.accountGroup') }}</span><span>{{ t('errorInsights.model') }}</span><span>{{ t('errorInsights.errorSummary') }}</span><span>{{ t('errorInsights.http') }}</span><span class="text-right">{{ t('errorInsights.countShare') }}</span><span />
    </div>
    <div class="divide-y divide-gray-100 dark:divide-dark-700">
      <details v-for="row in visibleRows" :key="row.key" class="error-row group" data-testid="error-report-row">
        <summary class="report-columns grid cursor-pointer list-none items-center gap-x-5 gap-y-3 px-5 py-4 transition-colors hover:bg-gray-50/80 focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500 dark:hover:bg-dark-700/30 sm:px-6">
          <div class="min-w-0">
            <div class="flex items-center gap-2 text-sm font-medium text-gray-900 dark:text-gray-100">
              <span class="truncate" :title="row.account_name || t('errorInsights.unassigned')">{{ row.account_name || t('errorInsights.unassigned') }}</span>
              <span v-if="row.account_id != null" class="shrink-0 text-xs font-normal tabular-nums text-gray-400">#{{ row.account_id }}</span>
            </div>
            <p class="mt-1 truncate text-xs text-gray-500 dark:text-gray-400" :title="row.group_name">{{ row.group_name || t('errorInsights.unassigned') }}</p>
          </div>
          <div class="min-w-0 text-xs">
            <p class="break-words font-mono text-gray-700 dark:text-gray-200">{{ row.model || t('errorInsights.unknown') }}</p>
            <p class="mt-1 text-gray-400">{{ row.platform || t('errorInsights.unknown') }}</p>
          </div>
          <div class="error-summary min-w-0">
            <span class="category" :data-category="category(row)">{{ t(`errorInsights.classes.${category(row)}`) }}</span>
            <p class="mt-1.5 truncate font-mono text-xs text-gray-700 dark:text-gray-300" :title="row.code">{{ row.code || t('errorInsights.unknown') }}</p>
            <p class="mt-1 truncate text-xs text-gray-500 dark:text-gray-400" :title="row.reason">{{ row.reason || t('errorInsights.noReason') }}</p>
          </div>
          <div class="http-status flex items-center gap-1.5 font-mono text-xs tabular-nums">
            <span class="lg:hidden text-gray-400">HTTP</span>
            <span class="status" :title="t('errorInsights.clientStatus')">{{ row.client_status ?? '—' }}</span>
            <span class="text-gray-300 dark:text-gray-600" aria-hidden="true">/</span>
            <span class="status" :title="t('errorInsights.upstreamStatus')">{{ row.upstream_status ?? '—' }}</span>
          </div>
          <div class="record-count text-right tabular-nums">
            <span class="text-sm font-semibold text-gray-900 dark:text-gray-100">{{ number(row.count) }}</span>
            <span class="ml-2 text-xs text-gray-500 dark:text-gray-400">{{ percent(row.count) }}%</span>
            <div class="ml-auto mt-2 h-1 w-20 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700" aria-hidden="true"><div class="h-full rounded-full bg-primary-400" :style="{ width: `${Math.min(100, Number(percent(row.count)))}%` }" /></div>
          </div>
          <Icon name="chevronDown" size="sm" class="expand-icon text-gray-400 transition-transform group-open:rotate-180" aria-hidden="true" />
          <span class="sr-only">{{ t('errorInsights.expandDetails') }}</span>
        </summary>
        <div class="grid gap-5 border-t border-gray-100 bg-gray-50/70 px-5 py-5 dark:border-dark-700 dark:bg-dark-900/30 sm:px-6 lg:grid-cols-[minmax(0,1fr)_20rem]" data-testid="error-report-expanded">
          <div class="min-w-0 space-y-4">
            <div>
              <h4 class="detail-label">{{ t('errorInsights.reportedReason') }}</h4>
              <p class="mt-2 whitespace-pre-wrap break-words rounded-lg border border-gray-200 bg-white p-3 font-mono text-xs leading-6 text-gray-700 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-200">{{ row.reason || t('errorInsights.noReason') }}</p>
            </div>
            <p class="text-xs leading-6 text-gray-600 dark:text-gray-400"><span class="font-medium text-gray-800 dark:text-gray-200">{{ t('errorInsights.reviewHint') }} · </span>{{ t(`errorInsights.review.${category(row)}`) }}</p>
            <a v-if="reportLink(row.url)" :href="reportLink(row.url)" class="report-link" data-testid="error-record-link">{{ t('errorInsights.matchingRecords') }} <Icon name="arrowRight" size="sm" aria-hidden="true" /></a>
            <span v-else class="text-xs text-gray-400">{{ t('errorInsights.linkUnavailable') }}</span>
          </div>
          <dl class="detail-metadata space-y-3 text-xs">
            <div><dt>{{ t('errorInsights.account') }}</dt><dd class="break-words">{{ row.account_name || t('errorInsights.unassigned') }}<span v-if="row.account_id != null"> (#{{ row.account_id }})</span></dd></div>
            <div><dt>{{ t('errorInsights.firstSeen') }} · UTC</dt><dd><time :datetime="row.first_seen" :title="row.first_seen">{{ time(row.first_seen) }}</time></dd></div>
            <div><dt>{{ t('errorInsights.lastSeen') }} · UTC</dt><dd><time :datetime="row.last_seen" :title="row.last_seen">{{ time(row.last_seen) }}</time></dd></div>
            <div><dt>{{ t('errorInsights.codeSource') }}</dt><dd>{{ t(row.code_source === 'record_type' ? 'errorInsights.recordType' : row.code_source === 'reported_code' ? 'errorInsights.businessCode' : 'errorInsights.unknown') }}</dd></div>
            <div><dt>{{ t('errorInsights.group') }}</dt><dd class="break-words">{{ row.group_name || t('errorInsights.unassigned') }}<span v-if="row.group_id != null"> (#{{ row.group_id }})</span></dd></div>
            <p v-if="row.count < 5" class="text-amber-700 dark:text-amber-400">{{ t('errorInsights.lowSample') }}</p>
          </dl>
        </div>
      </details>
      <p v-if="!visibleRows.length" class="px-6 py-10 text-center text-sm text-gray-400">{{ t('common.noData') }}</p>
    </div>

    <div v-if="rows.length > 3" class="border-t border-gray-100 px-6 py-3 dark:border-dark-700">
      <button type="button" class="report-link" :aria-expanded="showAll" data-testid="error-show-all" @click="showAll = !showAll; selected = 'all'">{{ t(showAll ? 'errorInsights.showTop' : 'errorInsights.showAllGroups', { count: rows.length - 3 }) }}</button>
    </div>
    <div v-if="showAll && data.tails?.length" class="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-gray-100 px-6 py-3 text-xs text-gray-500 dark:border-dark-700 dark:text-gray-400">
      <span>{{ t('errorInsights.remaining') }}</span>
      <span v-for="tail in data.tails" :key="tail.key">{{ t(`errorInsights.sections.${['assigned', 'unassigned', 'unknown'].includes(tail.key) ? tail.key : 'all'}`) }} <strong class="ml-1 font-medium tabular-nums text-gray-700 dark:text-gray-300">{{ number(tail.count) }}</strong></span>
    </div>
    <details class="methodology border-t border-gray-100 px-6 py-4 dark:border-dark-700">
      <summary class="w-fit cursor-pointer text-xs text-gray-500 dark:text-gray-400">{{ t('errorInsights.methodology') }}</summary>
      <div class="mt-3 max-w-5xl space-y-2 text-xs leading-6 text-gray-500 dark:text-gray-400">
        <p>{{ t('errorInsights.scopeHint') }}</p><p>{{ t('errorInsights.attributionHint') }}</p><p>{{ t('errorInsights.reasonHint') }}</p>
        <p v-if="data.start_time && data.end_time" class="break-words font-mono">[{{ data.start_time }}, {{ data.end_time }}) UTC</p>
      </div>
    </details>
  </section>
</template>

<style scoped>
.report-columns { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) 1rem; }
.error-summary { grid-column: 1 / 3; grid-row: 2; }
.http-status { grid-column: 1; grid-row: 3; }
.record-count { grid-column: 2; grid-row: 3; }
.expand-icon { grid-column: 3; grid-row: 1; }
summary::-webkit-details-marker { display: none; }
@media (min-width: 1024px) {
  .report-columns { grid-template-columns: minmax(0, 1.2fr) minmax(0, .7fr) minmax(0, 1.5fr) 6.5rem 7rem 1rem; }
  .error-summary, .http-status, .record-count, .expand-icon { grid-column: auto; grid-row: auto; }
}
.filter-button { @apply rounded-lg px-3 py-2 text-xs font-medium text-gray-500 transition-colors hover:bg-white hover:text-gray-800 focus-visible:outline-primary-500 dark:text-gray-400 dark:hover:bg-dark-700 dark:hover:text-gray-100; }
.filter-button.active { @apply bg-white text-primary-700 shadow-sm ring-1 ring-gray-200/70 dark:bg-dark-700 dark:text-primary-300 dark:ring-dark-600; }
.report-link { @apply inline-flex items-center gap-1.5 rounded-md text-xs font-medium text-primary-600 hover:text-primary-700 focus-visible:outline-primary-500 dark:text-primary-400 dark:hover:text-primary-300; }
.category { @apply inline-flex rounded-md bg-gray-100 px-2 py-1 text-[11px] font-medium text-gray-600 dark:bg-dark-600 dark:text-gray-300; }
.category[data-category='provider'] { @apply bg-rose-50 text-rose-700 dark:bg-rose-500/10 dark:text-rose-300; }
.category[data-category='request'] { @apply bg-amber-50 text-amber-700 dark:bg-amber-500/10 dark:text-amber-300; }
.category[data-category='platform'] { @apply bg-indigo-50 text-indigo-700 dark:bg-indigo-500/10 dark:text-indigo-300; }
.category[data-category='stream_error'] { @apply bg-orange-50 text-orange-700 dark:bg-orange-500/10 dark:text-orange-300; }
.status { @apply rounded border border-gray-200 bg-white px-1.5 py-1 text-gray-600 dark:border-dark-600 dark:bg-dark-800 dark:text-gray-300; }
.detail-label { @apply text-xs font-medium text-gray-500 dark:text-gray-400; }
.detail-metadata dt { @apply mb-1 text-gray-400; }
.detail-metadata dd { @apply tabular-nums leading-5 text-gray-700 dark:text-gray-300; }
</style>
