<template>
  <section data-testid="group-matrix" :data-group-id="snapshot.group_id" class="min-w-0 space-y-3 border-t border-gray-100 py-4 dark:border-dark-700">
    <header class="flex flex-wrap items-center gap-3">
      <h3 class="font-semibold">{{ groupName }}</h3>
      <span class="chip">{{ t(isHistoricalAnalysis ? 'priorityScheduling.dashboard.analysis' : 'priorityScheduling.dashboard.live') }}</span>
    </header>
    <details class="text-xs text-gray-500">
    <summary class="cursor-pointer">{{ snapshot.model }} · {{ new Date(snapshot.at).toLocaleString() }} · {{ t('priorityScheduling.reading.diagnostics') }}</summary>
    <p v-if="isHistoricalAnalysis" data-testid="priority-analysis-notice" class="mb-3 text-sm text-gray-500">{{ t(perModel ? 'priorityScheduling.analysis.modelNotice' : 'priorityScheduling.analysis.notice') }}</p>
    <p data-testid="priority-snapshot-at" class="mb-4 text-sm text-gray-500">{{ new Date(snapshot.at).toLocaleString() }} · {{ t('priorityScheduling.model') }}: {{ snapshot.model }} · {{ t('priorityScheduling.group') }}: {{ snapshot.group_id ?? '—' }} · {{ t(`priorityScheduling.modes.${snapshot.mode}`) }} · {{ t('priorityScheduling.latencyPenaltyMode') }}: {{ t(`priorityScheduling.latencyPenaltyModes.${snapshot.latency_penalty_mode || 'deprioritize'}`) }}</p>
    <p v-if="snapshot.history_status && snapshot.history_status !== 'ready'" role="status" class="text-sm text-amber-600">{{ t(`priorityScheduling.historyStates.${snapshot.history_status}`) }}</p>
    <p v-else-if="!snapshot.history_ready" class="text-sm text-amber-600">{{ t('priorityScheduling.historyPending') }}</p>
    <p v-if="snapshot.history_error && snapshot.history_ready" class="text-sm text-amber-600">{{ t('priorityScheduling.historyRetry') }}</p>
    <p v-if="snapshot.evaluated_at && snapshot.evaluated_at !== snapshot.at" data-testid="priority-evaluated-at" class="mb-3 text-xs text-gray-500">{{ t('priorityScheduling.evaluatedAt') }}: {{ new Date(snapshot.evaluated_at).toLocaleString() }}<template v-if="snapshot.history_observed_at"> · {{ t('priorityScheduling.historyObservedAt') }}: {{ new Date(snapshot.history_observed_at).toLocaleString() }}</template></p>
    <p v-if="snapshot.latency_fallback" role="status" class="mb-3 text-sm text-amber-600" data-testid="priority-latency-fallback">{{ t('priorityScheduling.latencyFallback') }}</p>
    <p class="mb-3 text-xs text-gray-500">{{ t(perModel ? 'priorityScheduling.performanceSourceModel' : 'priorityScheduling.performanceSource', { model: snapshot.model }) }} · {{ t('priorityScheduling.window_minutes') }}: {{ snapshot.window_minutes ?? '—' }} · {{ t('priorityScheduling.configRevision') }}: {{ snapshot.config_revision ?? '—' }}<template v-if="snapshot.history_window_end"> · {{ t('priorityScheduling.windowEnd') }}: {{ new Date(snapshot.history_window_end).toLocaleString() }}</template></p>
    </details>
    <div class="flex flex-wrap items-center gap-3 text-xs text-gray-500">
      <span v-for="dimension in dimensions" :key="dimension.key" class="inline-flex items-center gap-1"><i class="h-2 w-2 rounded-full" :class="dimension.color" />{{ t(`priorityScheduling.${dimension.label}`) }}</span>
      <span data-testid="candidate-status" :role="snapshotError ? 'alert' : 'status'" class="ml-auto" :class="{ 'text-red-600': snapshotError }">{{ t(snapshotError ? 'priorityScheduling.reading.stale' : refreshing ? 'priorityScheduling.reading.refreshing' : 'priorityScheduling.filters.updated') }}</span>
    </div>
    <div class="mb-3 flex flex-wrap items-center justify-between gap-3"><span class="text-sm font-medium">{{ t('priorityScheduling.account') }} ({{ candidateRows.length }})</span><label class="flex items-center gap-2 text-sm sm:hidden">{{ t('priorityScheduling.reading.pageSize') }}<select v-model.number="candidatePageSize" class="input" data-testid="candidate-mobile-size"><option v-for="size in pageSizeOptions" :key="size" :value="size">{{ size }}</option></select></label></div>
    <div v-if="candidateRows.length" data-testid="priority-candidate-scroll" class="overflow-x-auto">
    <DataTable data-testid="candidate-table" data-reading-scroll="candidates" class="reading-table candidate-table" :columns="candidateColumns" :data="candidatePageRows" row-key="account_id">
      <template #cell-account="{ row }"><div class="account-cell" :data-reading-account="row.account_id"><strong class="font-medium" :title="row.account_name">{{ row.account_name }}</strong><small class="block text-gray-400">#{{ row.account_id }}</small></div></template>
      <template #cell-tier="{ row }"><span class="chip" :data-tier="candidateTier(row)">{{ t(`priorityScheduling.dashboard.${candidateTier(row)}`) }}</span></template>
      <template #cell-score="{ row }">
        <div class="w-36 tabular-nums" :title="scoreLabel(row)">
          <strong class="text-lg">{{ row.score.toFixed(1) }}</strong>
          <div v-if="dimensions.every(part => row[part.key] != null)" role="img" :aria-label="scoreLabel(row)" data-testid="score-bar" class="mt-1 flex h-2 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700">
            <span v-for="part in dimensions" :key="part.key" :class="part.color" :style="{ width: `${25 * row[part.key]}%` }" />
          </div>
          <small class="text-gray-500">{{ scoreValues(row) }}</small>
        </div>
      </template>
      <template #cell-performance="{ row }"><AccountPerformanceCell :metrics="row.performance" :unavailable="!!snapshotError" :can-configure="false" :upstream-window-minutes="perModel ? row.error_window_minutes : undefined" :notice-user-id="auth.user?.id" /></template>

      <template #cell-load="{ row }"><div>{{ row.load_percent == null ? '—' : `${row.load_percent}%` }}</div><small class="text-gray-500">{{ row.samples }} {{ t('priorityScheduling.samples') }}</small></template>
      <template #cell-rate="{ row }"><div>{{ row.rate == null ? '—' : `${row.rate.toFixed(3)}×` }}</div><span class="chip">{{ t(`priorityScheduling.economics.${row.economics_source || 'unknown'}`) }}</span></template>
      <template #cell-profit="{ row }"><div><template v-if="row.economics_source === 'usage'"><span :class="(row.profit ?? 0) < 0 ? 'text-red-600' : 'text-emerald-600'">${{ row.profit?.toFixed(4) }} · {{ row.margin == null ? '—' : `${(row.margin * 100).toFixed(1)}%` }}</span></template><span v-else class="text-xs text-gray-500">{{ t(`priorityScheduling.economics.${row.economics_source || 'unknown'}`) }}</span></div></template>
      <template #cell-details="{ row }">
        <div class="mb-1 flex flex-wrap gap-1 whitespace-normal" data-testid="reason-chips">
          <span v-for="reason in row.reasons" :key="reason" class="chip">{{ t(`priorityScheduling.reasons.${reason}`) }}</span>
          <span v-if="row.priority_tie_breaker" class="chip">{{ t('priorityScheduling.dashboard.tie', { priority: row.priority }) }}</span>
        </div>
        <details class="text-xs text-gray-500">
          <summary class="cursor-pointer">{{ t('priorityScheduling.reading.diagnostics') }}</summary>
          <div class="diagnostic-copy mt-2 space-y-2">
            <small class="block">{{ t('priorityScheduling.priority') }}: {{ row.priority }}</small>
            <small v-if="row.bound_groups != null" class="block text-gray-400">{{ t('priorityScheduling.boundGroups') }}: {{ row.bound_groups }}</small>
            <small v-if="row.oauth_quota_role" class="block font-medium text-primary-600">{{ t(`priorityScheduling.oauthQuotaRoles.${row.oauth_quota_role}`) }}</small>
            <small v-if="row.history_status && row.history_status !== 'ready'" class="block text-amber-600">{{ t(`priorityScheduling.historyStates.${row.history_status}`) }}</small>
            <small v-if="row.latency_stopped" class="block font-medium text-red-600">{{ t('priorityScheduling.latencyPenaltyModes.stop') }}</small>
            <small v-if="row.reasons.includes('latency_above_target') && snapshot.latency_penalty_mode !== 'stop'" class="block font-medium text-amber-600">{{ t('priorityScheduling.softPenalty') }}</small>
            <small v-if="row.latency_recovery" class="block font-medium text-amber-600">{{ t('priorityScheduling.recoveryNote') }}</small>
            <small v-if="row.latency_penalty_until && !row.latency_recovery" class="block text-gray-400">{{ t('priorityScheduling.latencyPenaltyUntil') }}: {{ new Date(row.latency_penalty_until).toLocaleString() }}</small>
            <small v-if="row.selection_weight != null" class="block text-gray-400">{{ t(isHistoricalAnalysis ? 'priorityScheduling.analysis.estimatedWeight' : 'priorityScheduling.selectionWeight') }}: {{ row.selection_weight.toFixed(2) }}</small>
            <small v-if="row.exploration_eligible" class="block text-gray-400">{{ t('priorityScheduling.explorationEligible') }}</small>
            <small class="block">{{ t('priorityScheduling.baseScore') }}: {{ row.base_score?.toFixed(1) ?? '—' }} · {{ t('priorityScheduling.errorPenalty') }}: {{ row.error_penalty?.toFixed(3) ?? '—' }}</small>
            <small v-if="row.performance" class="block">{{ t('accountPerformance.samples', { tps: row.performance.tps_samples, ttft: row.performance.ttft_samples, quality: row.performance.quality_samples }) }}</small>
            <small v-if="row.performance" class="block">{{ new Date(row.performance.window_start).toLocaleString() }} – {{ new Date(row.performance.window_end).toLocaleString() }}</small>
            <div v-if="row.economics_source === 'usage'"><small class="block text-gray-400">${{ row.revenue.toFixed(4) }} − ${{ row.theoretical_cost.toFixed(4) }}</small></div>
          </div>
        </details>
      </template>
    </DataTable>
    </div><p v-else class="py-4 text-sm text-gray-500" data-testid="priority-no-candidates">{{ t('priorityScheduling.noCandidates') }}</p>
    <Pagination v-if="candidateRows.length" data-testid="candidate-pagination" :total="candidateRows.length" v-model:page="candidatePage" v-model:page-size="candidatePageSize" />
  </section>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import AccountPerformanceCell from '@/components/account/AccountPerformanceCell.vue'
import { performanceWindowMinutes } from '@/types/accountPerformance'
import { getPersistedPageSize } from '@/composables/usePersistedPageSize'
import { getConfiguredTablePageSizeOptions } from '@/utils/tablePreferences'
import type { PriorityCandidate, PrioritySnapshot } from '@/api/admin/priorityScheduling'

const props = defineProps<{ snapshot: PrioritySnapshot; groupName: string; snapshotError: boolean; refreshing: boolean }>()
const { t } = useI18n()
const auth = useAuthStore()
const perModel = computed(() => props.snapshot.performance_scope === 'model')
const isHistoricalAnalysis = computed(() => props.snapshot.selection_policy === 'read_only_analysis')
const candidatePage = ref(1)
const candidatePageSize = ref(getPersistedPageSize())
const pageSizeOptions = computed(() => [...new Set([...getConfiguredTablePageSizeOptions(), candidatePageSize.value])].sort((a, b) => a - b))
const candidateRows = computed(() => [...props.snapshot.candidates].sort((left, right) => right.score - left.score))
const candidatePageRows = computed(() => candidateRows.value.slice((candidatePage.value - 1) * candidatePageSize.value, candidatePage.value * candidatePageSize.value))
const performanceMinutes = computed(() => performanceWindowMinutes(candidateRows.value[0]?.performance))
const candidateColumns = computed(() => ['account','tier','score','performance','load','rate','details','profit'].map(key => ({
  key, label: key === 'performance' ? t(perModel.value ? 'priorityScheduling.performanceColumnModel' : 'accountPerformance.column', { minutes: performanceMinutes.value }) : t(key === 'details' ? 'priorityScheduling.dashboard.reasons' : `priorityScheduling.${key}`),
  class: ['account','score','profit','performance','details'].includes(key) ? 'w-52' : 'w-32'
})))
const dimensions = [
  { key: 'quality_score', label: 'quality_weight', color: 'bg-emerald-500' },
  { key: 'latency_score', label: 'latency_weight', color: 'bg-sky-500' },
  { key: 'throughput_score', label: 'load_weight', color: 'bg-indigo-500' },
  { key: 'cost_score', label: 'cost_weight', color: 'bg-amber-500' }
] as const
function scoreValues(row: PriorityCandidate, labels = false) {
  return dimensions.map(({ key, label }) => {
    const value = row[key]
    return `${labels ? t(`priorityScheduling.${label}`) + ': ' : ''}${value == null ? '—' : Math.round(value * 100)}`
  }).join(' · ')
}
function scoreLabel(row: PriorityCandidate) { return scoreValues(row, true) }
function candidateTier(row: PriorityCandidate) {
  if (row.latency_recovery || row.reasons.includes('latency_recovery')) return 'recovery'
  if (row.tier === 'insufficient') return 'cold'
  if (row.tier === 'eligible' || row.tier === 'degraded') return row.tier
  return 'unknown'
}
function clampPage(page: number, size: number, total: number) { return Math.max(1, Math.min(page, Math.ceil(total / size))) }
watch([candidateRows, candidatePageSize], () => { candidatePage.value = clampPage(candidatePage.value, candidatePageSize.value, candidateRows.value.length) })
</script>
<style scoped>
.chip { @apply inline-flex rounded-md bg-gray-100 px-2 py-1 text-xs font-medium text-gray-600 dark:bg-dark-700 dark:text-gray-300; }
.chip[data-tier=eligible] { @apply bg-emerald-100 text-emerald-800 dark:bg-emerald-900 dark:text-emerald-200; }
.chip[data-tier=degraded] { @apply bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200; }
.chip[data-tier=recovery], .chip[data-tier=cold] { @apply bg-sky-100 text-sky-800 dark:bg-sky-900 dark:text-sky-200; }
.reading-table { max-height: min(32rem, 55vh); max-height: min(32rem, 55dvh); overflow: auto; overscroll-behavior: contain; overflow-anchor: none; }
.reading-table :deep(table) { table-layout: fixed; min-width: 76rem; }
.candidate-table :deep(table) { min-width: 83rem; }
.account-cell { width: 10rem; max-width: 100%; overflow-wrap: anywhere; white-space: normal; }
.account-cell > strong { display: block; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.diagnostic-copy { max-width: 17rem; white-space: normal; overflow-wrap: anywhere; }
</style>
