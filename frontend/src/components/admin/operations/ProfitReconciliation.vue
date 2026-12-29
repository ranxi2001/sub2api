<template>
  <div class="space-y-4 text-sm">
    <div class="flex flex-wrap items-center gap-3">
      <label>{{ tr('上海日期', 'Shanghai date') }}
        <input v-model="day" type="date" class="input w-auto" :max="yesterday" :disabled="busy" @change="load()" />
      </label>
      <button v-if="report" class="btn btn-secondary" :disabled="busy" @click="load('toggle')">
        {{ report.enabled ? tr('关闭自动对账', 'Disable schedule') : tr('开启自动对账', 'Enable schedule') }}
      </button>
      <button v-if="report?.enabled" class="btn btn-primary" :disabled="busy" @click="load('run')">{{ tr('重新对账', 'Run now') }}</button>
      <span v-if="busy" role="status">{{ tr('处理中…', 'Working…') }}</span>
      <span v-else-if="report?.computed_at">{{ tr('计算于', 'Computed') }} {{ new Date(report.computed_at).toLocaleString() }}</span>
    </div>
    <p v-if="failed" role="alert">{{ tr('请求失败，请检查日期并重试。', 'Check the date and try again.') }}
      <button class="btn btn-secondary" @click="load()">{{ tr('重试', 'Retry') }}</button>
    </p>
    <p v-else-if="report && !report.enabled">{{ tr('开启后每天上海时间 04:30 核对昨日账目。', 'Enable to reconcile yesterday at 04:30 Shanghai time.') }}</p>
    <template v-else-if="report?.enabled">
      <p v-if="!report.rows.length">{{ report.computed_at ? tr('当日无数据', 'No data') : tr('当日尚未计算，可手动对账。', 'No report yet. Run manually to calculate.') }}</p>
      <template v-else>
        <p>{{ tr('钱包按标准价加权展示声明倍率。账号按完整上游账单核验。缺失值显示为 —，仅有总额时不拆分单价。', 'Wallet declarations are weighted by standard cost. Account checks require complete upstream reports. Missing values show —. Totals are never split.') }}</p>
        <section v-for="table in tables" :key="table.id" class="overflow-x-auto rounded-lg border border-gray-200 dark:border-gray-700">
          <table class="w-full whitespace-nowrap text-right tabular-nums">
            <caption class="p-3 text-left font-semibold">{{ table.title }}</caption>
            <thead><tr>
              <th>{{ tr('名称', 'Name') }}</th><th>{{ tr('状态', 'Status') }}</th><th>{{ tr('请求', 'Requests') }}</th>
              <th>{{ tr('收入', 'Revenue') }}</th><th>{{ tr('标准价', 'Standard') }}</th><th>{{ tr('期望成本', 'Expected') }}</th>
              <template v-if="table.id === 'group'"><th>{{ tr('毛利', 'Profit') }}</th><th>{{ tr('毛利率', 'Margin') }}</th></template>
              <template v-else>
                <th>{{ tr('上游金额', 'Upstream') }}</th><th v-if="table.id === 'wallet'">{{ tr('金额偏差', 'Amount gap') }}</th>
                <th>{{ tr('声明倍率', 'Declared ×') }}</th><th>{{ tr('实际综合倍率', 'Actual ×') }}</th><th>{{ tr('倍率偏离', 'Rate gap') }}</th>
                <template v-if="table.id === 'price'">
                  <th v-for="label in labels" :key="label">{{ label }}<br>{{ tr('每百万期望 / 实际 / 偏离 · token 比值', 'Expected / actual per M / gap · token ratio') }}</th>
                </template>
              </template>
            </tr></thead>
            <tbody><tr v-for="r in table.rows" :key="r.dimension_key" :class="tone(r)">
              <td>{{ r.dimension_name }} <small v-if="r.unlinked">{{ tr('未绑定', 'Unlinked') }}</small></td>
              <td>{{ r.status }}
                <span v-if="r.price_status === 'price_suspect' && r.status !== r.price_status"> · price_suspect</span>
                <div v-if="r.price_check === 'aggregate_only'">{{ tr('仅总额', 'Aggregate only') }}</div>
                <div v-if="r.reason">{{ tr('缺少上游窗口快照', 'Missing window snapshot') }}</div>
                <div v-else-if="r.status === 'unavailable'">{{ tr('上游明细、标准价或声明不足', 'Missing report, standard or declaration') }}</div>
                <div v-if="r.unrecorded_suspect">{{ tr('疑似无记录扣费', 'Possible unrecorded debit') }}</div>
                <div v-if="r.burn_anomaly">{{ tr('烧速异常', 'Burn anomaly') }}</div>
              </td>
              <td>{{ r.requests }}</td><td>{{ num(r.revenue) }}</td><td>{{ num(r.standard) }}</td><td>{{ num(r.expected_cost) }}</td>
              <template v-if="table.id === 'group'"><td>{{ num(r.profit) }}</td><td>{{ pct(r.margin) }}</td></template>
              <template v-else>
                <td>{{ num(r.actual) }} {{ r.currency }}</td><td v-if="table.id === 'wallet'">{{ pct(r.deviation) }}</td>
                <td>{{ num(r.declared_multiplier) }}</td><td>{{ num(r.actual_multiplier) }}</td><td>{{ pct(r.price_deviation) }}</td>
                <td v-for="(s, index) in r.segments" :key="index">
                  {{ num(s.expected, 1e6) }} / {{ num(s.actual, 1e6) }} / {{ pct(s.deviation) }} · {{ num(s.token_ratio) }}
                </td>
              </template>
            </tr></tbody>
          </table>
        </section>
      </template>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { apiClient } from '@/api/client'

type Amount = number | null
interface Row {
  dimension: string
  dimension_name: string
  dimension_key: string
  requests: number
  revenue: number
  standard: number
  expected_cost: number
  profit: number
  margin: Amount
  actual: Amount
  currency?: string
  deviation: Amount
  declared_multiplier: Amount
  actual_multiplier: Amount
  price_deviation: Amount
  status: string
  price_status?: string
  price_check?: string
  reason?: string
  unlinked?: boolean
  burn_anomaly: boolean | null
  unrecorded_suspect?: boolean
  segments?: { expected: Amount; actual: Amount; deviation: Amount; token_ratio: Amount }[]
}
interface Report { enabled: boolean; computed_at: string | null; rows: Row[] }
const { locale } = useI18n()
const tr = (zh: string, en: string) => locale.value.startsWith('en') ? en : zh
const labels = computed(() => [tr('输入', 'Input'), tr('缓存读', 'Cache read'), tr('输出', 'Output')])
const yesterday = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Asia/Shanghai' }).format(Date.now() - 86400000)
const day = ref(yesterday)
const busy = ref(false)
const failed = ref(false)
const report = ref<Report>()
const tables = computed(() => [
  { id: 'wallet', title: tr('钱包与令牌', 'Wallets and tokens') },
  { id: 'price', title: tr('账号 × 模型', 'Account × model') },
  { id: 'group', title: tr('分组', 'Groups') }
].map(t => ({ ...t, rows: report.value?.rows.filter(r => r.dimension === t.id) })))
const num = (n: Amount, scale = 1) => n == null ? '—' : String(Number((n * scale).toPrecision(7)))
const pct = (n: Amount) => n == null ? '—' : `${(n * 100).toFixed(2)}%`
function tone(r: Row) {
  if (['negative', 'mismatch'].includes(r.status)) return 'bg-red-500/10 text-red-600 dark:text-red-400'
  if (r.burn_anomaly || [r.status, r.price_status].includes('price_suspect')) return 'bg-yellow-400/15 text-yellow-700 dark:text-yellow-300'
  return r.status === 'unavailable' ? 'text-gray-500' : ''
}
async function load(action: 'read' | 'toggle' | 'run' = 'read') {
  busy.value = true
  failed.value = false
  const url = '/admin/profit-operations/reconciliation'
  try {
    if (action === 'toggle') await apiClient.put(`${url}/settings`, { enabled: !report.value?.enabled })
    report.value = undefined
    report.value = (await apiClient.request<Report>({ url, method: action === 'run' ? 'POST' : 'GET', params: { day: day.value }, timeout: 135000 })).data
  } catch {
    failed.value = true
  } finally {
    busy.value = false
  }
}
void load()
</script>

<style scoped>
th, td { padding: 0.65rem 0.85rem; border-top: 1px solid rgb(128 128 128 / 15%); }
th:first-child, td:first-child { text-align: left; }
</style>
