<template>
  <section class="probe space-y-4 border-t border-gray-200 p-5 dark:border-dark-700" data-testid="probe-monitor">
    <header>
      <h3 class="flex items-center gap-2 text-base font-semibold">{{ tr('title') }}
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.accountProbeMonitor" :user-id="auth.user?.id" />
      </h3>
      <p class="mt-1 text-gray-500">{{ tr('hint') }}</p>
    </header>
    <div v-if="error" role="alert" class="text-red-600">{{ error }} <button class="underline" @click="refresh(!config)">{{ t('qualityOps.retry') }}</button></div>
    <p v-if="status" role="status" class="text-emerald-600">{{ status }}</p>
    <details v-if="config" class="rounded-xl bg-gray-50 p-4 dark:bg-dark-800" :open="!rows.length">
      <summary class="cursor-pointer font-medium">{{ tr('config') }}</summary>
      <form class="mt-4 space-y-4" @submit.prevent="save">
        <label><input v-model="config.enabled" type="checkbox" /> {{ tr('enabled') }}</label>
        <fieldset>
          <legend>{{ t('qualityOps.strictPatrol.groups') }}</legend>
          <div class="mt-2 flex max-h-36 flex-wrap gap-3 overflow-auto">
            <label v-for="group in store.groups" :key="group.id"><input v-model="config.group_ids" type="checkbox" :value="group.id" /> {{ group.name }} #{{ group.id }}</label>
            <span v-if="!store.groups.length">{{ t('qualityOps.strictPatrol.noGroups') }}</span>
          </div>
        </fieldset>
        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <label>{{ t('qualityOps.strictPatrol.model') }}<input v-model.trim="config.model_id" required class="input" /></label>
          <label v-for="field in numericFields" :key="field.key">{{ tr(field.key) }}
            <input v-model.number="config[field.key]" class="input" type="number" required :min="field.min" :max="field.max" :name="field.key" />
          </label>
        </div>
        <button class="btn btn-primary" :disabled="pending || (config.enabled && !config.group_ids.length)" data-testid="probe-save">{{ tr('save') }}</button>
      </form>
      <div class="mt-4 flex flex-wrap items-center gap-3 border-t pt-4 dark:border-dark-700">
        <strong>{{ tr('deep') }} · {{ config.deep_mode }}</strong>
        <select v-model="selectedId" class="input max-w-xs" :aria-label="tr('account')">
          <option v-for="row in rows" :key="row.account_id" :value="row.account_id">{{ label(row) }}</option>
        </select>
        <button class="btn btn-secondary" data-testid="probe-deep" :disabled="pending || !selected || selected.busy" @click="runDeep">{{ tr('run') }}</button>
      </div>
    </details>
    <div class="flex flex-wrap items-center gap-3">
      <select v-if="rows.length" v-model="selectedId" class="input max-w-sm" :aria-label="tr('account')" data-testid="probe-account">
        <option v-for="row in rows" :key="row.account_id" :value="row.account_id">{{ label(row) }}</option>
      </select>
      <code>{{ selected?.model_id }}</code><code class="text-xs text-gray-500">direct_serial</code>
      <button class="btn btn-secondary ml-auto" :disabled="pending" @click="refresh()">{{ tr('refresh') }}</button>
    </div>
    <p v-if="!selected" class="py-6 text-center text-gray-500">{{ pending ? t('qualityOps.loading') : tr('empty') }}</p>
    <template v-else>
      <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-700">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h4 class="font-medium">{{ tr('score') }}</h4>
            <strong class="my-2 block text-4xl tracking-tight" data-testid="probe-score">{{ score(selected) }}</strong>
            <span v-if="selected.grade" class="text-xs"><span class="text-emerald-500">●</span> {{ tr('complete') }} · {{ stamp(selected.updated_at) }} · {{ tr('time') }}</span>
          </div>
          <div class="flex rounded-lg bg-gray-100 p-1 dark:bg-dark-800">
            <button v-for="key in ranges" :key="key" class="rounded-md px-3 py-1" :class="{ 'bg-white shadow-sm dark:bg-dark-700': range === key }" :aria-pressed="range === key" :data-testid="`probe-${key}`" @click="range = key">{{ tr(key) }}</button>
          </div>
        </div>
        <div v-if="points.length" class="mt-6 flex gap-3 text-xs text-gray-500">
          <div class="flex h-44 flex-col justify-between text-right"><span v-for="tick in ticks" :key="tick">{{ tick }}%</span></div>
          <div class="min-w-0 flex-1">
            <svg class="h-44 w-full overflow-visible" viewBox="0 0 800 100" preserveAspectRatio="none" role="img" :aria-label="tr('trend')">
              <line v-for="tick in ticks" :key="tick" x1="0" x2="800" :y1="tick" :y2="tick" stroke="currentColor" opacity=".22" stroke-dasharray="4 4" vector-effect="non-scaling-stroke" />
              <polyline :points="points.map(point => `${point.x},${point.y}`).join(' ')" fill="none" stroke="#2563eb" stroke-width="2" vector-effect="non-scaling-stroke" />
              <circle v-for="point in points" :key="point.at" :cx="point.x" :cy="point.y" r="1.8" fill="white" stroke="#2563eb" vector-effect="non-scaling-stroke"><title>{{ stamp(point.at) }} · {{ point.score.toFixed(2) }}%</title></circle>
            </svg>
            <div class="mt-2 flex justify-between"><span v-for="fraction in [0, .5, 1]" :key="fraction">{{ stamp(start + fraction * (now - start)) }}</span></div>
          </div>
        </div>
        <p v-else class="py-6 text-center">{{ tr('empty') }}</p>
      </div>
      <div class="max-h-72 overflow-auto">
        <table>
          <thead><tr><th v-for="key in ['account', 'score', 'grade', 'rate', 'ciallo', 'success', 'latency', 'updated', 'trend']" :key="key">{{ key === 'ciallo' ? key : tr(key) }}</th></tr></thead>
          <tbody><tr v-for="row in rows" :key="row.account_id" :class="{ 'bg-blue-50 dark:bg-blue-900/20': selectedId === row.account_id }">
            <td><button class="text-blue-600 dark:text-blue-400" @click="selectedId = row.account_id">{{ row.account_name }} #{{ row.account_id }}</button></td>
            <td>{{ score(row) }}</td><td>{{ row.grade ? tr(row.grade) : '—' }}</td>
            <td>{{ row.dog_valid_samples ? percent(row.dog_rate) : '—' }} ({{ row.dog_valid_samples }})</td>
            <td :title="stamp(row.ciallo_at)">{{ row.ciallo_verdict ? tr(row.ciallo_verdict) : '—' }}</td>
            <td>{{ row.grade ? percent(row.success_rate) : '—' }}</td><td>{{ row.grade ? duration(row.avg_latency_ms) : '—' }}</td><td>{{ stamp(row.updated_at) }}</td>
            <td><svg width="84" height="26" viewBox="0 -3 80 26" :aria-label="tr('trend')"><polyline :points="spark(row.score_history)" fill="none" stroke="#2563eb" stroke-width="2" /></svg></td>
          </tr></tbody>
        </table>
      </div>
      <h4 class="font-semibold">{{ tr('records') }} · {{ tr('time') }}</h4>
      <div class="max-h-80 overflow-auto">
        <table v-if="recent.length" data-testid="probe-records">
          <thead><tr><th v-for="key in ['time','kind','verdict','duration','excerpt']" :key="key">{{ tr(key) }}</th></tr></thead>
          <tbody><tr v-for="record in recent" :key="record.at">
            <td>{{ stamp(record.at) }}</td><td>{{ record.kind }}</td><td>{{ tr(record.verdict) }}</td><td>{{ duration(record.latency_ms) }}</td><td class="excerpt">{{ record.excerpt || '—' }}</td>
          </tr></tbody>
        </table>
        <p v-else>{{ tr('empty') }}</p>
      </div>
      <h4 class="font-semibold">{{ tr('history') }} · {{ tr('time') }}</h4>
      <p v-if="!selected.deep_history.length">{{ tr('empty') }}</p>
      <ul><li v-for="item in selected.deep_history" :key="item.at">{{ stamp(item.at) }} · {{ tr(item.verdict) }} · {{ item.score.toFixed(1) }}% · {{ tr(item.reason) }}</li></ul>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAccountQualityStore } from '@/stores/accountQuality'
import { useAuthStore } from '@/stores/auth'
import { getProbeConfig, listProbeRecords, triggerProbeDeep, updateProbeConfig, type ProbeConfig, type ProbePoint, type ProbeRecord, type ProbeState } from '@/api/admin/accountQuality'

const { t } = useI18n()
const tr = (key: string) => t(`qualityOps.probe.${key}`)
const auth = useAuthStore(), store = useAccountQualityStore()
const config = ref<ProbeConfig>(), selectedId = ref<number>()
const rows = computed(() => store.probeStates)
const selected = computed(() => rows.value.find(row => row.account_id === selectedId.value))
const records = ref<ProbeRecord[]>([]), error = ref(''), status = ref(''), pending = ref(false)
const numericFields = [
  { key: 'interval_seconds', min: 30, max: 600 }, { key: 'window_samples', min: 1, max: 1000 },
  { key: 'ciallo_every_n_runs', min: 1, max: 100000 }, { key: 'max_results', min: 1, max: 1000 },
  { key: 'max_concurrency', min: 1, max: 64 }
] as const
const ranges = ['today', 'day', 'week'] as const
const range = ref<typeof ranges[number]>('day'), now = ref(Date.now())
const ticks = [100, 75, 50, 25, 0]
const day = 86400000, offset = 8 * 3600000
const start = computed(() => range.value === 'today' ? Math.floor((now.value + offset) / day) * day - offset : now.value - (range.value === 'week' ? 7 : 1) * day)
const recent = computed(() => records.value.filter(item => Date.parse(item.at) >= start.value))
const points = computed(() => {
  const values = new Map<number, number>()
  for (const item of [...(selected.value?.score_history ?? []), ...recent.value]) {
    const at = Date.parse(item.at)
    if (at >= start.value && at <= now.value && item.score != null) values.set(at, item.score)
  }
  return [...values].sort(([left], [right]) => left - right).map(([at, score]) => ({ at, score, x: 800 * (at - start.value) / Math.max(1, now.value - start.value), y: 100 - score }))
})
const label = (row: ProbeState) => `${row.group_names} / ${row.account_name} #${row.account_id}`
const stamp = (value: string | number | null) => value == null ? '—' : new Date(new Date(value).getTime() + offset).toISOString().slice(5, 19).replace('T', ' ')
const score = (row: ProbeState) => row.grade ? `${row.score.toFixed(2)}%` : '—'
const percent = (value: number) => `${(value * 100).toFixed(1)}%`
const duration = (ms: number) => `${(ms / 1000).toFixed(2)}s`
const spark = (values: ProbePoint[]) => values.map((item, index) => `${80 * index / Math.max(1, values.length - 1)},${20 - item.score / 5}`).join(' ')
const message = (reason: unknown) => reason instanceof Error ? reason.message : t('qualityOps.error')
let request = 0
async function loadRecords() {
  const version = ++request, plan = selected.value?.plan_id
  records.value = []
  if (!plan) return
  try {
    const data = await listProbeRecords(plan)
    if (version === request) records.value = data.filter(item => item.caliber === 'direct_serial')
  } catch (reason) { if (version === request) error.value = message(reason) }
}
watch(selectedId, loadRecords, { flush: 'sync' })
async function refresh(initial = false) {
  pending.value = true; error.value = ''
  try {
    if (initial) config.value = await getProbeConfig()
    await store.refreshProbes()
    now.value = Date.now()
    if (!selected.value) selectedId.value = rows.value[0]?.account_id
    else await loadRecords()
  } catch (reason) { error.value = message(reason) }
  finally { pending.value = false }
}
async function save() {
  if (!config.value || pending.value) return
  pending.value = true; status.value = ''
  try {
    config.value = await updateProbeConfig(config.value)
    status.value = tr('saved'); await refresh()
  } catch (reason) { error.value = message(reason) }
  finally { pending.value = false }
}
async function runDeep() {
  const row = selected.value
  if (!row || pending.value || !window.confirm(t('qualityOps.probe.confirm', { name: label(row) }))) return
  pending.value = true; status.value = ''
  try {
    await triggerProbeDeep(row.account_id)
    status.value = tr('queued'); await refresh()
  } catch (reason) { error.value = message(reason) }
  finally { pending.value = false }
}
onMounted(() => refresh(true))
</script>

<style scoped>
.probe { @apply min-w-0 text-sm text-gray-700 dark:text-gray-200; }
table { @apply w-full whitespace-nowrap text-left text-xs tabular-nums; }
th { @apply sticky top-0 bg-gray-50 font-medium text-gray-500 dark:bg-dark-800 dark:text-gray-400; }
th, td { @apply border-b border-gray-100 px-3 py-2.5 dark:border-dark-700; }
.excerpt { @apply min-w-48 whitespace-normal break-words; }
</style>
