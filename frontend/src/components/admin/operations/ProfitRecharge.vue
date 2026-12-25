<template>
  <div class="space-y-5">
    <form class="card flex flex-wrap items-end gap-3 p-4 text-sm" @submit.prevent="apply">
      <label class="min-w-0 flex-auto">{{ t('fundsLedger.from') }}
        <input v-model="from" class="input mt-1 w-full" type="datetime-local" step="1" required />
      </label>
      <label class="min-w-0 flex-auto">{{ t('fundsLedger.until') }}
        <input v-model="until" class="input mt-1 w-full" type="datetime-local" step="1" required />
      </label>
      <button class="btn btn-primary" :disabled="loading">{{ t('profitOps.apply') }}</button>
      <div class="flex w-full flex-wrap items-center gap-2 border-t border-gray-100 pt-3 dark:border-dark-700">
        <button v-for="key in presets" :key="key" type="button" :disabled="loading"
          class="rounded-lg bg-gray-100 px-3 py-1.5 text-xs font-medium transition hover:bg-primary-100 dark:bg-dark-800 dark:hover:bg-dark-700"
          @click="preset(key)">{{ t(`profitOps.${key}`) }}</button>
        <span class="text-xs text-gray-500 dark:text-gray-400 sm:ml-auto">{{ t('fundsLedger.timezone', { timezone }) }}</span>
      </div>
    </form>
    <div v-if="loading" class="card flex items-center justify-center gap-3 p-8 text-sm"><LoadingSpinner size="sm" />{{ t('fundsLedger.loading') }}</div>
    <div v-else-if="error" role="alert" class="card flex flex-wrap items-center justify-between gap-3 border-red-200 p-5 text-sm text-red-700 dark:border-red-900 dark:text-red-300">
      {{ t(error) }}<button class="btn btn-secondary" @click="apply">{{ t('profitOps.refresh') }}</button>
    </div>
    <template v-if="report && !error">
      <div class="grid gap-4 md:grid-cols-3">
        <article v-for="key in metrics" :key="key" class="card min-w-0 p-5" :class="key === 'profit' && 'ring-1 ring-primary-500/30'">
          <h2 class="flex items-center gap-2 text-sm text-gray-600 dark:text-gray-300">
            <span class="rounded-lg bg-primary-50 p-2 text-primary-600 dark:bg-primary-900/30 dark:text-primary-300"><Icon :name="icons[key]" size="sm" /></span>
            {{ t(`profitOps.${key}`) }}
            <span v-if="!report.summary.complete && key !== 'cost'" class="badge badge-warning">{{ t('fundsLedger.knownOnly') }}</span>
          </h2>
          <p class="mt-3 break-words text-3xl font-semibold tracking-tight tabular-nums" :class="key === 'profit' && tone(report.summary.profit)">
            {{ money(report.summary[key]) }}
          </p>
        </article>
      </div>
      <div class="space-y-1 text-sm text-gray-600 dark:text-gray-300">
        <p>{{ t('profitOps.cashFormula') }}</p>
        <p v-if="report.summary.unknown_income" class="text-amber-700 dark:text-amber-300">{{ t('fundsLedger.unknownIncome', { count: report.summary.unknown_income }) }}</p>
        <p v-if="report.summary.book_value_income">{{ t('fundsLedger.bookValue', { count: report.summary.book_value_income }) }}</p>
        <p v-if="report.summary.refunded_orders">{{ t('fundsLedger.refundNote', { count: report.summary.refunded_orders }) }}</p>
        <p v-if="report.unlinked_legacy_card_orders">{{ t('fundsLedger.legacyCards', { count: report.unlinked_legacy_card_orders }) }}</p>
      </div>
      <section class="card overflow-hidden">
        <header class="space-y-2 p-5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 class="font-semibold">{{ t('profitOps.breakdown') }} <span class="badge badge-primary">CNY</span></h2>
            <span class="text-xs tabular-nums text-gray-500 dark:text-gray-400">{{ date(report.from) }} ≤ t &lt; {{ date(report.until) }}</span>
          </div>
          <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('profitOps.allocation') }}</p>
        </header>
        <EmptyState v-if="!report.rows.length" :title="t('fundsLedger.empty')" />
        <div v-else class="overflow-x-auto">
          <table class="w-full min-w-[680px] text-right text-sm tabular-nums">
            <thead><tr>
              <th class="text-left">{{ t('profitOps.costRecords.channel') }}</th>
              <th>{{ t('profitOps.income') }}</th><th>{{ t('profitOps.cost') }}</th><th>{{ t('profitOps.net') }}</th>
              <th>{{ t('profitOps.details') }}</th>
            </tr></thead>
            <tbody><tr v-for="row in report.rows" :key="row.channel_id" :class="selected === row.channel_id && 'bg-primary-50 dark:bg-primary-900/20'">
              <th scope="row" class="max-w-xs break-words text-left font-medium">
                {{ row.channel_name || t('profitOps.unassigned') }}
                <span v-if="row.channel_id" class="block break-all text-xs font-normal text-gray-500 dark:text-gray-400">{{ row.channel_id }}</span>
              </th>
              <td>{{ money(row.income) }}</td><td>{{ row.channel_id ? money(row.cost) : '—' }}</td>
              <td :class="tone(row.profit)">{{ money(row.profit) }}</td>
              <td><button class="inline-flex items-center gap-1 rounded-lg px-2 py-1 font-medium text-primary-700 hover:bg-primary-100 dark:text-primary-300 dark:hover:bg-dark-700"
                :disabled="loading" :aria-expanded="selected === row.channel_id" @click="drill(row.channel_id)">
                {{ t('profitOps.details') }} ({{ row.records }}) <Icon name="chevronRight" size="sm" />
              </button></td>
            </tr></tbody>
            <tfoot><tr><th class="text-left">{{ t('profitOps.total') }}</th>
              <td v-for="key in metrics" :key="key" :class="key === 'profit' && tone(report.summary.profit)">{{ money(report.summary[key]) }}</td><td></td>
            </tr></tfoot>
          </table>
        </div>
      </section>
      <section v-if="selected !== null && page" ref="details" class="card scroll-mt-6 overflow-hidden" tabindex="-1">
        <header class="flex items-center justify-between gap-3 p-5">
          <h2 class="font-semibold">{{ selected ? t('fundsLedger.costDetails') : t('fundsLedger.incomeDetails') }} · {{ selectedName }}</h2>
          <button class="btn btn-secondary" @click="selected = null">{{ t('profitOps.costRecords.close') }}</button>
        </header>
        <EmptyState v-if="!page.items.length" :title="t('fundsLedger.empty')" />
        <div v-else class="overflow-x-auto">
          <table class="w-full min-w-[580px] text-left text-sm">
            <thead><tr><th>{{ t('userRecharges.time') }}</th><th>{{ selected ? t('profitOps.costRecords.channel') : t('userRecharges.account') }}</th>
              <th>{{ t('userRecharges.method') }}</th><th class="text-right">{{ t('fundsLedger.amount') }}</th></tr></thead>
            <tbody><tr v-for="item in page.items" :key="item.id">
              <td class="tabular-nums">{{ date(item.recharged_at) }}</td>
              <template v-if="'user_id' in item">
                <td>{{ item.user_account || `#${item.user_id}` }}</td>
                <td>{{ t(`userRecharges.sources.${item.source}`) }} · {{ t(`userRecharges.methods.${item.method}`) }}</td>
                <td class="text-right tabular-nums">{{ item.included ? money(item.amount) : t('fundsLedger.notCounted') }}</td>
              </template>
              <template v-else>
                <td>{{ item.channel_name }}</td><td>{{ t(`profitOps.costRecords.methods.${item.payment_method}`) }}</td>
                <td class="text-right tabular-nums">{{ money(item.amount) }}</td>
              </template>
            </tr></tbody>
          </table>
        </div>
        <footer class="flex flex-wrap items-center justify-end gap-3 p-4 text-sm">
          {{ t('fundsLedger.page', { page: page.page, total: page.total }) }}
          <button class="btn btn-secondary" :disabled="loading || page.page <= 1" @click="drill(selected, page.page - 1)">{{ t('profitOps.previous') }}</button>
          <button class="btn btn-secondary" :disabled="loading || page.page * page.page_size >= page.total" @click="drill(selected, page.page + 1)">{{ t('profitOps.next') }}</button>
        </footer>
      </section>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { readRechargeSummary, type ProfitDates, type RechargeSummary } from '@/api/admin/profitOperations'
import EmptyState from '@/components/common/EmptyState.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'

const { t } = useI18n()
const metrics = ['income', 'cost', 'profit'] as const
const icons = { income: 'arrowDown', cost: 'arrowUp', profit: 'chartBar' } as const
const presets = ['today', 'yesterday', 'last24h', 'thisMonth'] as const
const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone
const local = (value: Date) => new Date(value.getTime() - value.getTimezoneOffset() * 60000).toISOString().slice(0, 19)
const date = (value: string) => new Date(value).toLocaleString()
const formatter = new Intl.NumberFormat(undefined, { style: 'currency', currency: 'CNY', maximumFractionDigits: 8 })
const money = (value: string | null) => value === null ? '—' : formatter.format(Number(value))
function tone(value: string) {
  if (!Number(value)) return ''
  return Number(value) > 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'
}
const from = ref(''), until = ref(''), error = ref(''), loading = ref(false)
const report = ref<RechargeSummary>()
const selected = ref<string | null>(null)
const selectedName = computed(() => report.value?.rows.find(row => row.channel_id === selected.value)?.channel_name || t('profitOps.unassigned'))
const page = computed(() => selected.value ? report.value?.costs : report.value?.income)
const details = ref<HTMLElement>()
let controller: AbortController | undefined

function preset(key: typeof presets[number]) {
  const end = new Date(), start = new Date(end)
  start.setHours(0, 0, 0, 0)
  if (key === 'thisMonth') start.setDate(1)
  if (key === 'last24h') start.setTime(end.getTime() - 86400000)
  if (key === 'yesterday') {
    end.setTime(start.getTime())
    start.setDate(start.getDate() - 1)
  }
  from.value = local(start)
  until.value = local(end)
  apply()
}

function apply() {
  const start = Date.parse(from.value), end = Date.parse(until.value)
  if (!(end > start) || end - start > 32 * 86400000) {
    error.value = 'profitOps.invalidRange'
    return
  }
  selected.value = null
  report.value = undefined
  void load({ from: new Date(start).toISOString(), until: new Date(end).toISOString() }, null, 1)
}

function drill(channel: string, number = 1) {
  if (!report.value) return
  const { from, until } = report.value
  void load({ from, until }, channel, number)
}

async function load(window: ProfitDates, channel: string | null, number: number) {
  controller?.abort()
  controller = new AbortController()
  const { signal } = controller
  error.value = ''
  loading.value = true
  try {
    const result = await readRechargeSummary({ ...window, page_size: 10, income_page: channel ? 1 : number,
      cost_page: channel ? number : 1, cost_channel_id: channel || undefined }, signal)
    if (signal.aborted) return
    report.value = result
    selected.value = channel
    await nextTick()
    details.value?.focus()
  } catch {
    if (!signal.aborted) error.value = 'profitOps.cashError'
  } finally {
    if (!signal.aborted) loading.value = false
  }
}
onMounted(() => preset('today'))
onBeforeUnmount(() => controller?.abort())
</script>

<style scoped>
th, td { @apply px-5 py-3; }
thead { @apply bg-gray-50 text-xs text-gray-600 dark:bg-dark-800 dark:text-gray-300; }
tbody tr { @apply border-t border-gray-100 transition-colors hover:bg-gray-50 dark:border-dark-700 dark:hover:bg-dark-800; }
tfoot { @apply border-t bg-gray-50 font-semibold dark:border-dark-700 dark:bg-dark-800; }
</style>
