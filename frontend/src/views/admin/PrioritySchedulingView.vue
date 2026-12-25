<template>
  <AppLayout>
    <div ref="readingRoot" class="min-w-0 space-y-5">
      <SmartOpsPageHeader :title="t('priorityScheduling.title')" :description="t('priorityScheduling.description')">
        <template #badges>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.prioritySchedulingDashboard" :user-id="auth.user?.id" />
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.priorityAccountPerformance" :user-id="auth.user?.id" />
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.priorityCacheWeight" :user-id="auth.user?.id" />
        </template>
      </SmartOpsPageHeader>
      <div v-if="error" role="alert" class="text-red-600">{{ error }} <button v-if="!draft" class="underline" @click="load">{{ t('priorityScheduling.retry') }}</button></div>
      <p v-if="notice" role="status" class="text-emerald-600">{{ notice }}</p>
      <p v-if="loading">{{ t('priorityScheduling.loading') }}</p>
      <form v-if="draft" class="card p-4" @submit.prevent="save">
        <fieldset :disabled="saving" class="flex min-w-0 flex-wrap items-center gap-4">
          <label class="flex cursor-pointer items-center gap-2 text-sm font-medium"><input v-model="draft.enabled" data-testid="enabled" type="checkbox" role="switch" class="peer sr-only" /><span class="toggle" />{{ t('priorityScheduling.enabled') }}</label>
          <div role="group" :aria-label="t('priorityScheduling.strategy')" data-testid="mode" class="flex flex-wrap rounded-xl bg-gray-100 p-1 dark:bg-dark-800">
            <button v-for="mode in modes" :key="mode" type="button" :data-testid="`mode-${mode}`" :aria-pressed="draft.mode === mode" class="rounded-lg px-3 py-2 text-sm font-medium" :class="draft.mode === mode ? 'bg-white text-primary-600 shadow-sm dark:bg-dark-700 dark:text-primary-300' : 'text-gray-500'" @click="draft.mode = mode">{{ t(`priorityScheduling.modes.${mode}`) }}</button>
          </div>
          <details class="relative text-sm" data-testid="groups">
            <summary class="cursor-pointer rounded-lg border px-3 py-2 dark:border-dark-700">{{ t('priorityScheduling.dashboard.scope') }} · {{ draft.group_ids.length || t('priorityScheduling.dashboard.all') }}</summary>
            <div class="card absolute left-0 z-30 mt-1 max-h-64 w-64 space-y-2 overflow-auto p-3">
              <button type="button" class="text-primary-600" @click="draft.group_ids = []">{{ t('priorityScheduling.groupHint') }}</button>
              <label v-for="id in scopeOptions" :key="id" class="flex items-center gap-2"><input v-model="draft.group_ids" type="checkbox" :value="id" />{{ groupName(id) }}</label>
            </div>
          </details>
          <button class="btn btn-primary" type="submit">{{ t(saving ? 'priorityScheduling.saving' : 'priorityScheduling.save') }}</button>
          <div class="ml-auto flex items-center gap-3">
            <label class="flex items-center gap-2 text-sm"><input v-model="autoRefresh" type="checkbox" data-testid="auto-refresh" />{{ t('priorityScheduling.dashboard.auto') }}</label>
            <button type="button" class="btn btn-secondary" :disabled="refreshing || catalogLoading" data-testid="latency-refresh" @click="refresh">{{ t('priorityScheduling.refresh') }}</button>
          </div>
        </fieldset>
        <details class="mt-4 border-t pt-3 dark:border-dark-700" data-testid="advanced-settings">
        <summary class="cursor-pointer text-sm font-semibold">{{ t('priorityScheduling.dashboard.advanced') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.priorityPerformanceScope" :user-id="auth.user?.id" compact /></summary>
        <fieldset :disabled="saving" class="mt-4 min-w-0 space-y-5">
          <div role="radiogroup" aria-labelledby="priority-performance-scope" data-testid="performance-scope">
            <span id="priority-performance-scope" class="field-title">{{ t('priorityScheduling.performanceScope.title') }}</span>
            <div class="grid gap-3 sm:grid-cols-2">
              <label v-for="scope in performanceScopes" :key="scope" class="flex cursor-pointer items-start gap-3 rounded-xl border p-3 text-sm" :class="draft.performance_scope === scope ? 'border-primary-500 bg-primary-50/50 dark:bg-primary-900/10' : 'border-gray-200 dark:border-dark-700'">
                <input v-model="draft.performance_scope" type="radio" name="priority-performance-scope" :value="scope" :data-testid="`performance-scope-${scope}`" class="mt-0.5" />
                <span class="min-w-0"><span class="font-medium">{{ t(`priorityScheduling.performanceScope.${scope}`) }}</span><small class="mt-1 block leading-5 text-gray-500">{{ t(`priorityScheduling.performanceScope.${scope}Hint`) }}</small></span>
              </label>
            </div>
          </div>
          <label class="block text-sm"><span class="flex items-center gap-3"><input v-model="draft.balance_protocols" data-testid="balance-protocols" type="checkbox" />{{ t('priorityScheduling.balanceProtocols') }}</span><small class="mt-1 block text-gray-500">{{ t('priorityScheduling.balanceProtocolsHint') }}</small></label>
          <section class="rounded-xl border border-gray-200 p-4 dark:border-dark-700">
            <label class="flex items-center gap-3 font-medium"><input v-model="draft.oauth_quota_priority" data-testid="oauth-quota-priority" type="checkbox" role="switch" />{{ t('priorityScheduling.oauthQuotaPriority') }}</label>
            <p class="mt-2 text-sm leading-6 text-gray-500">{{ t('priorityScheduling.oauthQuotaHint') }}</p>
            <label v-if="draft.oauth_quota_priority" class="mt-3 block max-w-xs"><span class="field-title">{{ t('priorityScheduling.oauthQuotaThreshold') }}</span><input v-model.number="draft.oauth_quota_threshold" data-testid="oauth-quota-threshold" type="number" min="1" max="100" step="1" required class="input w-full" /></label>
          </section>
          <div class="grid gap-5 lg:grid-cols-2">
            <section class="min-w-0 space-y-4">
              <div class="grid grid-cols-2 gap-3"><label v-for="(weight, index) in weightKeys" :key="weight"><span class="field-title">{{ t(`priorityScheduling.${weight}`) }}</span><input v-if="draft.mode === 'custom'" v-model.number="draft[weight]" type="number" min="0" max="100" step="0.1" required class="input w-full" /><div v-else class="rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-800">{{ presetWeights[index] }}</div></label></div>
              <label class="block">
                <span class="field-title">{{ t('priorityScheduling.cache_weight') }} <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.priorityCacheWeight" :user-id="auth.user?.id" compact /></span>
                <input v-model.number="draft.cache_weight" data-testid="cache-weight" type="number" min="0" max="100" step="0.1" required class="input w-full" />
              </label>
              <p data-testid="cache-weight-hint" class="text-xs leading-5 text-gray-500">{{ t('priorityScheduling.cacheWeightHint') }}</p>
              <p class="text-sm leading-6 text-gray-500">{{ t('priorityScheduling.rule') }}</p>
              <p class="text-xs leading-5 text-gray-500">{{ t('priorityScheduling.costHint') }}</p>
              <label><span class="field-title">{{ t('priorityScheduling.error_rate_weight') }}</span><input v-model.number="draft.error_rate_weight" data-testid="error-rate-weight" type="number" min="0" max="100" step="1" required class="input w-full" /></label>
              <p class="text-xs leading-5 text-gray-500">{{ t('priorityScheduling.errorRateHint') }}</p>
            </section>
            <section>
              <label class="mb-3 block"><span class="field-title">{{ t('priorityScheduling.latencyPenaltyMode') }}</span><select v-model="draft.latency_penalty_mode" data-testid="latency-penalty-mode" class="input w-full"><option value="deprioritize">{{ t('priorityScheduling.latencyPenaltyModes.deprioritize') }}</option><option value="stop">{{ t('priorityScheduling.latencyPenaltyModes.stop') }}</option></select><small class="mt-2 block text-gray-500">{{ t('priorityScheduling.latencyPenaltyModeHint') }}</small></label>

              <h2 class="mb-3 font-medium">{{ t('priorityScheduling.thresholds') }}</h2><div class="grid gap-3 sm:grid-cols-2"><label v-for="field in fields" :key="field.key"><span class="field-title">{{ t(`priorityScheduling.${field.key}`) }} <NewFeatureBadge v-if="field.key === 'target_tps'" :notice-id="NEW_FEATURE_NOTICES.priorityAccountPerformance" :user-id="auth.user?.id" compact /></span><input v-model.number="draft[field.key]" type="number" :data-testid="field.key" :min="field.min" :max="field.max" step="1" required class="input w-full" /></label></div></section>
          </div>
          <label class="block"><span class="field-title">{{ t('priorityScheduling.models') }}</span><textarea v-model="modelsText" class="input w-full" rows="3" /><small class="text-gray-500">{{ t('priorityScheduling.modelHint') }}</small></label>
          <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label><span class="field-title">{{ t('priorityScheduling.latencyPercentile') }}</span><select v-model.number="draft.latency_percentile" data-testid="latency-percentile" class="input w-full"><option v-for="value in [50,70,90,95]" :key="value" :value="value">P{{ value }}</option></select></label>
            <label><span class="field-title">{{ t('priorityScheduling.latencyMeasurement') }}</span><select v-model="draft.latency_measurement" data-testid="latency-measurement" class="input w-full"><option value="legacy_forward">{{ t('priorityScheduling.legacyForward') }}</option><option value="attributed_v1">{{ t('priorityScheduling.attributedV1') }}</option></select></label>
          </div>
          <button class="btn btn-primary" type="submit">{{ t(saving ? 'priorityScheduling.saving' : 'priorityScheduling.save') }}</button>
        </fieldset>
        </details>
      </form>
      <section class="card grid gap-3 p-4 sm:grid-cols-3" data-testid="priority-filters">
        <label class="min-w-0"><span class="field-title">{{ t('priorityScheduling.model') }}</span><Select v-model="selectedModel" data-testid="priority-model-filter" :disabled="!initialized" :options="modelOptions" :searchable="true" :creatable="true" :aria-label="t('priorityScheduling.model')" /></label>
        <label class="min-w-0"><span class="field-title">{{ t('priorityScheduling.group') }}</span><Select v-model="selectedGroup" data-testid="priority-group-filter" :disabled="!initialized" :options="groupOptions" :searchable="true" :aria-label="t('priorityScheduling.group')" /></label>
        <label><span class="field-title">{{ t('priorityScheduling.window_minutes') }}</span><select id="priority-profit-window" v-model.number="financeMinutes" :disabled="!initialized" class="input w-full" data-testid="latency-window"><option v-for="minutes in windowOptions" :key="minutes" :value="minutes">{{ minutes }}</option></select></label>
        <p v-if="catalogError" class="text-sm text-red-600 sm:col-span-2 lg:col-span-4" role="alert">{{ t('priorityScheduling.filters.catalogError') }}</p>
      </section>
      <section class="card p-5">
        <header class="flex flex-wrap items-center justify-between gap-3"><h2 class="text-lg font-semibold">{{ t('priorityScheduling.filters.candidates') }}</h2><button class="btn btn-secondary" :disabled="recomputeLoading" data-testid="recompute" @click="recompute">{{ t(recomputeLoading ? 'priorityScheduling.recompute.running' : 'priorityScheduling.filters.recomputeLatest') }}</button></header>
        <p v-if="recomputeError" role="alert" class="mt-3 text-red-600">{{ recomputeError }}</p>
        <details class="my-3 text-xs text-gray-500"><summary class="cursor-pointer">{{ t('priorityScheduling.reading.diagnostics') }}</summary><p class="mt-2 leading-5">{{ t('priorityScheduling.filters.analysisHint') }}</p></details>
        <p v-if="!snapshot" data-testid="snapshot-initial-state" :role="snapshotError ? 'alert' : 'status'" class="py-8 text-center text-sm text-gray-500">{{ t(snapshotError ? 'priorityScheduling.error' : refreshing ? 'priorityScheduling.loading' : 'priorityScheduling.filters.choose') }}</p>
        <PriorityAccountMatrix v-for="entry in matrices" :key="displayScope(entry.snapshot)" :snapshot="entry.snapshot" :group-name="groupName(entry.snapshot.group_id)" :refreshing="refreshing" :snapshot-error="entry.stale" />
        <p v-for="id in failedGroups" :key="id" role="alert" class="text-sm text-red-600">{{ groupName(id) }} · {{ t('priorityScheduling.error') }}</p>
        <section v-if="recomputeResult" class="mt-5 border-t border-gray-100 pt-4 dark:border-dark-700" data-testid="recompute-diff">
          <header class="flex flex-wrap items-center justify-between gap-2">
            <h3 class="font-medium">{{ t('priorityScheduling.recompute.title') }}</h3>
            <button v-if="recomputeCanClearSticky" class="btn btn-secondary" :disabled="stickyLoading || !changedDiffRows.length" data-testid="clear-changed-sticky" @click="clearChangedSticky">{{ t('priorityScheduling.recompute.clearChanged') }}</button>
          </header>
          <p class="my-2 text-xs text-gray-500" data-testid="recompute-scope">{{ t('priorityScheduling.recompute.scope', { model: recomputeResult.before?.model ?? '—', group: recomputeResult.before?.group_id ?? '—', accounts: changedDiffRows.map(row => `${row.account_name} (#${row.account_id})`).join(', ') || '—' }) }}</p>
          <p class="my-2 text-xs leading-5 text-gray-500">{{ t('priorityScheduling.recompute.hint') }}</p>
          <p v-if="recomputeResult.timed_out" class="text-amber-600">{{ t('priorityScheduling.recompute.timedOut') }}</p>
          <p v-if="!changedDiffRows.length" class="text-sm text-gray-500">{{ t('priorityScheduling.recompute.noChange') }}</p>
          <div v-else class="overflow-x-auto">
            <table class="w-full whitespace-nowrap text-left text-sm">
              <thead><tr><th v-for="key in ['account','rank','score','weight','tier','average','errors']" :key="key" class="px-3 py-2 text-xs font-medium text-gray-500">{{ t(`priorityScheduling.recompute.${key}`) }}</th></tr></thead>
              <tbody>
                <tr v-for="row in changedDiffRows" :key="row.account_id" class="border-t border-gray-100 dark:border-dark-700">
                  <td class="px-3 py-2"><strong class="font-medium">{{ row.account_name }}</strong><small class="block text-gray-400">#{{ row.account_id }}</small></td>
                  <td class="px-3 py-2 tabular-nums">{{ row.old_rank || '—' }} → {{ row.new_rank || '—' }}</td>
                  <td class="px-3 py-2 tabular-nums">{{ row.old_score.toFixed(1) }} → {{ row.new_score.toFixed(1) }}</td>
                  <td class="px-3 py-2 tabular-nums">{{ row.old_weight.toFixed(2) }} → {{ row.new_weight.toFixed(2) }}</td>
                  <td class="px-3 py-2">{{ tierLabel(row.new_tier) }}</td>
                  <td class="px-3 py-2 tabular-nums">{{ formatMs(row.old_avg_ttft_ms) }} → {{ formatMs(row.new_avg_ttft_ms) }}</td>
                  <td class="px-3 py-2 tabular-nums">{{ row.old_error_samples }} → {{ row.new_error_samples }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </section>
      </section>
      <details ref="latencyPanel" class="card p-5" data-testid="latency-panel" @toggle="toggleLatency">
        <summary class="cursor-pointer font-semibold">{{ t('priorityScheduling.latencyPanel.title') }}</summary>
        <p class="my-3 text-sm text-gray-500">{{ t('priorityScheduling.dashboard.latencyHint') }}</p>
        <button type="button" class="btn btn-secondary" :disabled="latencyLoading" data-testid="refresh-latency" @click="loadLatency">{{ t('priorityScheduling.latencyPanel.refresh') }}</button>
        <p v-if="latencyError" role="alert" class="text-red-600">{{ t('priorityScheduling.latencyPanel.error') }}</p>
        <template v-if="latency">
          <p class="my-3 text-sm">{{ groupName(latency.group_id) }} · {{ latency.model }} · {{ new Date(latency.at).toLocaleString() }}</p>
          <p v-if="!latency.accounts.length">{{ t('priorityScheduling.latencyPanel.empty') }}</p>
          <details v-for="account in latency.accounts" :key="account.account_id" class="border-t py-3 text-sm dark:border-dark-700">
            <summary class="cursor-pointer">{{ account.account_name }} · {{ account.samples }} {{ t('priorityScheduling.samples') }} · {{ t('priorityScheduling.recompute.average') }} {{ formatMs(account.mean_ttft_ms) }} · {{ t('priorityScheduling.latencyPanel.errors') }} {{ account.error_samples }}</summary>
            <div class="overflow-auto"><table class="mt-2 w-full whitespace-nowrap text-left"><thead><tr><th v-for="key in ['window','samples','p50','p90','p99','slow','errors']" :key="key" class="p-2">{{ t(`priorityScheduling.latencyPanel.${key}`) }}</th></tr></thead>
              <tbody><tr v-for="bucket in account.buckets" :key="bucket.bucket"><td class="p-2">{{ new Date(bucket.bucket).toLocaleString() }}</td><td>{{ bucket.samples }}</td><td>{{ formatMs(bucket.p50_ttft_ms) }}</td><td>{{ formatMs(bucket.p90_ttft_ms) }}</td><td>{{ formatMs(bucket.p99_ttft_ms) }}</td><td>{{ bucket.slow_samples }}</td><td>{{ bucket.error_samples }}</td></tr></tbody>
            </table></div>
          </details>
        </template>
      </details>
      <section class="card p-5" data-testid="sticky-panel">
        <header class="flex flex-wrap items-center justify-between gap-3">
          <h2 class="text-lg font-semibold">{{ t('priorityScheduling.sticky.title') }}</h2>
          <div class="flex flex-wrap items-center gap-2">
            <label class="flex items-center gap-2 text-sm">{{ t('priorityScheduling.sticky.group') }}<input v-model.number="stickyGroupID" type="number" min="1" class="input w-24" data-testid="sticky-group" /></label>
            <button class="btn btn-secondary" :disabled="stickyLoading" data-testid="sticky-refresh" @click="loadSticky()">{{ t('priorityScheduling.sticky.refresh') }}</button>
            <button class="btn btn-secondary" :disabled="stickyLoading || !stickyVisible?.total" data-testid="sticky-clear-all" @click="clearDisplayedSticky">{{ t('priorityScheduling.sticky.clearAll') }}</button>
          </div>
        </header>
        <p class="my-3 text-xs leading-5 text-gray-500">{{ t('priorityScheduling.sticky.hint') }}</p>
        <p v-if="stickyVisible" class="mb-3 text-xs text-gray-500" data-testid="sticky-scope-account">{{ t('priorityScheduling.sticky.scopeAccount', { group: stickyVisible.group_id, accounts: stickyVisible.by_account.map(row => `${accountName(row.account_id)} (#${row.account_id})`).join(', ') || '—' }) }}</p>
        <p v-if="stickyError" role="alert" class="text-red-600">{{ stickyError }}</p>
        <p v-if="stickyNotice" role="status" class="text-emerald-600">{{ stickyNotice }}</p>
        <p v-if="stickyLoading" class="text-sm text-gray-500">{{ t('priorityScheduling.loading') }}</p>
        <template v-else-if="stickyVisible">
          <p class="mb-3 text-sm text-gray-500" data-testid="sticky-scope">{{ t('priorityScheduling.sticky.total', { count: stickyVisible.total }) }} · {{ t('priorityScheduling.group') }}: {{ stickyVisible.group_id }}</p>
          <div v-if="stickyVisible.by_account.length" class="overflow-x-auto">
            <table class="w-full whitespace-nowrap text-left text-sm">
              <thead><tr><th class="px-3 py-2 text-xs font-medium text-gray-500">{{ t('priorityScheduling.account') }}</th><th class="px-3 py-2 text-xs font-medium text-gray-500">{{ t('priorityScheduling.sticky.count') }}</th><th class="px-3 py-2"></th></tr></thead>
              <tbody>
                <tr v-for="row in stickyVisible.by_account" :key="row.account_id" class="border-t border-gray-100 dark:border-dark-700">
                  <td class="px-3 py-2"><strong class="font-medium">{{ accountName(row.account_id) }}</strong><small class="block text-gray-400">#{{ row.account_id }}</small></td>
                  <td class="px-3 py-2 tabular-nums">{{ row.count }}</td>
                  <td class="px-3 py-2 text-right"><button class="btn btn-secondary" :disabled="stickyLoading" :data-testid="`sticky-clear-${row.account_id}`" @click="clearStickyAccount(row.account_id)">{{ t('priorityScheduling.sticky.clear') }}</button></td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="py-4 text-center text-sm text-gray-500">{{ t('priorityScheduling.sticky.empty') }}</p>
        </template>
        <p v-else class="py-4 text-center text-sm text-gray-500">{{ t('priorityScheduling.sticky.loadHint') }}</p>
      </section>
      <UpstreamPools :user-id="auth.user?.id" />
    </div>
  </AppLayout>
</template>
<script setup lang="ts">
import UpstreamPools from '@/components/admin/operations/UpstreamPools.vue'
import { nextTick, computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import AppLayout from '@/components/layout/AppLayout.vue'
import PriorityAccountMatrix from './PriorityAccountMatrix.vue'
import Select from '@/components/common/Select.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { getAll as getGroups } from '@/api/admin/groups'
import SmartOpsPageHeader from '@/components/admin/operations/SmartOpsPageHeader.vue'
import {
  getPriorityConfig, savePriorityConfig, getPrioritySnapshot, getPriorityAnalysis, getPriorityModels,
  recomputePriorityScheduling, getPriorityStickyBindings, clearPriorityStickyBindings,
  getPriorityLatency, type PrioritySchedulingConfig, type PrioritySnapshot, type PriorityLatencySeries,
  type PrioritySchedulingRecomputeResult, type PriorityStickyBindings,
} from '@/api/admin/priorityScheduling'
const { t } = useI18n(), auth = useAuthStore()
const draft = ref<PrioritySchedulingConfig | null>(null)
const matrices = ref<{ snapshot: PrioritySnapshot; stale: boolean }[]>([])
const snapshot = computed(() => matrices.value[0]?.snapshot)
const failedGroups = ref<number[]>([])
const savedGroups = ref<number[]>([])
const autoRefresh = ref(true)
const mutationSnapshot = ref<PrioritySnapshot | null>(null)
const selectedModel = ref(''), selectedGroup = ref(0)
const catalogLoading = ref(false), catalogError = ref(false)
const availableModels = ref<string[]>([]), availableGroups = ref<{ id: number; name: string }[]>([])
const modelOptions = computed(() => [...new Set([...availableModels.value, ...(selectedModel.value ? [selectedModel.value] : [])])].sort().map(value => ({ value, label: value })))
function groupName(id: number | null) {
  if (!id) return t('priorityScheduling.filters.ungrouped')
  const name = availableGroups.value.find(group => group.id === id)?.name
  return name ? `${name} (#${id})` : `#${id}`
}
const scopeOptions = computed(() => [...new Set([...availableGroups.value.map(group => group.id), ...savedGroups.value])])
const scopedGroups = computed(() => {
  const ids = availableGroups.value.map(group => group.id)
  return savedGroups.value.length ? savedGroups.value.filter(id => ids.includes(id)) : ids
})
const groupOptions = computed(() => [{ value: -1, label: t('priorityScheduling.dashboard.scope') }, { value: 0, label: groupName(0) }, ...availableGroups.value.map(group => ({ value: group.id, label: groupName(group.id) }))])
const scopeQuery = (id: number) => ({ model: selectedModel.value, ...(id > 0 ? { group_id: id } : {}), minutes: financeMinutes.value })
const scopeKey = () => JSON.stringify([auth.user?.id, auth.user?.role, selectedModel.value, selectedGroup.value, financeMinutes.value])
const modelsText = ref(''), error = ref(''), snapshotError = ref(''), notice = ref('')
const loading = ref(false), saving = ref(false), refreshing = ref(false)
const financeMinutes = ref(60)
const savedMinutes = ref(60)
const windowOptions = computed(() => [...new Set([15, 60, 180, savedMinutes.value, financeMinutes.value])].sort((left, right) => left - right))
const recomputeResult = ref<PrioritySchedulingRecomputeResult | null>(null), recomputeLoading = ref(false), recomputeError = ref('')
const stickyGroupID = ref(2), sticky = ref<PriorityStickyBindings | null>(null), stickyLoading = ref(false), stickyError = ref(''), stickyNotice = ref('')
const modes = ['cost', 'balanced', 'quality', 'custom'] as const
const presets = { quality: [40,35,20,5], balanced: [30,25,25,20], cost: [20,15,20,45] }
function currentMode(mode: PrioritySchedulingConfig['mode']) {
  return mode === 'profit' ? 'cost' : mode === 'experience' ? 'quality' : mode
}
const presetWeights = computed(() => {
  const mode = currentMode(draft.value?.mode ?? 'balanced')
  return mode === 'custom' ? [] : presets[mode]
})
const performanceScopes = ['model', 'account'] as const
const weightKeys = ['quality_weight','latency_weight','load_weight','cost_weight'] as const
const fields = [
  { key: 'target_ttft_ms', min: 100, max: 120000 }, { key: 'target_tps', min: 0, max: 1000000 },
  { key: 'min_quality_percent', min: 0, max: 100 }, { key: 'window_minutes', min: 5, max: 1440 },
  { key: 'min_samples', min: 1, max: 1000 }, { key: 'max_load_percent', min: 10, max: 100 },
  { key: 'quality_max_age_hours', min: 1, max: 168 }, { key: 'latency_penalty_minutes', min: 0, max: 1440 },
  { key: 'recovery_exploration_percent', min: 0, max: 10 }, { key: 'error_rate_window_minutes', min: 1, max: 60 },
  { key: 'error_rate_prior_samples', min: 1, max: 1000 }
] as const
let alive = true, generation = 0, recomputeRequestGeneration = 0, stickyRequestGeneration = 0, snapshotRequestGeneration = 0
let catalogRequestGeneration = 0
let historyTimer: ReturnType<typeof setTimeout> | undefined
let analysisController: AbortController | undefined
let catalogController: AbortController | undefined
function invalidateCatalog() {
  catalogRequestGeneration++
  catalogController?.abort(); catalogController = undefined
}
function stopHistoryRefresh() { clearTimeout(historyTimer); historyTimer = undefined }
function invalidateAnalysis() {
  stopHistoryRefresh(); snapshotRequestGeneration++
  analysisController?.abort(); analysisController = undefined
  refreshing.value = false
}
const active = (version: number) => alive && generation === version
const readingRoot = ref<HTMLElement | null>(null)
// Capture both scroll axes and the first visible account before a reactive patch.
// Do not move a reader who scrolled again while Vue was patching.
function readingAnchors(el: HTMLElement) {
  const rows = [...el.querySelectorAll<HTMLElement>('[data-row-id]')]
  return rows.length ? rows : [...el.querySelectorAll<HTMLElement>('[data-field="account"] [data-reading-account]')].map(anchor => {
    // The responsive DataTable puts the account slot inside a field/value/card.
    // Anchor the whole card so reading below its title keeps the same account.
    const card = anchor.closest('[data-field]')?.parentElement?.parentElement
    if (card && el.contains(card)) { card.dataset.readingAccount = anchor.dataset.readingAccount; return card }
    return anchor
  })
}
function readingRestore() {
  const saved = [...(readingRoot.value?.querySelectorAll<HTMLElement>('[data-reading-scroll]') ?? [])].map(el => {
    const bounds = el.getBoundingClientRect()
    const rows = readingAnchors(el)
    const row = rows.find(item => item.getBoundingClientRect().bottom > bounds.top + 48) ?? rows.at(-1)
    return { el, left: el.scrollLeft, top: el.scrollTop, id: row?.dataset.rowId ?? row?.dataset.readingAccount, offset: row ? row.getBoundingClientRect().top - bounds.top : 0 }
  })
  return async () => {
    await nextTick()
    for (const item of saved.reverse()) {
      if (!item.el.isConnected) continue
      item.el.scrollLeft = item.left
      const anchor = readingAnchors(item.el).find(row => (row.dataset.rowId ?? row.dataset.readingAccount) === item.id)
      if (item.el.scrollTop === item.top && anchor) item.el.scrollTop += anchor.getBoundingClientRect().top - item.el.getBoundingClientRect().top - item.offset
    }
  }
}
function displayScope(value: PrioritySnapshot | null | undefined) {
  if (!value) return ''
  return JSON.stringify([auth.user?.id, auth.user?.role, value.model, value.group_id, value.config_revision, value.mode, value.selection_policy, value.window_minutes, value.min_samples, value.latency_percentile, value.latency_measurement, value.latency_penalty_mode])
}
const canRead = () => alive && auth.user?.role === 'admin'

const changedDiffRows = computed(() => (recomputeResult.value?.diff ?? []).filter(row => row.changed))
const stickyVisible = computed(() => sticky.value?.group_id === Number(stickyGroupID.value) ? sticky.value : null)
function snapshotScope(value: PrioritySnapshot | null | undefined) {
  if (!value) return ''
  const ids = value.candidates.map(row => row.account_id).sort((a, b) => a - b).join(',')
  return [value.at, value.model, value.group_id ?? '', value.config_revision ?? '', ids].join('|')
}
const recomputeCanClearSticky = computed(() => {
  const result = recomputeResult.value
  return !!result && !result.timed_out && !!result.before && !!result.after &&
    result.after.group_id != null && result.after.group_id > 0 &&
    snapshotScope(result.before) === snapshotScope(result.after) && snapshotScope(result.after) === snapshotScope(mutationSnapshot.value) &&
    result.after.history_status === 'ready' && result.after.history_ready && !result.after.history_refreshing && !result.after.history_error
})
function formatMs(value?: number | null) { return value != null && value >= 0 ? `${Math.round(value)} ms` : '—' }
function tierLabel(tier?: string) {
  return t(`priorityScheduling.tiers.${tier || 'insufficient'}`)
}
const accountNames = computed(() => new Map(matrices.value.flatMap(entry => entry.snapshot.candidates.map(row => [row.account_id, row.account_name] as const))))
function accountName(accountID: number) { return accountNames.value.get(accountID) ?? `#${accountID}` }
async function load() {
  if (!canRead() || loading.value) return
  const version = generation; loading.value = true; error.value = ''
  try {
    const config = await getPriorityConfig()
    if (!active(version)) return
    const { teams: _legacyTeams, ...currentConfig } = config as PrioritySchedulingConfig & { teams?: unknown }
    draft.value = { ...currentConfig, mode: currentMode(config.mode), group_ids: config.group_ids ?? [], performance_scope: currentConfig.performance_scope ?? 'model', cache_weight: currentConfig.cache_weight ?? 0, target_tps: currentConfig.target_tps ?? 30, error_rate_weight: currentConfig.error_rate_weight ?? 0, error_rate_window_minutes: currentConfig.error_rate_window_minutes ?? 10, error_rate_prior_samples: currentConfig.error_rate_prior_samples ?? 5, latency_percentile: currentConfig.latency_percentile ?? 90, latency_measurement: currentConfig.latency_measurement ?? 'legacy_forward', recovery_exploration_percent: currentConfig.recovery_exploration_percent ?? 0, latency_penalty_mode: currentConfig.latency_penalty_mode ?? 'deprioritize', latency_penalty_minutes: currentConfig.latency_penalty_minutes ?? 10, balance_protocols: currentConfig.balance_protocols ?? true, oauth_quota_priority: currentConfig.oauth_quota_priority ?? false, oauth_quota_threshold: currentConfig.oauth_quota_threshold ?? 90 }
    savedGroups.value = [...draft.value.group_ids]
    savedMinutes.value = financeMinutes.value = config.window_minutes
    modelsText.value = (config.models ?? []).join('\n')
    const configuredGroup = config.group_ids?.[0]
    if (configuredGroup && configuredGroup > 0) stickyGroupID.value = configuredGroup
  } catch { if (active(version)) error.value = t('priorityScheduling.error') }
  finally { if (active(version)) loading.value = false }
}
async function save() {
  if (!canRead() || !draft.value || saving.value) return
  const ids = draft.value.group_ids
  if (ids.some(id => !Number.isSafeInteger(id) || id <= 0)) { error.value = t('priorityScheduling.invalid'); return }
  const version = generation; saving.value = true; error.value = ''; notice.value = ''
  const submitted = JSON.parse(JSON.stringify(draft.value)) as PrioritySchedulingConfig
  const submittedModels = modelsText.value
  try {
    const config = await savePriorityConfig({ ...submitted, group_ids: [...new Set(ids)], models: [...new Set(submittedModels.split('\n').map(v => v.trim()).filter(Boolean))] })
    if (active(version) && draft.value) {
      // Apply normalization only to fields the user has not edited since PUT.
      const newer = Object.fromEntries(Object.entries(draft.value).filter(([key, value]) => JSON.stringify(value) !== JSON.stringify(submitted[key as keyof PrioritySchedulingConfig])))
      draft.value = { ...config, ...newer }
      const scopeChanged = JSON.stringify(savedGroups.value) !== JSON.stringify(config.group_ids)
      savedGroups.value = [...(config.group_ids ?? [])]
      const followWindow = financeMinutes.value === savedMinutes.value
      savedMinutes.value = config.window_minutes
      if (modelsText.value === submittedModels) modelsText.value = (config.models ?? []).join('\n')
      invalidateAnalysis()
      recomputeRequestGeneration++; recomputeResult.value = null; mutationSnapshot.value = null
      notice.value = t('priorityScheduling.saved')
      if (followWindow) financeMinutes.value = savedMinutes.value
      if (scopeChanged && selectedGroup.value !== -1) selectedGroup.value = -1
      else { void loadCatalog(); void loadSnapshot() }
    }
  } catch { if (active(version)) error.value = t('priorityScheduling.error') }
  finally { if (active(version)) saving.value = false }
}
async function loadCatalog(initial = false) {
  if (!canRead()) return
  invalidateCatalog()
  const version = generation, request = ++catalogRequestGeneration
  let group = selectedGroup.value
  const controller = new AbortController(); catalogController = controller
  catalogLoading.value = true; catalogError.value = false
  try {
    const [openaiGroups, compositeGroups, latest] = await Promise.all([
      getGroups('openai', controller.signal), getGroups('composite', controller.signal),
      initial ? getPrioritySnapshot(controller.signal).catch(() => null) : null,
    ])
    if (!active(version) || request !== catalogRequestGeneration || group !== selectedGroup.value) return
    availableGroups.value = [...new Map([...openaiGroups, ...compositeGroups].map(group => [group.id, group])).values()]
    if (initial && !initialized.value) {
      const configuredGroup = draft.value?.group_ids?.find(id => availableGroups.value.some(group => group.id === id))
      selectedGroup.value = group = scopedGroups.value.length > 1 ? -1 : configuredGroup ?? openaiGroups.find(group => /gpt/i.test(group.name))?.id ?? openaiGroups[0]?.id ?? scopedGroups.value[0] ?? 0
    }
    const ids = group === -1 ? scopedGroups.value : [group]
    const catalogModels: string[] = []
    for (let start = 0; start < ids.length; start += 2) {
      const catalogs = await Promise.allSettled(ids.slice(start, start + 2).map(id => getPriorityModels(id || undefined, controller.signal)))
      if (!active(version) || request !== catalogRequestGeneration || group !== selectedGroup.value) return
      for (const catalog of catalogs) {
        if (catalog.status === 'fulfilled') catalogModels.push(...catalog.value)
        else catalogError.value = true
      }
    }
    availableModels.value = [...new Set(catalogModels)]
    if (initial && !selectedModel.value) {
      const models = draft.value?.models ?? []
      const inScope = latest && ids.includes(latest.group_id ?? 0) && latest.window_minutes === savedMinutes.value &&
        (!models.length || models.includes(latest.model))
      selectedModel.value = inScope ? latest.model : models.find(model => catalogModels.includes(model)) ?? catalogModels[0] ?? ''
    }
    return latest
  } catch {
    // Promise.all can fail before its sibling requests finish. Keep those reads
    // from escaping the scope/lifecycle cancellation boundary.
    controller.abort()
    if (active(version) && request === catalogRequestGeneration) catalogError.value = true
  }
  finally {
    if (catalogController === controller) catalogController = undefined
    if (active(version) && request === catalogRequestGeneration) catalogLoading.value = false
  }
}
async function refresh() {
  if (!canRead() || !initialized.value) return
  stopHistoryRefresh()
  recomputeRequestGeneration++; recomputeResult.value = null
  if (!selectedModel.value || catalogError.value) await loadCatalog(!selectedModel.value)
  await loadSnapshot()
}
function validAnalysis(value: Awaited<ReturnType<typeof getPriorityAnalysis>>, query: ReturnType<typeof scopeQuery>) {
  const current = value?.snapshot
  return !!current && current.model === query.model && current.group_id === (query.group_id ?? null) && current.window_minutes === query.minutes &&
    current.history_ready && !current.history_error && current.history_status === 'ready'
}
async function loadSnapshot(initialSnapshot?: PrioritySnapshot | null) {
  if (!canRead() || refreshing.value) return
  const request = ++snapshotRequestGeneration, key = scopeKey()
  const ids = selectedGroup.value === -1 ? scopedGroups.value : [selectedGroup.value]
  const queries = ids.map(scopeQuery)
  recomputeRequestGeneration++; recomputeLoading.value = false
  const version = generation; refreshing.value = true; snapshotError.value = ''
  const controller = new AbortController(); analysisController = controller
  try {
    const results = new Map<number, PrioritySnapshot>()
    const read = async (query: ReturnType<typeof scopeQuery>) => {
      if (!query.model) return
      const result = await getPriorityAnalysis(query, controller.signal)
      if (validAnalysis(result, query)) results.set(query.group_id ?? 0, result.snapshot)
    }
    const readGroups = async () => {
      for (let start = 0; start < queries.length && !controller.signal.aborted; start += 2) {
        await Promise.allSettled(queries.slice(start, start + 2).map(read))
      }
    }
    const [, latest] = await Promise.all([readGroups(), initialSnapshot === undefined ? getPrioritySnapshot(controller.signal).catch(() => null) : initialSnapshot])
    if (!active(version) || request !== snapshotRequestGeneration || key !== scopeKey()) return
    if (latest && ids.includes(latest.group_id ?? 0)) {
      const id = latest.group_id ?? 0
      const analysis = results.get(id)
      if (!selectedModel.value || (latest.model === selectedModel.value && latest.window_minutes === financeMinutes.value &&
        (!analysis || (latest.config_revision === analysis.config_revision && latest.history_ready)))) {
        results.set(id, latest)
      }
    }
    const restore = readingRestore()
    const previous = new Map(matrices.value.map(entry => [entry.snapshot.group_id ?? 0, entry.snapshot]))
    failedGroups.value = ids.filter(id => !results.has(id) && !previous.has(id) && selectedModel.value)
    matrices.value = ids.flatMap(id => {
      const current = results.get(id) ?? previous.get(id)
      return current ? [{ snapshot: current, stale: !results.has(id) }] : []
    })
    if (failedGroups.value.length) snapshotError.value = t('priorityScheduling.error')
    void restore()
  } finally {
    if (analysisController === controller) analysisController = undefined
    if (active(version) && request === snapshotRequestGeneration) {
      refreshing.value = false
      scheduleHistoryRefresh(version)
    }
  }
}
function scheduleHistoryRefresh(version: number) {
  stopHistoryRefresh()
  if (!autoRefresh.value || !canRead() || !active(version)) return
  historyTimer = setTimeout(() => {
    if (!active(version)) return
    if (document.visibilityState === 'hidden' || recomputeLoading.value) { scheduleHistoryRefresh(version); return }
    void loadSnapshot()
  }, 30000)
}
watch(autoRefresh, () => scheduleHistoryRefresh(generation))
const latency = ref<PriorityLatencySeries | null>(null), latencyLoading = ref(false), latencyError = ref(false)
const latencyPanel = ref<HTMLDetailsElement>()
let latencyRequest = 0
watch(financeMinutes, () => {
  latencyRequest++
  latency.value = null
  latencyLoading.value = latencyError.value = false
  if (latencyPanel.value?.open) void loadLatency()
})
function toggleLatency(event: Event) {
  if ((event.target as HTMLDetailsElement).open) void loadLatency()
}
async function loadLatency() {
  if (!canRead() || latencyLoading.value) return
  const version = generation, request = ++latencyRequest, minutes = financeMinutes.value
  latencyLoading.value = true; latencyError.value = false
  try {
    const result = await getPriorityLatency(minutes)
    if (active(version) && request === latencyRequest) latency.value = result
  } catch {
    if (active(version) && request === latencyRequest) latencyError.value = true
  } finally {
    if (active(version) && request === latencyRequest) latencyLoading.value = false
  }
}
async function loadSticky(requestedGroupID?: number) {
  if (!canRead()) return
  if (requestedGroupID != null && requestedGroupID > 0) stickyGroupID.value = requestedGroupID
  const groupID = Number(stickyGroupID.value)
  if (!Number.isSafeInteger(groupID) || groupID <= 0) { stickyError.value = t('priorityScheduling.sticky.invalidGroup'); return }
  const version = generation, request = ++stickyRequestGeneration
  stickyLoading.value = true; stickyError.value = ''; stickyNotice.value = ''
  try {
    const value = await getPriorityStickyBindings(groupID)
    if (active(version) && request === stickyRequestGeneration) {
      if (value.group_id !== groupID) { sticky.value = null; stickyError.value = t('priorityScheduling.sticky.error') }
      else sticky.value = value
    }
  } catch { if (active(version) && request === stickyRequestGeneration) stickyError.value = t('priorityScheduling.sticky.error') }
  finally { if (active(version) && request === stickyRequestGeneration) stickyLoading.value = false }
}
async function recompute() {
  if (!canRead() || recomputeLoading.value) return
  const version = generation, request = ++recomputeRequestGeneration, snapshotRequest = snapshotRequestGeneration
  recomputeResult.value = null; recomputeLoading.value = true; recomputeError.value = ''
  try {
    const captured = await getPrioritySnapshot()
    if (!active(version) || request !== recomputeRequestGeneration || snapshotRequest !== snapshotRequestGeneration) return
    mutationSnapshot.value = captured
    const scope = snapshotScope(captured)
    const result = await recomputePriorityScheduling()
    if (!active(version) || request !== recomputeRequestGeneration || snapshotRequest !== snapshotRequestGeneration) return
    const resultScope = snapshotScope(result.before)
    if (result.timed_out || !result.before || !result.after || !scope || resultScope !== scope || snapshotScope(result.after) !== resultScope || result.after.history_status !== 'ready' || !result.after.history_ready || result.after.history_refreshing || result.after.history_error) {
      recomputeError.value = t('priorityScheduling.recompute.error')
      return
    }
    recomputeResult.value = result
    const restore = readingRestore()
    mutationSnapshot.value = result.after
    void restore()
    if (result.after.group_id != null && result.after.group_id > 0) void loadSticky(result.after.group_id)
  } catch { if (active(version) && request === recomputeRequestGeneration && snapshotRequest === snapshotRequestGeneration) recomputeError.value = t('priorityScheduling.recompute.error') }
  finally { if (active(version) && request === recomputeRequestGeneration && snapshotRequest === snapshotRequestGeneration) recomputeLoading.value = false }
}
async function clearSticky(accountIDs: number[], requestedGroupID?: number) {
  if (!canRead()) return
  const groupID = requestedGroupID ?? Number(stickyVisible.value?.group_id)
  if (!Number.isSafeInteger(groupID) || groupID <= 0) { stickyError.value = t('priorityScheduling.sticky.invalidGroup'); return }
  let message = t('priorityScheduling.sticky.confirmAll', { count: sticky.value?.group_id === groupID ? sticky.value.total : 0, group: groupID })
  if (accountIDs.length === 1) {
    const row = sticky.value?.group_id === groupID ? sticky.value.by_account.find(item => item.account_id === accountIDs[0]) : undefined
    message = t('priorityScheduling.sticky.confirmAccount', { count: row?.count ?? 0, group: groupID, account: row ? `${accountName(row.account_id)} (#${row.account_id})` : `#${accountIDs[0]}` })
  } else if (accountIDs.length > 1) {
    message = t('priorityScheduling.sticky.confirmSome', { count: accountIDs.length, group: groupID })
  }
  if (!window.confirm(message)) return
  const version = generation, request = ++stickyRequestGeneration
  stickyLoading.value = true; stickyError.value = ''; stickyNotice.value = ''
  try {
    const result = await clearPriorityStickyBindings({ group_id: groupID, account_ids: accountIDs })
    if (!active(version) || request !== stickyRequestGeneration || result.group_id !== groupID) return
    stickyNotice.value = t('priorityScheduling.sticky.cleared', { count: result.deleted })
    sticky.value = { group_id: result.group_id, total: result.remaining, by_account: result.by_account }
    await loadSnapshot()
  } catch { if (active(version) && request === stickyRequestGeneration) stickyError.value = t('priorityScheduling.sticky.clearError') }
  finally { if (active(version) && request === stickyRequestGeneration) stickyLoading.value = false }
}
function clearDisplayedSticky() { const value = stickyVisible.value; if (value) void clearSticky([], value.group_id) }
function clearStickyAccount(accountID: number) { const value = stickyVisible.value; if (value) void clearSticky([accountID], value.group_id) }
async function clearChangedSticky() {
  const result = recomputeResult.value, version = generation, request = snapshotRequestGeneration
  if (!recomputeCanClearSticky.value || !changedDiffRows.value.length || result?.after?.group_id == null) return
  try {
    const latest = await getPrioritySnapshot()
    if (!active(version) || request !== snapshotRequestGeneration || result !== recomputeResult.value) return
    if (snapshotScope(latest) !== snapshotScope(result.after) || latest?.history_status !== 'ready' || !latest.history_ready || latest.history_error || latest.history_refreshing) { recomputeResult.value = null; return }
    mutationSnapshot.value = latest
    if (recomputeCanClearSticky.value) await clearSticky(changedDiffRows.value.map(row => row.account_id), result.after.group_id)
  } catch { if (active(version) && request === snapshotRequestGeneration && result === recomputeResult.value) recomputeError.value = t('priorityScheduling.recompute.error') }
}
watch(stickyGroupID, () => {
  stickyRequestGeneration++
  sticky.value = null; stickyError.value = ''; stickyNotice.value = ''; stickyLoading.value = false
}, { flush: 'sync' })
const initialized = ref(false)
watch([selectedModel, selectedGroup, financeMinutes], () => {
  if (!initialized.value) return
  invalidateAnalysis()
  recomputeRequestGeneration++; recomputeResult.value = null; recomputeLoading.value = false
  matrices.value = []; failedGroups.value = []; snapshotError.value = ''
  void loadSnapshot()
}, { flush: 'sync' })
watch(selectedGroup, () => { if (initialized.value) void loadCatalog() })
watch(() => auth.user ? `${auth.user.id}:${auth.user.role}` : '', () => {
  invalidateAnalysis(); invalidateCatalog(); generation++; initialized.value = false; draft.value = null; matrices.value = []; mutationSnapshot.value = null; selectedModel.value = ''; selectedGroup.value = 0; availableModels.value = []; availableGroups.value = []; catalogLoading.value = false; catalogError.value = false
  modelsText.value = error.value = notice.value = snapshotError.value = ''
  failedGroups.value = []; savedGroups.value = []; latency.value = null; latencyLoading.value = latencyError.value = false
  recomputeResult.value = null; recomputeError.value = ''; recomputeLoading.value = false
  recomputeRequestGeneration++; stickyRequestGeneration++; snapshotRequestGeneration++
  sticky.value = null; stickyError.value = ''; stickyNotice.value = ''; stickyLoading.value = false; stickyGroupID.value = 2
  loading.value = saving.value = refreshing.value = false
}, { flush: 'sync' })
onMounted(async () => {
  const version = generation
  await load()
  if (!active(version) || !canRead()) return
  const latest = await loadCatalog(true)
  if (!active(version) || !canRead()) return
  initialized.value = true
  void loadSticky(); void loadSnapshot(latest)
})
onBeforeUnmount(() => { invalidateAnalysis(); invalidateCatalog(); alive = false; generation++ })
</script>
<style scoped>
.card { @apply rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-dark-700 dark:bg-dark-900; }
.toggle { @apply inline-flex h-6 w-11 items-center rounded-full bg-gray-300 p-1 transition-colors dark:bg-dark-600; }
.toggle::after { content: ''; @apply h-4 w-4 rounded-full bg-white shadow transition-transform; }
input:checked + .toggle { @apply bg-primary-600; }
input:checked + .toggle::after { @apply translate-x-5; }
input:focus-visible + .toggle { @apply ring-2 ring-primary-400; }
.field-title { @apply mb-2 block text-xs font-medium text-gray-600 dark:text-gray-300; }
input[type=checkbox] { @apply h-4 w-4 rounded text-primary-600; }
button:disabled { @apply cursor-not-allowed opacity-50; }
</style>
