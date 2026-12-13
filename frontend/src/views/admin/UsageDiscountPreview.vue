<template>
  <AppLayout>
    <SmartOpsNav />
    <p v-if="authStore.isSimpleMode" class="card p-5" role="status">{{ t('usageDiscount.simpleMode') }}</p>
    <template v-else>
    <section class="card space-y-4 p-5">
      <header><p class="text-xs font-semibold text-amber-700 dark:text-amber-300">{{ t('usageDiscount.off') }}</p><h1 class="mt-2 text-2xl font-semibold">{{ t('usageDiscount.title') }}</h1></header>
      <p class="text-sm text-gray-500">{{ t('usageDiscount.scope') }}</p>
      <form class="flex flex-wrap items-end gap-4" @submit.prevent="preview">
        <label>{{ t('usageDiscount.group') }}<select v-model="groupId" :disabled="saving" class="input mt-1" required><option value="">—</option><option v-for="g in groups ?? []" :key="g.id" :value="g.id">{{ g.name }}</option></select></label>
        <label>{{ t('usageDiscount.minimum') }}<input v-model="minSpend" :disabled="draftBusy || saving" class="input mt-1" type="text" inputmode="decimal" pattern="(0|[1-9][0-9]{0,9})(\.[0-9]{1,8})?" required /></label>
        <label>{{ t('usageDiscount.top') }}<input v-model.number="topN" :disabled="draftBusy || saving" type="number" min="1" max="100" required class="input mt-1" /></label>
        <label>{{ t('usageDiscount.cap') }}<input v-model.number="cap" :disabled="draftBusy || saving" type="number" min="0.01" max="100" step="0.01" required class="input mt-1" /></label>
        <label>{{ t('usageDiscount.algorithm') }}<select v-model="algorithm" class="input mt-1" :disabled="draftBusy || saving"><option value="reciprocal">{{ t('usageDiscount.reciprocal') }}</option><option value="linear">{{ t('usageDiscount.linear') }}</option></select></label>
        <button class="btn btn-secondary" type="button" :disabled="!draft || draftBusy || saving || !minSpend || !groupId" @click="saveDraft">{{ t('usageDiscount.saveDraft') }}</button>
        <button class="btn btn-primary" :disabled="busy || draftBusy || saving || !groupId">{{ t(busy ? 'usageDiscount.loading' : 'usageDiscount.preview') }}</button>
      </form>
      <p v-if="saveState" role="status" class="text-sm">{{ t(`usageDiscount.${saveState}`) }}</p>
      <button v-if="draftError || saveState === 'draftFailed'" class="btn btn-secondary" @click="loadDraft(true)">{{ t('usageDiscount.reloadDraft') }}</button>
      <p v-if="error || groupError || draftError" role="alert" class="text-sm text-red-600">{{ t('usageDiscount.error') }}</p>
    </section>
    <section v-if="report" class="card mt-5 space-y-3 p-5" aria-live="polite">
      <h2 class="text-lg font-semibold">{{ report.day }} · {{ t('usageDiscount.receipts') }}</h2>
      <p class="text-sm">{{ t('usageDiscount.metrics', {group: report.group_id, paid: report.paid, pending: report.pending, missing: report.unproven, known: report.known_costs, total: report.accounts}) }}</p>
      <p class="text-sm">{{ t('usageDiscount.costSummary', { floor: displayRate(report.known_costs === report.accounts ? report.configured_floor : null), first: displayRate(report.rows.find(row => row.rank === 1)?.estimated_rate ?? null) }) }}</p>
      <p class="text-sm text-gray-500">{{ t('usageDiscount.caveat') }}</p>
      <DataTable :columns="columns" :data="report.rows" row-key="user_id">
        <template #cell-view="{ row }"><button class="btn btn-secondary btn-sm" @click="showPrivate(row.user_id)">{{ t('usageDiscount.view') }}</button></template>
        <template #empty>{{ t('usageDiscount.empty') }}</template>
      </DataTable>
    </section>
    <section v-if="privateRank" class="card mt-5 space-y-2 p-5" aria-live="polite">
      <h2 class="text-lg font-semibold">{{ t('usageDiscount.privateTitle') }}</h2>
      <p class="text-sm text-gray-500">{{ t('usageDiscount.privateNote') }}</p>
      <PrivateUsageRankStrip :snapshot="privateRank" />
    </section>
    <p v-if="privateError" role="alert">{{ t('usageDiscount.error') }}</p>
    </template>
  </AppLayout>
</template>
<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import AppLayout from '@/components/layout/AppLayout.vue'
import SmartOpsNav from '@/components/admin/operations/SmartOpsNav.vue'
import { apiClient } from '@/api/client'
import { getAll } from '@/api/admin/groups'
import type { PrivateUsageRank } from '@/api/usage'
import PrivateUsageRankStrip from '@/components/user/dashboard/PrivateUsageRankStrip.vue'
import DataTable from '@/components/common/DataTable.vue'
import type { Column } from '@/components/common/types'
import { useDashboardRequest } from '@/composables/useDashboardRequest'
import { formatMultiplier } from '@/utils/formatters'
interface PreviewRow {
  rank: number
  user_id: number
  spent: number
  margin_reduction_percent: number
  manual_rate: number | null
  estimated_rate: number | null
}
interface Report {
  day: string
  group_id: number
  paid: number
  pending: number
  unproven: number
  configured_floor: number | null
  known_costs: number
  accounts: number
  rows: PreviewRow[]
}
const { t } = useI18n()
const authStore = useAuthStore()
const groupId = ref<number | ''>('')
const minSpend = ref('')
const topN = ref(40)
const defaultMarginReductionPercent = 10
const cap = ref(defaultMarginReductionPercent)
const algorithm = ref<'reciprocal' | 'linear'>('reciprocal')
interface Draft { group_id:number; revision:number; top_n:number; min_spend:string; margin_reduction_bps:number; algorithm:'reciprocal'|'linear' }
const saving = ref(false)
const saveState = ref<''|'draftSaved'|'draftFailed'>('')
const { data: draft, loading: draftBusy, error: draftError, load: loadDraft, reset: resetDraft } = useDashboardRequest(async signal => {
  if (authStore.isSimpleMode) return null
  return (await apiClient.get<Draft>(`/admin/usage/discount-drafts/${groupId.value}`, {signal})).data
})
watch(groupId, id => {
  resetDraft(); saveState.value = ''; minSpend.value = ''; topN.value = 40; cap.value = defaultMarginReductionPercent; algorithm.value = 'reciprocal'
  if (id && !authStore.isSimpleMode) void loadDraft(true)
})
watch(draft, loaded => {
  if (!loaded || groupId.value !== loaded.group_id) return
  minSpend.value = loaded.min_spend; topN.value = loaded.top_n; cap.value = loaded.margin_reduction_bps / 100
  algorithm.value = loaded.algorithm
})
async function saveDraft(event: MouseEvent) {
  if (authStore.isSimpleMode || !draft.value || saving.value || !(event.currentTarget as HTMLButtonElement).form?.reportValidity()) return
  saving.value = true; saveState.value = ''
  try {
    const { data } = await apiClient.put<Draft>(`/admin/usage/discount-drafts/${groupId.value}`, { ...previewParams(), revision: draft.value.revision })
    draft.value = data; saveState.value = 'draftSaved'
  } catch { saveState.value = 'draftFailed' } finally { saving.value = false }
}
const displayRate = (value: number | null) => value === null ? '—' : formatMultiplier(value)
const columns = computed<Column[]>(() => [
  { key: 'rank', label: t('usageDiscount.rank') },
  { key: 'user_id', label: t('usageDiscount.user'), formatter: (id) => `#${id}` },
  { key: 'spent', label: t('usageDiscount.spend') },
  { key: 'margin_reduction_percent', label: t('usageDiscount.discount'), formatter: (percent) => `${percent}%` },
  { key: 'manual_rate', label: t('usageDiscount.manual'), formatter: displayRate },
  { key: 'estimated_rate', label: t('usageDiscount.estimate'), formatter: displayRate },
  { key: 'view', label: t('usageDiscount.privateTitle') },
])

const { data: groups, error: groupError, load: loadGroups } = useDashboardRequest(async (signal) => {
  if (authStore.isSimpleMode) return []
  return (await getAll(undefined, signal)).filter(group => group.subscription_type === 'standard')
})
onMounted(() => { if (!authStore.isSimpleMode) void loadGroups() })

const previewParams = () => ({ group_id: groupId.value, min_spend: minSpend.value, top_n: topN.value, margin_reduction_bps: Math.round(cap.value * 100), algorithm: algorithm.value })
async function fetchPreview<T>(signal: AbortSignal, viewer?: number): Promise<T | null> {
  if (authStore.isSimpleMode) return null
  const { data } = await apiClient.get<T>('/admin/usage/discount-preview', {
    params: { ...previewParams(), viewer_id: viewer }, signal, timeout: 30000,
  })
  return data
}
const { data: report, error, loading: busy, load, reset } = useDashboardRequest(signal => fetchPreview<Report>(signal))

const viewer = ref(0)
const { data: privateRank, load: loadPrivate, reset: resetPrivate, error: privateError } = useDashboardRequest(signal => fetchPreview<PrivateUsageRank | null>(signal, viewer.value))
function showPrivate(id: number) { if (authStore.isSimpleMode) return; viewer.value = id; return loadPrivate(true) }
function preview() { if (authStore.isSimpleMode) return; resetPrivate(); return load(true) }
watch([groupId, minSpend, topN, cap, algorithm], () => { reset(); resetPrivate() })
</script>
