<template>
  <section class="space-y-5" data-testid="funds-ledger">
    <header class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2"><h2 class="text-lg font-semibold">{{ t('fundsLedger.title') }}</h2>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.fundsLedger" :user-id="auth.user?.id" /></div>
      <span class="text-sm text-gray-500">{{ t('fundsLedger.unit') }}</span>
    </header>
    <form class="card space-y-3 p-4" data-testid="funds-query" @submit.prevent="apply">
      <div class="flex flex-wrap items-end gap-3">
        <label class="text-sm">{{ t('fundsLedger.from') }}<input v-model="from" type="datetime-local" step="1" required class="input mt-1 block" data-testid="funds-from" /></label>
        <label class="text-sm">{{ t('fundsLedger.until') }}<input v-model="until" type="datetime-local" step="1" required class="input mt-1 block" data-testid="funds-until" /></label>
      </div>
      <div class="flex flex-wrap items-center gap-2" data-testid="funds-time-presets">
        <button class="btn btn-primary" :disabled="loading">{{ t('profitOps.apply') }}</button>
        <template v-for="preset in presets" :key="preset">
          <button type="button" class="btn btn-secondary" :data-testid="'funds-' + preset" :disabled="loading" @click="setPreset(preset)">{{ t('profitOps.' + preset) }}</button>
          <NewFeatureBadge v-if="preset === 'today'" :notice-id="NEW_FEATURE_NOTICES.profitOperationsToday" :user-id="auth.user?.id" />
        </template>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.profitOperationsTimeRanges" :user-id="auth.user?.id" />
      </div>
      <p class="text-xs text-gray-500">{{ t('fundsLedger.timezone', { timezone }) }}</p>
    </form>
    <p v-if="error" role="alert" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800">{{ error }}</p>
    <p v-if="loading" role="status" class="text-sm text-gray-500">{{ t('fundsLedger.loading') }}</p>
    <template v-if="result">
      <p class="text-xs text-gray-500" data-testid="funds-applied-range">{{ date(result.from) }} — {{ date(result.until) }} · {{ t('fundsLedger.updated', { time: date(result.queried_at) }) }}</p>
      <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <article v-for="key in summaryKeys" :key="key" class="card p-5">
          <h3 class="text-sm text-gray-500">{{ t('fundsLedger.' + key) }}<span v-if="!result.summary.complete && key !== 'cost'"> · {{ t('fundsLedger.knownOnly') }}</span></h3>
          <p class="mt-3 text-2xl font-semibold tabular-nums" :class="key === 'profit' ? Number(result.summary.profit) >= 0 ? 'text-emerald-600' : 'text-amber-700' : ''" :data-summary="key">
            {{ key === 'margin' ? percent(result.summary.margin) : '¥ ' + money(result.summary[key]) }}
          </p>
        </article>
      </div>
      <p class="text-sm text-gray-500">{{ t('fundsLedger.formula') }}</p>
      <p v-if="result.summary.unknown_income" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800">{{ t('fundsLedger.unknownIncome', { count: result.summary.unknown_income }) }}</p>
      <p v-if="result.summary.book_value_income" class="text-xs text-gray-500">{{ t('fundsLedger.bookValue', { count: result.summary.book_value_income }) }}</p>
      <p v-if="result.summary.refunded_orders" class="text-sm text-amber-700">{{ t('fundsLedger.refundNote', { count: result.summary.refunded_orders }) }}</p>
      <p v-if="result.unlinked_legacy_card_orders" class="text-xs text-gray-500">{{ t('fundsLedger.legacyCards', { count: result.unlinked_legacy_card_orders }) }}</p>
      <section class="card space-y-3 p-4" data-testid="funds-income">
        <h3 class="font-semibold">{{ t('fundsLedger.incomeDetails') }}</h3>
        <div class="overflow-x-auto"><table class="w-full min-w-[850px] text-left text-sm">
          <thead class="text-gray-500"><tr><th class="p-3">{{ t('userRecharges.account') }}</th><th class="p-3">{{ t('userRecharges.source') }}</th><th class="p-3">{{ t('fundsLedger.amount') }}</th><th class="p-3">{{ t('userRecharges.method') }}</th><th class="p-3">{{ t('userRecharges.time') }}</th></tr></thead>
          <tbody><tr v-for="row in result.income.items" :key="row.id" class="border-t">
            <td class="p-3">{{ row.user_account || '#' + row.user_id }}</td>
            <td class="p-3">{{ t('userRecharges.sources.' + row.source) }}<p class="mt-1 text-xs text-gray-500">{{ t('userRecharges.kinds.' + row.kind) }}</p></td>
            <td class="p-3 tabular-nums">{{ row.included ? '¥ ' + money(row.amount) : t('fundsLedger.notCounted') }}</td>
            <td class="p-3">{{ t('userRecharges.methods.' + row.method) }}</td><td class="whitespace-nowrap p-3">{{ date(row.recharged_at) }}</td>
          </tr></tbody>
        </table></div>
        <p v-if="!result.income.items.length" class="py-3 text-center text-sm text-gray-500">{{ t('fundsLedger.empty') }}</p>
        <div class="flex items-center justify-end gap-3 text-sm"><span>{{ t('fundsLedger.page', { page: result.income.page, total: result.income.total }) }}</span>
          <button class="btn btn-secondary" :disabled="loading || result.income.page <= 1" @click="page('income', -1)">{{ t('profitOps.previous') }}</button>
          <button class="btn btn-secondary" :disabled="loading || result.income.page * result.income.page_size >= result.income.total" @click="page('income', 1)">{{ t('profitOps.next') }}</button></div>
      </section>
      <section class="card space-y-3 p-4" data-testid="funds-costs">
        <h3 class="font-semibold">{{ t('fundsLedger.costDetails') }}</h3>
        <div class="overflow-x-auto"><table class="w-full min-w-[700px] text-left text-sm">
          <thead class="text-gray-500"><tr><th class="p-3">{{ t('profitOps.costRecords.channel') }}</th><th class="p-3">{{ t('fundsLedger.amount') }}</th><th class="p-3">{{ t('profitOps.costRecords.method') }}</th><th class="p-3">{{ t('profitOps.costRecords.time') }}</th></tr></thead>
          <tbody><tr v-for="row in result.costs.items" :key="row.id" class="border-t">
            <td class="p-3">{{ row.channel_name }}</td><td class="p-3 tabular-nums">¥ {{ money(row.amount) }}</td><td class="p-3">{{ t('profitOps.costRecords.methods.' + row.payment_method) }}</td>
            <td class="whitespace-nowrap p-3">{{ date(row.recharged_at) }}</td>
          </tr></tbody>
        </table></div>
        <p v-if="!result.costs.items.length" class="py-3 text-center text-sm text-gray-500">{{ t('fundsLedger.empty') }}</p>
        <div class="flex items-center justify-end gap-3 text-sm"><span>{{ t('fundsLedger.page', { page: result.costs.page, total: result.costs.total }) }}</span>
          <button class="btn btn-secondary" :disabled="loading || result.costs.page <= 1" @click="page('cost', -1)">{{ t('profitOps.previous') }}</button>
          <button class="btn btn-secondary" :disabled="loading || result.costs.page * result.costs.page_size >= result.costs.total" @click="page('cost', 1)">{{ t('profitOps.next') }}</button></div>
      </section>
    </template>
  </section>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { readFundsLedger, type FundsLedgerQuery, type FundsLedgerSnapshot } from '@/api/admin/fundsLedger'
const props = withDefaults(defineProps<{ active?: boolean }>(), { active: true })
const { t, locale } = useI18n(), auth = useAuthStore()
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const presets = ['today', 'yesterday', 'thisWeek', 'lastWeek', 'last24h', 'last48h', 'thisMonth', 'lastMonth'] as const
const summaryKeys = ['income', 'cost', 'profit', 'margin'] as const
const from = ref(''), until = ref(''), loading = ref(false), error = ref('')
const result = shallowRef<FundsLedgerSnapshot | null>(null), applied = shallowRef<FundsLedgerQuery | null>(null)
let controller: AbortController | undefined, version = 0, alive = true
function local(d: Date) { return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 19) }
function date(value: string) { return new Date(value).toLocaleString(locale.value) }
function money(value: string | null) {
 if (value === null) return '—'
 const [integer, fraction = ''] = value.split('.')
 return integer + '.' + fraction.replace(/0+$/, '').padEnd(2, '0')
}
function percent(value: string | null) { return value === null ? '—' : Number(value).toFixed(2) + '%' }
function setPreset(preset: typeof presets[number], submit = true) {
 let end = new Date()
 let start = new Date(end)
 start.setHours(0, 0, 0, 0)
 switch (preset) {
  case 'yesterday':
   end = new Date(start)
   start.setDate(start.getDate() - 1)
   break
  case 'thisWeek':
  case 'lastWeek':
   start.setDate(start.getDate() - (start.getDay() + 6) % 7)
   if (preset === 'lastWeek') {
    end = new Date(start)
    start.setDate(start.getDate() - 7)
   }
   break
  case 'last24h':
  case 'last48h':
   start = new Date(end.getTime() - (preset === 'last24h' ? 24 : 48) * 3600000)
   break
  case 'thisMonth':
  case 'lastMonth':
   start.setDate(1)
   if (preset === 'lastMonth') {
    end = new Date(start)
    start.setMonth(start.getMonth() - 1)
   }
   break
 }
 from.value = local(start); until.value = local(end)
 if (submit) void apply()
}
setPreset('thisMonth', false)
async function apply() {
 const start = new Date(from.value), end = new Date(until.value)
 if (!Number.isFinite(start.getTime()) || !Number.isFinite(end.getTime()) || start.getFullYear() < 1970 || start >= end) {
  error.value = t('fundsLedger.invalid'); return
 }
 await load({ from: start.toISOString(), until: end.toISOString(), income_page: 1, cost_page: 1, page_size: 20 })
}
async function load(query: FundsLedgerQuery) {
 controller?.abort(); controller = new AbortController()
 const current = ++version; loading.value = true; error.value = ''
 try {
  const next = await readFundsLedger(query, controller.signal)
  if (alive && current === version) { result.value = next; applied.value = query }
 } catch { if (alive && current === version) error.value = t('fundsLedger.failed') }
 finally { if (alive && current === version) loading.value = false }
}
function page(kind: 'income' | 'cost', change: number) {
 if (!applied.value || loading.value) return
 const key = kind === 'income' ? 'income_page' : 'cost_page'
 void load({ ...applied.value, [key]: applied.value[key] + change })
}
function refresh() { return applied.value ? load(applied.value) : apply() }
watch(() => props.active, active => { if (!active) { version++; controller?.abort(); loading.value = false } else if (!result.value) void refresh() })
onMounted(() => { if (props.active) void apply() })
onBeforeUnmount(() => { alive = false; controller?.abort() })
defineExpose({ refresh })
</script>
