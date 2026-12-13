<template>
  <AppLayout>
    <SmartOpsNav />
    <p v-if="authStore.isSimpleMode" class="card p-5" role="status">{{ t('usageDiscount.simpleMode') }}</p>
    <div v-else class="signal-stats discount-board space-y-5 text-sm tabular-nums">
      <header class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <div class="flex flex-wrap items-center gap-3">
            <h1 class="text-2xl font-semibold tracking-tight">{{ t('usageDiscount.title') }}</h1>
            <span class="rounded-full px-2.5 py-1 text-xs font-medium" :class="live ? 'accent bg-teal-50 dark:bg-teal-950' : 'bg-amber-50 text-amber-800 dark:bg-amber-950 dark:text-amber-300'">{{ t(`usageDiscount.${phase}`) }}</span>
          </div>
          <p class="muted mt-1.5 text-xs">{{ t('usageDiscount.scope') }}</p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <button v-if="status?.enabled" type="button" class="btn btn-secondary text-red-600" :disabled="publishing || statusBusy" @click="confirmAction = 'stop'">{{ t('usageDiscount.stop') }}</button>
          <button type="button" class="btn btn-secondary" :disabled="!draft || saving || publishing || draftBusy || !minSpend || saveState === 'conflict'" @click="saveDraft">{{ t('usageDiscount.saveDraft') }}</button>
          <button form="usage-rules" class="btn btn-primary gap-2" :disabled="busy || draftBusy || saving || publishing"><Icon :name="busy ? 'refresh' : 'play'" size="sm" :class="{ 'animate-spin': busy }" />{{ t(busy ? 'usageDiscount.loading' : 'usageDiscount.preview') }}</button>
          <button v-if="!status?.enabled || draft?.revision !== status.draft_revision" type="button" class="btn btn-secondary accent" :disabled="!canPublish" @click="confirmAction = status?.enabled ? 'publish' : 'enable'">{{ t(status?.enabled ? 'usageDiscount.publish' : 'usageDiscount.enable') }}</button>
        </div>
      </header>
      <div class="muted flex flex-wrap items-center gap-2 text-xs" role="status">
        <span v-if="status?.enabled">{{ t('usageDiscount.running', { revision: status.draft_revision, count: live ? status.count : 0 }) }}</span>
        <span v-if="!status?.enabled || draft?.revision !== status.draft_revision || dirty">{{ t('usageDiscount.publishHint') }}</span>
        <span v-if="publishError || statusError" class="text-red-600">{{ t('usageDiscount.publishError') }}</span>
        <button type="button" class="underline" :disabled="publishing || statusBusy" @click="refreshStatus">{{ t('usageDiscount.refresh') }}</button>
      </div>
      <ConfirmDialog :show="confirmAction !== null" :title="confirmTitle" :confirm-text="confirmTitle" :danger="confirmAction === 'stop'"
        :message="confirmAction === 'stop' ? t('usageDiscount.stopHint') : t('usageDiscount.confirmHint', { minimum: minSpend, n: topN, cap, count: Object.keys(overrides).length, curve: t(`usageDiscount.${algorithm}`) })" @cancel="confirmAction = null" @confirm="publish" />
      <div v-if="saveState || draftError || error" class="flex flex-wrap items-center gap-3" role="status">
        <span v-if="saveState" :class="saveState === 'draftSaved' ? 'accent' : 'text-red-600'">{{ t(`usageDiscount.${saveState}`) }}</span>
        <span v-if="error || draftError" role="alert" class="text-red-600">{{ t(error ? 'usageDiscount.error' : 'usageDiscount.draftError') }}</span>
        <button v-if="draftError || saveState === 'conflict'" class="btn btn-secondary btn-sm" @click="reloadDraft">{{ t('usageDiscount.reloadDraft') }}</button>
      </div>
      <section v-if="report" class="panel grid grid-cols-2 lg:grid-cols-4" aria-live="polite">
        <div v-for="m in metrics" :key="m.label" class="metric">
          <p class="muted flex items-center gap-2 text-xs font-medium"><Icon :name="m.icon" size="sm" />{{ m.label }}</p>
          <p class="my-1.5 break-words text-2xl font-semibold tracking-tight sm:text-[28px]" :class="{ accent: m.highlight }">{{ m.value }}</p>
          <p class="muted text-xs">{{ m.detail }}</p>
        </div>
      </section>
      <section class="panel space-y-4 p-4 sm:p-5">
        <div class="grid gap-5 lg:grid-cols-[1.35fr_1fr]">
          <div class="min-w-0 space-y-4">
            <div class="flex items-center justify-between gap-2">
              <h2 class="flex items-center gap-2 font-semibold"><Icon name="globe" size="sm" />{{ t('usageDiscount.rules') }}</h2>
              <span class="muted text-xs">{{ t('usageDiscount.timezone') }}</span>
            </div>
            <form id="usage-rules" ref="form" @submit.prevent="preview">
              <fieldset class="grid grid-cols-2 gap-3" :disabled="draftBusy || saving || publishing">
                <label>{{ t('usageDiscount.minimum') }}<input v-model.trim="minSpend" class="input mt-1.5" type="text" inputmode="decimal" placeholder="0.00" pattern="(0|[1-9][0-9]{0,9})(\.[0-9]{1,8})?" required /></label>
                <label>{{ t('usageDiscount.top') }}<input v-model.number="topN" type="number" min="1" max="100" required class="input mt-1.5" /></label>
                <label>{{ t('usageDiscount.cap') }}<input v-model.number="cap" type="number" min="0.01" max="100" step="0.01" required class="input mt-1.5" /></label>
                <label>{{ t('usageDiscount.algorithm') }}<select v-model="algorithm" class="input mt-1.5"><option value="reciprocal">{{ t('usageDiscount.reciprocal') }}</option><option value="linear">{{ t('usageDiscount.linear') }}</option></select></label>
              </fieldset>
            </form>
          </div>
          <figure class="min-w-0 rounded-lg bg-teal-50/60 px-4 py-3 dark:bg-teal-900/15">
            <figcaption class="mb-2 flex flex-wrap justify-between gap-2 font-medium"><span>{{ t('usageDiscount.curve') }}</span><span class="accent">{{ cap || 0 }}%</span></figcaption>
            <svg viewBox="0 0 420 94" class="accent h-24 w-full" preserveAspectRatio="none" aria-hidden="true">
              <defs><linearGradient id="discount-fill" x2="0" y2="1"><stop stop-color="currentColor" stop-opacity=".24" /><stop offset="1" stop-color="currentColor" stop-opacity=".02" /></linearGradient></defs>
              <path d="M4 6 H416 M4 47 H416 M4 88 H416" stroke="currentColor" stroke-opacity=".17" stroke-dasharray="3 4" />
              <polygon :points="`4,88 ${line} ${points[points.length-1].x},88`" fill="url(#discount-fill)" />
              <polyline :points="line" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linejoin="round" />
              <circle v-for="p in markers" :key="p.rank" :cx="p.x" :cy="p.y" r="3.5" fill="currentColor" />
            </svg>
            <div class="muted mt-1 flex justify-between text-xs"><span v-for="p in markers" :key="p.rank">#{{ p.rank }} · <strong class="accent">{{ p.label }}%</strong></span></div>
          </figure>
        </div>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <button type="button" class="accent inline-flex items-center gap-1.5 font-medium" :aria-expanded="editGroups" @click="editGroups = !editGroups">
            <Icon :name="editGroups ? 'chevronDown' : 'chevronRight'" size="sm" />{{ t('usageDiscount.editGroups') }}
            <span class="rounded-md bg-teal-50 px-2 py-1 text-xs dark:bg-teal-900/30">{{ t('usageDiscount.overrideCount', { count: Object.keys(overrides).length }) }}</span>
          </button>
          <span class="muted text-xs">{{ t('usageDiscount.marginHint') }}</span>
        </div>
        <fieldset v-if="editGroups" :disabled="saving || draftBusy || publishing"><GroupOverrides v-model="overrides" :cap="cap" /></fieldset>
      </section>
      <DiscountRankings v-if="report" :report="report" @viewer="showPrivate">
        <p class="muted mb-2 text-xs">{{ t('usageDiscount.privateNote') }}</p>
        <PrivateUsageRankStrip v-if="privateRank" :snapshot="privateRank" />
        <p v-else role="status">{{ t(privateBusy ? 'usageDiscount.loading' : 'usageDiscount.error') }}</p>
      </DiscountRankings>
      <div v-else class="panel flex flex-col items-center gap-2 p-8 text-center" role="status">
        <Icon name="chartBar" class="accent" size="xl" /><strong>{{ t(busy ? 'usageDiscount.loading' : 'usageDiscount.board') }}</strong>
        <p class="muted">{{ t('usageDiscount.start') }}</p>
      </div>
      <p class="muted text-xs leading-relaxed">{{ t('usageDiscount.caveat') }}</p>
    </div>
  </AppLayout>
</template>
<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import SmartOpsNav from '@/components/admin/operations/SmartOpsNav.vue'
import { apiClient } from '@/api/client'
import type { PrivateUsageRank } from '@/api/usage'
import PrivateUsageRankStrip from '@/components/user/dashboard/PrivateUsageRankStrip.vue'
import '@/components/user/dashboard/signal-dashboard.css'
import { useDashboardRequest } from '@/composables/useDashboardRequest'
import GroupOverrides from '@/components/admin/usage/discount/GroupOverrides.vue'
import DiscountRankings from '@/components/admin/usage/discount/DiscountRankings.vue'
import { curveWeight, type Draft, type Overrides, type Report } from '@/components/admin/usage/discount/discount'

const { t } = useI18n()
const authStore = useAuthStore()
const form = ref<HTMLFormElement>()
const minSpend = ref('')
const topN = ref(40)
const cap = ref(10)
const algorithm = ref<Draft['algorithm']>('reciprocal')
const overrides = ref<Overrides>({})
const editGroups = ref(false)
const saving = ref(false)
const saveState = ref<'' | 'draftSaved' | 'draftFailed' | 'conflict' | 'invalid'>('')
const draftURL = '/admin/usage/discount-draft'
const { data: draft, loading: draftBusy, error: draftError, load: loadDraft } = useDashboardRequest(async signal => {
  return (await apiClient.get<Draft>(draftURL, { signal })).data
})
function reloadDraft() {
  saveState.value = ''
  return loadDraft(true)
}
onMounted(() => { if (!authStore.isSimpleMode) void reloadDraft() })
watch(draft, loaded => {
  if (!loaded) return
  minSpend.value = loaded.min_spend
  topN.value = loaded.top_n
  cap.value = loaded.margin_reduction_bps / 100
  algorithm.value = loaded.algorithm
  overrides.value = { ...loaded.group_margin_bps }
})
const params = computed(() => ({ min_spend: minSpend.value, top_n: topN.value,
  margin_reduction_bps: Math.round(cap.value * 100), algorithm: algorithm.value, group_margin_bps: overrides.value }))
interface DiscountStatus { revision: number; draft_revision: number; count: number; enabled: boolean; ends_at?: string }
const statusURL = '/admin/usage/discount-status'
const { data: status, loading: statusBusy, error: statusError, load: loadStatus } = useDashboardRequest(async signal =>
  (await apiClient.get<DiscountStatus>(statusURL, { signal })).data)
const publishing = ref(false)
const publishError = ref(false)
const confirmAction = ref<'enable' | 'publish' | 'stop' | null>(null)
const confirmTitle = computed(() => confirmAction.value ? t(`usageDiscount.${confirmAction.value}`) : '')
const live = computed(() => status.value?.enabled && status.value.ends_at && Date.parse(status.value.ends_at) > Date.now())
const phase = computed(() => statusError.value || !status.value ? 'unknown' : !status.value.enabled ? 'off' : live.value ? 'on' : 'waiting')
const dirty = computed(() => {
  const d = draft.value
  return !d || d.min_spend !== minSpend.value || d.top_n !== topN.value || d.algorithm !== algorithm.value ||
    d.margin_reduction_bps !== params.value.margin_reduction_bps || JSON.stringify(d.group_margin_bps ?? {}) !== JSON.stringify(overrides.value)
})
const canPublish = computed(() => !!status.value && !statusError.value && !publishing.value && !saving.value && !dirty.value && !!draft.value?.revision && !!report.value)
function refreshStatus() {
  publishError.value = false
  return loadStatus()
}
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  if (authStore.isSimpleMode) return
  void refreshStatus()
  timer = setInterval(() => {
    if (!document.hidden && !authStore.isSimpleMode && !publishing.value && !confirmAction.value && !statusBusy.value) void loadStatus()
  }, 60000)
})
onScopeDispose(() => clearInterval(timer))
async function publish() {
  if (!confirmAction.value || !status.value || publishing.value || authStore.isSimpleMode) return
  const enabled = confirmAction.value !== 'stop'
  confirmAction.value = null
  if (enabled && !canPublish.value) return
  publishing.value = true
  publishError.value = false
  try {
    const { data } = await apiClient.put<DiscountStatus>(statusURL, { enabled, revision: status.value.revision, draft_revision: draft.value?.revision ?? 0 }, { timeout: 35000 })
    status.value = data
    if (report.value) await preview()
  } catch {
    publishError.value = true
    await loadStatus(true)
  } finally { publishing.value = false }
}
async function saveDraft() {
  if (authStore.isSimpleMode || !draft.value || saving.value || !form.value?.reportValidity()) return
  saving.value = true
  saveState.value = ''
  try {
    const { data } = await apiClient.put<Draft>(draftURL, { ...params.value, revision: draft.value.revision })
    draft.value = data
    saveState.value = 'draftSaved'
  } catch (e) {
    const status = (e as { status?: number })?.status
    saveState.value = status === 409 ? 'conflict' : status === 400 ? 'invalid' : 'draftFailed'
  } finally { saving.value = false }
}
async function fetchPreview<T>(signal: AbortSignal, viewer?: number): Promise<T | null> {
  if (authStore.isSimpleMode) return null
  const { data } = await apiClient.post<T>('/admin/usage/discount-preview', params.value, {
    params: { viewer_id: viewer }, signal, timeout: 30000,
  })
  return data
}
const { data: report, error, loading: busy, load, reset } = useDashboardRequest(signal => fetchPreview<Report>(signal))
const viewer = ref(0)
const { data: privateRank, loading: privateBusy, load: loadPrivate, reset: resetPrivate } = useDashboardRequest(signal => fetchPreview<PrivateUsageRank>(signal, viewer.value))
function showPrivate(id: number) { viewer.value = id; return loadPrivate(true) }
function preview() { resetPrivate(); return load(true) }
watch(() => JSON.stringify(params.value), () => {
  reset()
  resetPrivate()
  if (saveState.value !== 'conflict') saveState.value = ''
})
const points = computed(() => {
  const n = Math.min(100, Math.max(1, Math.floor(topN.value || 1)))
  return Array.from({ length: n }, (_, index) => {
    const weight = curveWeight(index + 1, n, algorithm.value)
    return { rank: index + 1, x: 4 + 412 * index / Math.max(n - 1, 1), y: 88 - weight * 82, label: Number((cap.value * weight).toFixed(4)) }
  })
})
const line = computed(() => points.value.map(p => `${p.x},${p.y}`).join(' '))
const markers = computed(() => points.value.filter(p => [1, 5, points.value.length].includes(p.rank)))
const metrics = computed(() => {
  const data = report.value
  if (!data) return []
  const ranked = data.rows.reduce((sum, r) => sum + r.spent, 0)
  const improved = data.rows.filter(r => r.groups.some(g => g.estimated_rate !== null)).length
  return [
    { icon: 'dollar', label: t('usageDiscount.spend'), value: '$' + data.spent.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 }), detail: data.day + ' · UTC+8', highlight: true },
    { icon: 'users', label: t('usageDiscount.payers'), value: data.payers.toLocaleString(), detail: t('usageDiscount.requests', { count: data.requests.toLocaleString() }), highlight: false },
    { icon: 'trophy', label: t('usageDiscount.qualified'), value: `${data.rows.length} / ${topN.value}`, detail: t('usageDiscount.share', { percent: data.spent > 0 ? (100 * ranked / data.spent).toFixed(1) : 0 }), highlight: false },
    { icon: 'trendingUp', label: t('usageDiscount.benefit'), value: improved, detail: t('usageDiscount.unchanged', { count: data.rows.length - improved }), highlight: true },
  ] as const
})
</script>
<style>
.discount-board {
  --line: var(--signal-line, var(--dashboard-line));
  --muted: var(--signal-muted, var(--dashboard-muted));
  --accent: var(--signal-accent, var(--dashboard-accent));
}
.discount-board .panel { min-width: 0; border: 1px solid var(--line); border-radius: 12px; background: var(--signal-surface, var(--dashboard-surface)); box-shadow: 0 1px 2px rgb(0 0 0 / 3%); }
.discount-board .accent { color: var(--accent); }
.discount-board .muted { color: var(--muted); }
.discount-board .metric { min-width: 0; padding: 1.25rem; }
.discount-board .metric + .metric { border-left: 1px solid var(--line); }
.discount-board #usage-rules label { color: var(--muted); font-size: 12px; }
.discount-board .input { font-variant-numeric: tabular-nums; }
@media (max-width: 1023px) {
  .discount-board .metric { padding: 1rem; }
  .discount-board .metric:nth-child(3) { border-left: none; }
  .discount-board .metric:nth-child(n+3) { border-top: 1px solid var(--line); }
}
</style>
