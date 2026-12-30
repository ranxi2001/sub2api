<template>
  <component :is="embedded ? 'div' : AppLayout">
    <div class="min-w-0 space-y-5">
      <header v-if="!dashboard" class="flex flex-wrap items-start justify-between gap-3">
        <div>
          <component :is="embedded ? 'h2' : 'h1'" :id="headingId" class="font-semibold" :class="embedded ? 'text-lg' : 'text-2xl'">{{ t('profitOps.title') }}</component>
          <p class="mt-2 text-sm text-gray-500">{{ t('profitOps.description') }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button v-if="!accountUsage" class="btn btn-secondary" data-testid="refresh-wallet" :disabled="loading" @click="load(true)">{{ t('profitOps.refreshWallet') }}</button>
          <button class="btn btn-secondary" data-testid="refresh-operations" :disabled="loading" @click="load(false, true)">{{ t('profitOps.refresh') }}</button>
        </div>
      </header>
      <SmartOpsNav v-if="!embedded" />
      <UpstreamChannelManager v-if="!embedded || (dashboard && !accountUsage)" @changed="load"><ProfitProviders v-if="auth.isAdmin" @changed="load" /></UpstreamChannelManager>
      <form data-testid="profit-filters" class="card flex flex-wrap items-end gap-3 p-4 text-sm" @submit.prevent="apply">
        <label class="min-w-0 flex-auto">{{ t('profitOps.from') }}<input v-model="from" type="datetime-local" class="input mt-1 w-full" required /></label>
        <label class="min-w-0 flex-auto">{{ t('profitOps.until') }}<input v-model="until" type="datetime-local" class="input mt-1 w-full" required /></label>
        <button class="btn btn-primary" :disabled="loading">{{ t('profitOps.apply') }}</button>
        <button v-if="dashboard" type="button" class="btn btn-secondary" data-testid="refresh-operations" :disabled="loading" @click="load(false, true)">{{ t('profitOps.refresh') }}</button>
        <button v-if="dashboard && !accountUsage" type="button" class="btn btn-secondary" data-testid="refresh-wallet" :disabled="loading" @click="load(true)">{{ t('profitOps.refreshWallet') }}</button>
        <details class="w-full" :open="!dashboard">
          <summary class="cursor-pointer font-medium text-gray-600 dark:text-gray-300">{{ t('profitOps.filters') }}</summary>
          <div class="mt-3 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <label>{{ t('profitOps.account') }}<input v-model.number="draft.account_id" type="number" min="0" class="input w-full" /></label>
            <label>{{ t('profitOps.group') }}<input v-model.number="draft.group_id" type="number" min="0" class="input w-full" /></label>
            <label>{{ t('profitOps.upstream') }}<input v-model="draft.upstream" maxlength="2048" class="input w-full" @input="draft.channel_id = 0" /></label>
            <label>{{ t('profitOps.model') }}<input v-model="draft.model" data-testid="model-filter" maxlength="200" class="input w-full" /></label>
            <label>{{ t('profitOps.modelScope') }}<select v-model="draft.model_scope" data-testid="model-scope" class="input w-full"><option value="public">{{ t('profitOps.public') }}</option><option value="recorded">{{ t('profitOps.recorded') }}</option><option value="upstream">{{ t('profitOps.upstreamModel') }}</option></select></label>
            <label>{{ t('profitOps.dimension') }}<select v-model="draft.dimension" class="input w-full"><option value="upstream">{{ t('profitOps.upstream') }}</option><option value="account">{{ t('profitOps.account') }}</option><option value="model">{{ t('profitOps.model') }}</option></select></label>
            <label>{{ t('profitOps.sort') }}<select v-model="draft.sort" data-testid="sort-filter" class="input w-full"><option v-for="key in sortKeys" :key="key" :value="key">{{ t(`profitOps.${key}`) }}</option></select></label>
            <label>{{ t('profitOps.direction') }}<select v-model="draft.direction" class="input w-full"><option value="desc">{{ t('profitOps.desc') }}</option><option value="asc">{{ t('profitOps.asc') }}</option></select></label>
          </div>
        </details>
        <div class="flex w-full flex-wrap items-center gap-2 border-t border-gray-100 pt-3 dark:border-dark-700">
          <template v-for="preset in timePresets" :key="preset">
            <button type="button" class="rounded-lg bg-gray-100 px-3 py-1.5 text-xs font-medium transition hover:bg-primary-100 dark:bg-dark-800 dark:hover:bg-dark-700" :data-testid="`${preset}-filter`" :disabled="loading" @click="selectTimeRange(preset)">{{ t(`profitOps.${preset}`) }}</button>
            <NewFeatureBadge v-if="preset === 'today'" :notice-id="NEW_FEATURE_NOTICES.profitOperationsToday" :user-id="auth.user?.id" />
          </template>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.profitOperationsTimeRanges" :user-id="auth.user?.id" />
        </div>
      </form>
      <div v-if="error" class="card flex flex-wrap items-center justify-between gap-3 border-red-200 p-5 text-sm text-red-700 dark:border-red-900 dark:text-red-300">
        <span role="alert">{{ error }}</span><button class="btn btn-secondary" @click="load()">{{ t('profitOps.refresh') }}</button>
      </div>
      <div v-if="loading" class="card flex items-center justify-center gap-3 p-8 text-sm"><span class="spinner h-4 w-4 border-2 border-primary-500" aria-hidden="true"></span><span role="status">{{ t('profitOps.loading') }}</span></div>
      <template v-if="snapshot && !error">
        <section class="space-y-3" data-testid="profit-summary">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 class="font-semibold">{{ t('profitOps.summary') }}</h2>
            <p class="break-words text-xs tabular-nums text-gray-500 dark:text-gray-400" data-testid="applied-scope">{{ synced(snapshot.scope.from) }} ≤ t &lt; {{ synced(snapshot.scope.until) }} · <span v-if="applied.channel_id" data-testid="profit-current-channel">{{ t('profitOps.entityScope') }} #{{ applied.channel_id }} · </span>{{ snapshot.currency }} · {{ t('profitOps.queried') }} {{ synced(snapshot.queried_at) }}<span v-if="snapshot.usage.wallet_synced_at" data-testid="wallet-synced"> · {{ t('profitOps.walletSynced', { time: synced(snapshot.usage.wallet_synced_at) }) }}</span></p>
          </div>
          <dl class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <div v-for="key in amountKeys" :key="key" class="card min-w-0 p-4">
              <dt class="text-sm text-gray-500 dark:text-gray-400">{{ metricLabel(key, snapshot.usage.summary) }}</dt>
              <dd :data-field="key" class="mt-2 break-words text-2xl font-semibold tracking-tight tabular-nums" :class="tone(snapshot.usage.summary, key)">{{ formatMetric(snapshot.usage.summary, key) }}</dd>
            </div>
          </dl>
          <p class="text-sm" data-testid="cost-source">{{ t('profitOps.costSource') }} · {{ sourceLabel(snapshot.usage.summary) }}</p>
          <p v-if="!accountUsage" class="text-xs leading-6 text-gray-500">{{ t('profitOps.subscription') }} {{ snapshot.usage.summary.subscription_requests }} · {{ t('profitOps.deleted') }} {{ snapshot.usage.summary.deleted_account_requests }} · {{ t('profitOps.unknownUpstream') }} {{ snapshot.usage.summary.unknown_upstream_requests }}</p>
          <p v-if="snapshot.usage.summary.cost_source === 'procurement_coverage'" class="text-xs text-gray-500">{{ t('profitOps.costEvidence', { settled: number(snapshot.usage.summary.covered_reconciled_cost), estimated: number(snapshot.usage.summary.covered_estimated_cost), unknown: number(snapshot.usage.summary.unknown_cost_income), current: snapshot.usage.summary.current_config_requests }) }}</p>
          <p v-else-if="!accountUsage" class="text-xs text-gray-500">{{ t('profitOps.unknownIncome') }} {{ snapshot.usage.summary.unknown_income_requests }} · {{ t('profitOps.unknownStandard') }} {{ snapshot.usage.summary.unknown_standard_requests }} · {{ t('profitOps.unmeteredZero') }} {{ snapshot.usage.summary.unmetered_zero_records }}<br />{{ t('profitOps.configUpdated') }} {{ snapshot.usage.summary.oldest_config_updated_at || '—' }} → {{ snapshot.usage.summary.latest_config_updated_at || '—' }}</p>
        </section>
        <section class="card space-y-4 p-4">
          <div class="flex flex-wrap items-center justify-between gap-3"><h2 class="font-semibold">{{ t('profitOps.compare') }} · {{ t(`profitOps.${applied.dimension}`) }}</h2><button class="btn btn-secondary" @click="overview">{{ t('profitOps.overview') }}</button></div>
          <EmptyState v-if="!snapshot.usage.rows.length" :title="t('profitOps.empty')" />
          <div v-else class="overflow-x-auto">
            <table class="w-full min-w-[1000px] text-left text-sm" data-testid="profit-drilldown">
              <thead class="bg-gray-50 text-xs text-gray-600 dark:bg-dark-800 dark:text-gray-300"><tr><th scope="col" class="p-3">{{ t(`profitOps.${applied.dimension}`) }}</th><th v-for="key in amountKeys" :key="key" scope="col" class="p-3 text-right">{{ metricLabel(key, snapshot.usage.summary) }}</th><th scope="col" class="p-3">{{ t('profitOps.costSource') }}</th><th v-if="!accountUsage" scope="col">P50 / P90 / P95 (ms)</th><th v-if="!accountUsage" scope="col">{{ t('profitOps.duration') }}</th></tr></thead>
              <tbody><tr v-for="row in snapshot.usage.rows" :key="row.key" class="border-t transition-colors hover:bg-gray-50 dark:border-dark-700 dark:hover:bg-dark-800">
                <th scope="row" class="max-w-80 break-all p-2 font-normal">
                  <button v-if="applied.dimension !== 'model'" class="text-left font-medium text-primary-700 hover:underline dark:text-primary-300" data-testid="drill-row" @click="drill(row)">{{ row.name }}</button><span v-else>{{ row.name }}</span>
                  <span v-if="applied.dimension === 'upstream'" class="block text-xs text-gray-500">{{ t(`upstreamEntities.${row.assignment || (row.key.startsWith('unknown:') ? 'unbound_unknown' : 'unbound_url')}`) }}<span v-if="row.channel_id"> #{{ row.channel_id }} · {{ row.channel_code }} · {{ row.channel_remark }}</span></span>
                </th>
                <td v-for="key in amountKeys" :key="key" class="whitespace-nowrap p-3 text-right tabular-nums" :class="tone(row, key)"><span v-if="metricLabel(key, row) !== metricLabel(key, snapshot.usage.summary)" class="block text-xs text-gray-500">{{ metricLabel(key, row) }}</span><span :data-field="key">{{ formatMetric(row, key) }}</span></td>
                <td class="p-2"><span data-testid="cost-source">{{ sourceLabel(row) }}</span><span v-if="row.wallet_observed_at || row.wallet_error_at" class="block text-xs text-gray-500">{{ synced(row.wallet_observed_at || row.wallet_error_at || '') }}</span></td>
                <td v-if="!accountUsage">{{ number(row.p50_ms, 0) }} / {{ number(row.p90_ms, 0) }} / {{ number(row.p95_ms, 0) }}<span class="block text-xs">{{ t('profitOps.samples') }} {{ row.samples }} / {{ t('profitOps.unknown') }} {{ row.unknown_samples }}</span></td><td v-if="!accountUsage">{{ number(row.duration_p90_ms,0) }}</td>
              </tr></tbody>
              <tfoot class="border-t bg-gray-50 font-semibold dark:border-dark-700 dark:bg-dark-800">
                <tr><th class="p-3" scope="row">{{ t('profitOps.total') }}</th>
                  <td v-for="key in amountKeys" :key="key" class="p-3 text-right tabular-nums" :class="tone(snapshot.usage.summary, key)">{{ formatMetric(snapshot.usage.summary, key) }}</td>
                  <td :colspan="accountUsage ? 1 : 3"></td>
                </tr>
              </tfoot>
            </table>
          </div>
          <p v-if="!accountUsage" class="text-xs text-gray-500">{{ t('profitOps.latencyNote') }}</p>
          <div class="flex flex-wrap items-center gap-3"><button class="btn btn-secondary" :disabled="loading || applied.page <= 1" @click="page(-1)">{{ t('profitOps.previous') }}</button><span>{{ applied.page }} · {{ snapshot.usage.total }}</span><button class="btn btn-secondary" data-testid="operations-next" :disabled="loading || applied.page * applied.page_size >= Math.max(snapshot.usage.total, snapshot.usage.catalog_total || 0, snapshot.quality.data?.total || 0, applied.channel_id || applied.upstream || applied.account_id ? snapshot.usage.member_total || 0 : 0)" @click="page(1)">{{ t('profitOps.next') }}</button></div>
        </section>
        <details v-if="snapshot.usage.catalog?.length" class="card space-y-3 p-4"><summary class="cursor-pointer text-sm font-medium">{{ t('profitOps.discovery') }}</summary><p class="text-xs text-gray-500">{{ t('profitOps.discoveryNote') }}</p><div class="flex flex-wrap gap-2"><button v-for="c in snapshot.usage.catalog" :key="c.key" class="btn btn-secondary max-w-full break-all" @click="selectUpstream(c.key,c.channel_id || 0)">{{ c.name }} · {{ c.accounts }}</button></div><p class="text-xs">{{ applied.page }} · {{ snapshot.usage.catalog_total }}</p></details>
        <section v-if="applied.channel_id || applied.upstream || applied.account_id" class="card space-y-3 p-4"><h2 class="font-semibold">{{ t('profitOps.currentMembers') }}</h2><p class="text-xs text-gray-500">{{ t('profitOps.memberNote') }}</p><div class="flex flex-wrap gap-2"><button v-for="a in snapshot.usage.members" :key="a.id" class="btn btn-secondary" data-testid="member-drill" @click="selectAccount(a.id)">{{ a.name }} #{{ a.id }} <template v-if="!accountUsage">· {{ a.cost_basis }} × {{ number(a.multiplier,4) }}</template></button></div><p class="text-xs">{{ applied.page }} · {{ snapshot.usage.member_total }}</p></section>
        <details v-if="!accountUsage" class="card p-4"><summary>{{ t('profitOps.accountBasis') }} ({{ snapshot.usage.accounts.length }} / {{ snapshot.usage.account_details_limit }})</summary><p class="my-2 text-xs">{{ t('profitOps.basisLimit') }}</p><div class="overflow-x-auto"><table class="min-w-[800px] text-left text-sm"><thead class="bg-gray-50 text-xs text-gray-600 dark:bg-dark-800 dark:text-gray-300"><tr><th>{{ t('profitOps.account') }}</th><th>{{ t('profitOps.upstream') }}</th><th>{{ t('profitOps.costBasis') }}</th><th>{{ t('profitOps.configUpdated') }}</th></tr></thead><tbody><tr v-for="a in snapshot.usage.accounts" :key="a.id"><td class="p-3">{{ a.name }} #{{ a.id }} {{ a.deleted ? t('profitOps.deleted') : '' }}</td><td class="max-w-80 break-all">{{ a.key }} · {{ a.attribution }}</td><td>{{ a.cost_basis }} × {{ number(a.multiplier,4) }}</td><td>{{ a.updated_at }}</td></tr></tbody></table></div></details>
        <section v-if="snapshot.usage.capacity" class="card space-y-2 p-4"><h2 class="font-semibold">{{ t('profitOps.capacity') }}</h2><p>{{ t('profitOps.account') }} {{ snapshot.usage.capacity.accounts }} · {{ t('profitOps.schedulable') }} {{ snapshot.usage.capacity.schedulable }} · {{ t('profitOps.concurrency') }} {{ snapshot.usage.capacity.configured_concurrency }}</p><p class="text-xs text-gray-500">{{ t('profitOps.capacityNote') }}</p></section>
        <section v-if="!accountUsage" class="card space-y-3 p-4"><h2 class="font-semibold">{{ t('profitOps.quality') }}</h2><p class="text-sm text-gray-500">{{ t('profitOps.qualityNote') }}</p><p v-if="snapshot.quality.status !== 'ready'" role="alert">{{ snapshot.quality.error }}</p><template v-else-if="snapshot.quality.data"><p>{{ t('profitOps.rounds') }} {{ snapshot.quality.data.summary.rounds }} · {{ t('profitOps.passed') }} {{ snapshot.quality.data.summary.passed }} · {{ t('profitOps.degraded') }} {{ snapshot.quality.data.summary.degraded }} · {{ t('profitOps.inconclusive') }} {{ snapshot.quality.data.summary.inconclusive }}</p><div class="overflow-x-auto"><table class="w-full min-w-[650px] text-left text-sm"><tbody><tr v-for="round in snapshot.quality.data.rows" :key="round.id"><td class="p-2">#{{ round.account_id }}</td><td>{{ round.measured_model }}</td><td>{{ round.observed_at }}</td><td>{{ round.outcome }} ({{ round.round_probes }} / {{ round.round_expected ?? '—' }})</td><td><a class="underline text-primary-600" :href="`/admin/account-quality?plan_id=${round.plan_id}`">{{ t('profitOps.plan') }} #{{ round.plan_id }}</a></td></tr></tbody></table></div><p class="text-xs">{{ t('profitOps.pageScope') }} {{ applied.page }} · {{ snapshot.quality.data.total }}</p></template><a class="text-primary-600 underline" href="/admin/account-quality">{{ t('profitOps.quality') }}</a></section>
        <section v-if="!accountUsage" class="card space-y-3 p-4"><h2 class="font-semibold">{{ t('profitOps.errors') }}</h2><p class="text-sm text-gray-500">{{ t('profitOps.errorNote') }}</p><p v-if="snapshot.errors.status !== 'ready'" role="alert">{{ snapshot.errors.error }}</p><template v-else-if="snapshot.errors.data"><p>{{ t('profitOps.errorRecords') }} {{ snapshot.errors.data.records }} · 5xx {{ snapshot.errors.data.upstream_5xx }}</p><p v-for="(row, i) in snapshot.errors.data.rows" :key="i" class="text-sm">{{ row.error_type }} / {{ row.error_phase }} / {{ row.status_code }}: {{ row.records }}</p></template><a class="text-primary-600 underline" href="/admin/ops">{{ t('profitOps.errors') }}</a></section>
      </template>
      <details class="card px-4 py-3 text-sm">
        <summary class="cursor-pointer font-medium text-primary-700 dark:text-primary-300">{{ t('profitOps.method') }}</summary>
        <p class="mt-3 leading-6">{{ t(accountUsage ? 'profitOps.accountUsageAttribution' : 'profitOps.attribution') }}</p>
        <p class="mt-2 leading-6">{{ t(accountUsage ? 'profitOps.accountUsageFormula' : 'profitOps.formula') }}</p><p v-if="!accountUsage" class="mt-2 text-sm leading-6">{{ t('profitOps.incomeNote') }}</p><p v-if="!accountUsage" class="mt-2 text-sm leading-6">{{ t('profitOps.unknownNote') }}</p></details>
    </div>
  </component>
</template>
<script setup lang="ts">
import { computed, watch, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { useAuthStore } from '@/stores/auth'
import SmartOpsNav from './SmartOpsNav.vue'
import UpstreamChannelManager from './UpstreamChannelManager.vue'
import ProfitProviders from './ProfitProviders.vue'
import { readProfitOperations, type OperationsQuery, type OperationsSnapshot, type OperationsRow, type ProfitMetrics } from '@/api/admin/profitOperations'
const props = withDefaults(defineProps<{ embedded?: boolean; dashboard?: boolean; headingId?: string; active?: boolean; scope?: Partial<OperationsQuery> }>(), {active:true})
const emit = defineEmits<{ scope: [value: OperationsQuery]; refreshed: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const amountKeys = ['requests','standard_charge','request_income','upstream_cost','gross_profit','gross_margin'] as const
type Metric = typeof amountKeys[number]
const estimateLabels = { upstream_cost: 'estimated_cost', gross_profit: 'estimated_profit', gross_margin: 'margin' } as const
function isCostMetric(key: Metric): key is keyof typeof estimateLabels { return key in estimateLabels }
const sortKeys = [...amountKeys, 'name']
const timePresets = ['today', 'yesterday', 'thisWeek', 'lastWeek', 'last24h', 'last48h', 'thisMonth', 'lastMonth'] as const
const at = new Date(), start = new Date(at)
start.setHours(0,0,0,0)
const local = (d: Date) => new Date(d.getTime()-d.getTimezoneOffset()*60000).toISOString().slice(0,16)
const from=ref(local(start)), until=ref(local(at))
const initial: OperationsQuery = { from:start.toISOString(),until:at.toISOString(),upstream:'',channel_id:0,account_id:0,group_id:0,model:'',model_scope:'public',dimension:'upstream',sort:'requests',direction:'desc',page:1,page_size:20 }
Object.assign(initial, props.scope)
from.value=local(new Date(initial.from)); until.value=local(new Date(initial.until))
const draft=ref<OperationsQuery>({...initial}), applied=ref<OperationsQuery>({...initial})
const snapshot=ref<OperationsSnapshot|null>(null), loading=ref(false), error=ref('')
const accountUsage = computed<boolean>(previous => snapshot.value ? snapshot.value.usage.basis === 'account_usage' : previous ?? true)
let request=0, alive=true, controller: AbortController|undefined
function number(v: number|null|undefined, decimals=2) { return v==null || !Number.isFinite(v) ? t('profitOps.unknown') : v.toLocaleString(undefined,{minimumFractionDigits:decimals,maximumFractionDigits:decimals}) }
function metricLabel(key: Metric, m: ProfitMetrics) {
 if (accountUsage.value && key === 'upstream_cost') return t('profitOps.profitCost')
 if (accountUsage.value && key === 'request_income') return t('profitOps.accountUsageIncome')
 return t(`profitOps.${m.requests > 0 && m.supplier_requests === 0 && isCostMetric(key) ? estimateLabels[key] : key}`)
}
function estimateText(m: ProfitMetrics) {
 const unbound = m.requests - m.supplier_requests
 return t('profitOps.estimateCoverage', { estimates: m.estimated_requests, unbound })
}
function walletText(m: ProfitMetrics) {
 return t(m.cost_source === 'wallet_window' || m.wallet_basis === 'wallet_window' ? 'profitOps.walletWindow' : 'profitOps.walletToday')
}
function sourceLabel(m: ProfitMetrics) {
 if (m.cost_source === 'settlement_currency_unknown') return t('profitOps.settlementCurrencyUnknown')
 if (m.cost_source === 'procurement_coverage') return t('profitOps.pricedRequests', { known: m.cost_covered_requests, total: m.requests })
 if (m.cost_source === 'account_procurement') return t('profitOps.accountProcurementSource')
 if (m.cost_source === 'account_usage') return t('profitOps.accountUsageCost')
 if (m.requests === 0) return '—'
 const estimate = m.supplier_requests < m.requests ? estimateText(m) : ''
 switch (m.cost_source) {
  case 'wallet_today':
  case 'wallet_window': return walletText(m)
  case 'mixed': return [walletText(m), estimate].filter(Boolean).join(' · ')
  case 'wallet_unavailable': return m.wallet_error ? `${t('profitOps.walletUnavailable')} · ${m.wallet_error}` : t('profitOps.walletUnavailable')
  case 'wallet_not_split': return t('profitOps.walletNotSplit')
  case 'wallet_currency': return t('profitOps.walletCurrency', { currency: m.wallet_currency || t('profitOps.unknown') })
  case 'estimate': return estimate || estimateText(m)
  default: return m.supplier_requests === 0 ? (estimate || estimateText(m)) : t('profitOps.unknown')
 }
}
function synced(value: string) {
 const parsed = new Date(value)
 return Number.isFinite(parsed.getTime()) ? parsed.toLocaleString() : value
}
function tone(metrics: ProfitMetrics, key: Metric) {
 if (key !== 'gross_profit' && key !== 'gross_margin') return ''
 const value = metrics[key]
 if (!value) return ''
 return value > 0 ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'
}
function formatMetric(m: ProfitMetrics, key: Metric) {
 if (key !== 'requests' && m.cost_source === 'settlement_currency_unknown') return t('profitOps.amountUnavailable')
 if (isCostMetric(key) && (m.cost_source === 'wallet_unavailable' || m.cost_source === 'wallet_not_split' || m.cost_source === 'wallet_currency')) return t('profitOps.amountUnavailable')
 if (key === 'gross_margin') return m.gross_margin == null || !Number.isFinite(m.gross_margin) ? t('profitOps.unknown') : `${(m.gross_margin * 100).toFixed(2)}%`
 return number(m[key], key === 'requests' ? 0 : 2)
}
async function load(forceWallet = false, forceReport = false) {
 if(props.active===false)return
 emit('scope', {...applied.value})
 const id=++request; controller?.abort(); controller=new AbortController(); loading.value=true; error.value=''; snapshot.value=null
 try { const next=(forceReport ? await readProfitOperations({...applied.value},controller.signal,forceWallet,true) : await readProfitOperations({...applied.value},controller.signal,forceWallet)); if(alive && request===id) { snapshot.value=next; if(forceReport || forceWallet) emit('refreshed') } }
 catch (cause) {
  if(alive && request===id) {
   const failure=cause as { status?: number; reason?: string; code?: string } | null
   const timedOut=failure?.status===504 || failure?.reason==='PROFIT_OPERATIONS_TIMEOUT' || failure?.code==='ECONNABORTED' || failure?.code==='ETIMEDOUT'
   const building=failure?.reason==='ACCOUNT_USAGE_BUILDING' || failure?.code==='ACCOUNT_USAGE_BUILDING'
   error.value=t(building ? 'profitOps.accountUsageBuilding' : timedOut ? 'profitOps.queryTimeout' : 'profitOps.queryFailed')
  }
 }
 finally { if(alive && request===id) loading.value=false }
}
function apply() { const a=new Date(from.value), b=new Date(until.value); if(!Number.isFinite(a.getTime())||!Number.isFinite(b.getTime())||b<=a||b.getTime()-a.getTime()>32*86400000){error.value=t('profitOps.invalidRange');return} applied.value={...draft.value,from:a.toISOString(),until:b.toISOString(),page:1};void load() }
function selectTimeRange(preset: typeof timePresets[number]) {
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
 applied.value = { ...draft.value, from: start.toISOString(), until: end.toISOString(), page: 1 }
 from.value = local(start)
 until.value = local(end)
 void load()
}
function page(delta:number){applied.value={...applied.value,page:applied.value.page+delta};void load()}
function drill(row:OperationsRow){if(applied.value.dimension==='upstream'){const id=row.channel_id||0;applied.value={...applied.value,upstream:id?'':row.key,channel_id:id,account_id:0,dimension:'account',page:1}}else if(applied.value.dimension==='account'){applied.value={...applied.value,account_id:Number(row.key),dimension:'model',page:1}}draft.value={...applied.value};void load()}
function selectUpstream(key:string,channelID=0){applied.value={...applied.value,upstream:channelID?'':key,channel_id:channelID,account_id:0,dimension:'account',page:1};draft.value={...applied.value};void load()}
function selectAccount(id:number){applied.value={...applied.value,account_id:id,dimension:'model',page:1};draft.value={...applied.value};void load()}
function overview(){applied.value={...applied.value,upstream:'',channel_id:0,account_id:0,dimension:'upstream',page:1};draft.value={...applied.value};void load()}
watch(() => props.scope, scope => {
 if (!scope) return
 const next={...applied.value,...scope}
 if(JSON.stringify(next)===JSON.stringify(applied.value)) return
 applied.value=next; draft.value={...next}; from.value=local(new Date(next.from));until.value=local(new Date(next.until));void load()
}, {deep:true})
watch(() => props.active, (active,previous) => { if(active && previous===false && (!snapshot.value || JSON.stringify(snapshot.value.scope)!==JSON.stringify(applied.value))) void load() })
onMounted(() => { void load() })
onBeforeUnmount(()=>{alive=false;request++;controller?.abort()})
</script>
