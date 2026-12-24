<template>
  <section class="card min-w-0 space-y-4 p-4" data-testid="user-recharge-table">
    <header class="flex flex-wrap items-center justify-between gap-3">
      <div class="flex items-center gap-2">
        <h2 class="text-lg font-semibold">{{ t('userRecharges.title') }}</h2>
        <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.userRechargeRecords" :user-id="auth.user?.id" />
      </div>
      <div class="flex flex-wrap items-center gap-3 text-sm">
        <label class="flex items-center gap-2"><input v-model="automatic" type="checkbox" data-testid="user-recharge-auto" />{{ t('userRecharges.autoRefresh') }}</label>
        <button type="button" class="btn btn-secondary" :disabled="loading" @click="refresh">{{ t('userRecharges.refresh') }}</button>
      </div>
    </header>
    <p class="text-sm text-gray-500">{{ t('userRecharges.description') }}</p>
    <form class="flex flex-wrap items-end gap-3" @submit.prevent="apply">
      <label class="text-sm">{{ t('userRecharges.account') }}
        <input v-model="searchDraft" class="input mt-1 block" :placeholder="t('userRecharges.search')" maxlength="200" data-testid="user-recharge-search" />
      </label>
      <label class="text-sm">{{ t('userRecharges.source') }}
        <select v-model="sourceDraft" class="input mt-1 block" data-testid="user-recharge-source" @change="apply">
          <option value="">{{ t('userRecharges.allSources') }}</option>
          <option v-for="source in USER_RECHARGE_SOURCES" :key="source" :value="source">{{ t('userRecharges.sources.' + source) }}</option>
        </select>
      </label>
      <label class="text-sm">{{ t('userRecharges.method') }}
        <select v-model="methodDraft" class="input mt-1 block" data-testid="user-recharge-method" @change="apply">
          <option value="">{{ t('userRecharges.allMethods') }}</option>
          <option v-for="method in USER_RECHARGE_METHODS" :key="method" :value="method">{{ t('userRecharges.methods.' + method) }}</option>
        </select>
      </label>
      <label class="text-sm">{{ t('userRecharges.period') }}
        <select v-model.number="daysDraft" class="input mt-1 block" @change="apply">
          <option :value="0">{{ t('userRecharges.allTime') }}</option>
          <option :value="30">{{ t('userRecharges.last30') }}</option>
          <option :value="7">{{ t('userRecharges.last7') }}</option>
        </select>
      </label>
      <button class="btn btn-primary">{{ t('userRecharges.query') }}</button>
    </form>
    <div class="flex flex-wrap gap-4 text-xs text-gray-500">
      <span v-if="result">{{ t('userRecharges.updated', { time: date(result.queried_at) }) }}</span>
      <span v-if="page > 1">{{ t('userRecharges.historyPage') }}</span>
      <span v-if="loading" role="status">{{ t('userRecharges.loading') }}</span>
    </div>
    <p v-if="failed" role="alert" class="rounded-lg bg-amber-50 p-3 text-sm text-amber-800 dark:bg-amber-950">{{ t('userRecharges.failed') }}</p>
    <p v-if="result?.unlinked_legacy_card_orders" class="text-sm text-amber-700">{{ t('userRecharges.legacyCards', { count: result.unlinked_legacy_card_orders }) }}</p>
    <template v-if="result">
      <div class="overflow-x-auto">
        <table class="w-full min-w-[960px] text-left text-sm">
          <thead class="border-b text-gray-500 dark:border-dark-700"><tr>
            <th class="p-3">{{ t('userRecharges.account') }}</th>
            <th class="p-3">{{ t('userRecharges.source') }}</th>
            <th class="p-3">{{ t('userRecharges.amount') }}</th>
            <th class="p-3">{{ t('userRecharges.currency') }}</th>
            <th class="p-3">{{ t('userRecharges.method') }}</th>
            <th class="p-3">{{ t('userRecharges.time') }}</th>
            <th class="p-3">{{ t('userRecharges.status') }}</th>
          </tr></thead>
          <tbody><tr v-for="row in result.items" :key="row.id" class="border-b align-top dark:border-dark-700">
            <td class="p-3"><p>{{ row.user_account || t('userRecharges.deletedUser', { id: row.user_id }) }}</p><p class="mt-1 text-xs text-gray-500">{{ row.user_name }} · #{{ row.user_id }}</p></td>
            <td class="p-3">{{ t('userRecharges.sources.' + row.source) }}<p class="mt-1 text-xs text-gray-500">{{ t('userRecharges.kinds.' + row.kind) }}</p></td>
            <td class="p-3 tabular-nums"><p class="font-medium">{{ amount(row.amount) }}</p><p class="mt-1 text-xs text-gray-500">{{ t('userRecharges.bases.' + row.amount_basis) }}</p></td>
            <td class="p-3">{{ currency(row.currency) }}</td>
            <td class="p-3">{{ t('userRecharges.methods.' + row.method) }}<p v-if="row.method_detail && row.method_detail !== row.method" class="mt-1 text-xs text-gray-500">{{ methodDetail(row.method_detail) }}</p></td>
            <td class="whitespace-nowrap p-3">{{ date(row.recharged_at) }}</td>
            <td class="p-3">{{ status(row.status) }}<p v-if="row.refund_amount" class="mt-1 text-xs text-gray-500">{{ t('userRecharges.refund', { amount: row.refund_amount, currency: currency(row.refund_currency) }) }}</p></td>
          </tr></tbody>
        </table>
      </div>
      <p v-if="!result.items.length" class="py-4 text-center text-sm text-gray-500">{{ t('userRecharges.empty') }}</p>
      <div class="flex items-center justify-end gap-3 text-sm">
        <span>{{ t('userRecharges.pagination', { page, total: result.total }) }}</span>
        <button class="btn btn-secondary" :disabled="loading || page <= 1" @click="move(-1)">{{ t('profitOps.previous') }}</button>
        <button class="btn btn-secondary" :disabled="loading || page * 20 >= result.total" @click="move(1)">{{ t('profitOps.next') }}</button>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { USER_RECHARGE_METHODS, USER_RECHARGE_SOURCES, listUserRecharges, type UserRechargePage } from '@/api/admin/userRecharges'

const props = withDefaults(defineProps<{ active?: boolean }>(), { active: true })
const { t, locale } = useI18n(), auth = useAuthStore()
const automatic = ref(true), loading = ref(false), failed = ref(false), page = ref(1)
const searchDraft = ref(''), sourceDraft = ref(''), methodDraft = ref(''), daysDraft = ref(0)
const applied = ref({ search: '', source: '', method: '', days: 0 })
const result = shallowRef<UserRechargePage | null>(null)
let controller: AbortController | undefined, version = 0, alive = true, mounted = false
let timer: ReturnType<typeof setTimeout> | undefined, until = '', from = ''
function amount(value: string | null) {
 if (value === null) return t('userRecharges.unknown')
 const [integer, fraction = ''] = value.split('.')
 return integer + '.' + fraction.replace(/0+$/, '').padEnd(2, '0')
}
const date = (value: string) => new Date(value).toLocaleString(locale.value, { timeZoneName: 'short' })
const currency = (value: string | null) => value === 'CNY' ? t('userRecharges.cny') : value || t('userRecharges.unknown')
const status = (value: string) => ['PAID', 'RECHARGING', 'COMPLETED', 'FAILED', 'REFUND_REQUESTED', 'REFUNDING', 'REFUND_PENDING', 'PARTIALLY_REFUNDED', 'REFUNDED', 'REFUND_FAILED'].includes(value) ? t('userRecharges.states.' + value) : t('userRecharges.unknown')
const methodDetail = (value: string) => ['alipay', 'wxpay'].includes(value) ? t('userRecharges.methods.' + value) : value
function cancel() { version++; controller?.abort(); clearTimeout(timer); timer = undefined; loading.value = false }
function schedule() {
  clearTimeout(timer)
  if (alive && !loading.value && props.active && automatic.value && page.value === 1 && document.visibilityState === 'visible') {
    timer = setTimeout(() => { void load() }, 5000)
  }
}
async function load() {
  if (!alive || !props.active || document.visibilityState !== 'visible') return
  cancel()
  const current = version
  controller = new AbortController()
  loading.value = true
  if (page.value === 1 || !until) {
    until = new Date().toISOString()
    from = applied.value.days ? new Date(Date.now() - applied.value.days * 86400000).toISOString() : '1970-01-01T00:00:00Z'
  }
  try {
    const next = await listUserRecharges({ from, until, search: applied.value.search, source: applied.value.source, method: applied.value.method, page: page.value, page_size: 20 }, controller.signal)
    if (alive && current === version) { result.value = next; failed.value = false }
  } catch { if (alive && current === version) failed.value = true }
  finally { if (alive && current === version) { loading.value = false; schedule() } }
}
function apply() {
  applied.value = { search: searchDraft.value.trim(), source: sourceDraft.value, method: methodDraft.value, days: daysDraft.value }
  page.value = 1; result.value = null; void load()
}
function move(delta: number) { page.value += delta; void load() }
function refresh() { return load() }
function visibility() {
  if (document.visibilityState === 'visible' && props.active) { if (automatic.value && page.value === 1) void load(); else schedule() }
  else cancel()
}
watch(() => props.active, active => { if (!mounted) return; if (active) void load(); else cancel() })
watch(automatic, schedule)
onMounted(() => { mounted = true; document.addEventListener('visibilitychange', visibility); window.addEventListener('focus', visibility); void load() })
onBeforeUnmount(() => { alive = false; cancel(); document.removeEventListener('visibilitychange', visibility); window.removeEventListener('focus', visibility) })
defineExpose({ refresh })
</script>
