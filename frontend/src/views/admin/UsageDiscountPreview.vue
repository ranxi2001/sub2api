<template>
  <AppLayout>
    <SmartOpsNav />
    <p v-if="authStore.isSimpleMode" class="card p-5" role="status">{{ t('usageDiscount.simpleMode') }}</p>
    <template v-else>
    <section class="card space-y-4 p-5">
      <header><p class="text-xs font-semibold text-amber-700 dark:text-amber-300">{{ t('usageDiscount.off') }}</p><h1 class="mt-2 text-2xl font-semibold">{{ t('usageDiscount.title') }}</h1></header>
      <p class="text-sm text-gray-500">{{ t('usageDiscount.scope') }}</p>
      <form class="flex flex-wrap items-end gap-4" @submit.prevent="preview">
        <label>{{ t('usageDiscount.minimum') }}<input v-model="minSpend" :disabled="draftBusy || saving" class="input mt-1" type="text" inputmode="decimal" pattern="(0|[1-9][0-9]{0,9})(\.[0-9]{1,8})?" required /></label>
        <label>{{ t('usageDiscount.top') }}<input v-model.number="topN" :disabled="draftBusy || saving" type="number" min="1" max="100" required class="input mt-1" /></label>
        <label>{{ t('usageDiscount.cap') }}<input v-model.number="cap" :disabled="draftBusy || saving" type="number" min="0.01" max="100" step="0.01" required class="input mt-1" /></label>
        <label>{{ t('usageDiscount.algorithm') }}<select v-model="algorithm" class="input mt-1" :disabled="draftBusy || saving"><option value="reciprocal">{{ t('usageDiscount.reciprocal') }}</option><option value="linear">{{ t('usageDiscount.linear') }}</option></select></label>
        <button class="btn btn-secondary" type="button" :disabled="!draft || draftBusy || saving || !minSpend" @click="saveDraft">{{ t('usageDiscount.saveDraft') }}</button>
        <button class="btn btn-primary" :disabled="busy || draftBusy || saving">{{ t(busy ? 'usageDiscount.loading' : 'usageDiscount.preview') }}</button>
      </form>
      <p v-if="saveState" role="status" class="text-sm">{{ t(`usageDiscount.${saveState}`) }}</p>
      <button v-if="draftError || saveState === 'draftFailed'" class="btn btn-secondary" @click="loadDraft(true)">{{ t('usageDiscount.reloadDraft') }}</button>
      <p v-if="error || draftError" role="alert" class="text-sm text-red-600">{{ t('usageDiscount.error') }}</p>
    </section>
    <section v-if="report" class="card mt-5 space-y-3 p-5" aria-live="polite">
      <h2 class="text-lg font-semibold">{{ report.day }} · {{ t('usageDiscount.receipts') }}</h2>
      <p class="text-sm">{{ t('usageDiscount.metrics', {paid: report.paid, pending: report.pending, missing: report.unproven, payers: report.payers}) }}</p>
      <p class="text-sm text-gray-500">{{ t('usageDiscount.caveat') }}</p>
      <div class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead>
            <tr class="border-b border-gray-200 dark:border-dark-700">
              <th class="py-2 pr-3 font-medium">{{ t('usageDiscount.rank') }}</th>
              <th class="py-2 pr-3 font-medium">{{ t('usageDiscount.user') }}</th>
              <th class="py-2 pr-3 font-medium">{{ t('usageDiscount.spend') }}</th>
              <th class="py-2 pr-3 font-medium">{{ t('usageDiscount.discount') }}</th>
              <th class="py-2 pr-3 font-medium">{{ t('usageDiscount.groupRates') }}</th>
              <th class="py-2 font-medium">{{ t('usageDiscount.privateTitle') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in report.rows" :key="row.user_id" class="border-b border-gray-100 align-top dark:border-dark-800">
              <td class="py-2 pr-3">{{ row.rank }}</td>
              <td class="py-2 pr-3">#{{ row.user_id }}</td>
              <td class="py-2 pr-3">{{ row.spent }}</td>
              <td class="py-2 pr-3">{{ row.margin_reduction_percent }}%</td>
              <td class="py-2 pr-3">
                <div v-for="g in row.groups" :key="g.group_id" class="whitespace-nowrap">
                  {{ g.group_name }} · {{ t('usageDiscount.groupRate') }} {{ displayRate(g.group_rate) }} · {{ t('usageDiscount.floor') }} {{ displayRate(g.floor) }} · {{ t('usageDiscount.manual') }} {{ displayRate(g.manual_rate) }} · {{ t('usageDiscount.estimate') }} <strong>{{ displayRate(g.estimated_rate) }}</strong>
                </div>
              </td>
              <td class="py-2"><button class="btn btn-secondary btn-sm" @click="showPrivate(row.user_id)">{{ t('usageDiscount.view') }}</button></td>
            </tr>
            <tr v-if="report.rows.length === 0"><td colspan="6" class="py-3">{{ t('usageDiscount.empty') }}</td></tr>
          </tbody>
        </table>
      </div>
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
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import AppLayout from '@/components/layout/AppLayout.vue'
import SmartOpsNav from '@/components/admin/operations/SmartOpsNav.vue'
import { apiClient } from '@/api/client'
import type { PrivateUsageRank } from '@/api/usage'
import PrivateUsageRankStrip from '@/components/user/dashboard/PrivateUsageRankStrip.vue'
import { useDashboardRequest } from '@/composables/useDashboardRequest'
import { formatMultiplier } from '@/utils/formatters'
interface PreviewGroup {
  group_id: number
  group_name: string
  group_rate: number
  floor: number | null
  accounts: number
  known_costs: number
  group_spent: number
  manual_rate: number | null
  estimated_rate: number | null
}
interface PreviewRow {
  rank: number
  user_id: number
  spent: number
  margin_reduction_percent: number
  groups: PreviewGroup[]
}
interface Report {
  day: string
  paid: number
  pending: number
  unproven: number
  payers: number
  rows: PreviewRow[]
}
const { t } = useI18n()
const authStore = useAuthStore()
const minSpend = ref('')
const topN = ref(40)
const defaultMarginReductionPercent = 10
const cap = ref(defaultMarginReductionPercent)
const algorithm = ref<'reciprocal' | 'linear'>('reciprocal')
interface Draft { revision:number; top_n:number; min_spend:string; margin_reduction_bps:number; algorithm:'reciprocal'|'linear' }
const saving = ref(false)
const saveState = ref<''|'draftSaved'|'draftFailed'>('')
const { data: draft, loading: draftBusy, error: draftError, load: loadDraft } = useDashboardRequest(async signal => {
  if (authStore.isSimpleMode) return null
  return (await apiClient.get<Draft>('/admin/usage/discount-draft', {signal})).data
})
onMounted(() => { if (!authStore.isSimpleMode) void loadDraft(true) })
watch(draft, loaded => {
  if (!loaded) return
  minSpend.value = loaded.min_spend; topN.value = loaded.top_n; cap.value = loaded.margin_reduction_bps / 100
  algorithm.value = loaded.algorithm
})
async function saveDraft(event: MouseEvent) {
  if (authStore.isSimpleMode || !draft.value || saving.value || !(event.currentTarget as HTMLButtonElement).form?.reportValidity()) return
  saving.value = true; saveState.value = ''
  try {
    const { data } = await apiClient.put<Draft>('/admin/usage/discount-draft', { ...previewParams(), revision: draft.value.revision })
    draft.value = data; saveState.value = 'draftSaved'
  } catch { saveState.value = 'draftFailed' } finally { saving.value = false }
}
const displayRate = (value: number | null) => value === null ? '—' : formatMultiplier(value)

const previewParams = () => ({ min_spend: minSpend.value, top_n: topN.value, margin_reduction_bps: Math.round(cap.value * 100), algorithm: algorithm.value })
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
watch([minSpend, topN, cap, algorithm], () => { reset(); resetPrivate() })
</script>
