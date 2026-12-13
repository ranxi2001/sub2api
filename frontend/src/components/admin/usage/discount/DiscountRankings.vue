<template>
  <section class="panel overflow-hidden">
    <div class="flex flex-wrap items-center justify-between gap-3 px-4 py-3 sm:px-5">
      <div class="flex flex-wrap items-center gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-800">
        <button v-for="tab in tabs" :key="tab" type="button" :aria-pressed="mode === tab" class="rounded-md px-3 py-1.5 text-xs font-medium" :class="mode === tab ? 'accent bg-white shadow-sm dark:bg-dark-700' : 'muted'" @click="mode = tab">{{ t(`usageDiscount.${tab}`) }}</button>
      </div>
      <input v-if="mode !== 'usage'" v-model.trim="query" class="input !w-56" type="search" :placeholder="searchLabel" :aria-label="searchLabel" />
    </div>
    <template v-if="mode === 'usage'">
      <p class="muted px-5 text-xs">{{ t('usageDiscount.drill') }}</p>
      <UserTokenRanking :start-date="report.start_at" :end-date="report.end_at" :filters="{}" initial-sort="actual_cost" :row-hint="t('usageDiscount.drill')" @select-user="selectUsage" />
    </template>
    <div v-else-if="mode === 'coverage'" class="overflow-x-auto">
      <table class="ledger">
        <thead><tr><th v-for="key in ['group', 'groupRate', 'floor', 'eligible', 'existing', 'published', 'improved', 'observed']" :key="key">{{ t(`usageDiscount.${key}`) }}</th></tr></thead>
        <tbody>
          <tr v-for="item in coverageItems" :key="item.group_id">
            <td>#{{ item.group_id }} {{ item.group_name }}</td><td>{{ rate(item.group_rate) }}</td><td>{{ rate(item.floor) }}</td>
            <td>{{ item.total }}</td><td>{{ item.existing }}</td><td>{{ item.published }}</td><td class="accent font-semibold">{{ item.improved }}</td><td>{{ item.observed }}</td>
          </tr>
        </tbody>
      </table>
      <Pagination v-if="coverage.length > 10" v-model:page="coveragePage" v-model:page-size="coverageSize" :total="coverage.length" />
      <p v-if="!coverage.length" class="muted p-6 text-center">{{ t('usageDiscount.noMatches') }}</p>
      <p class="muted px-5 py-3 text-xs">{{ t('usageDiscount.observedHint') }}</p>
    </div>
    <template v-else>
      <div class="overflow-x-auto">
        <table class="ledger users">
          <thead><tr><th v-for="key in ['rank', 'user', 'spend', 'discount', 'existing', 'improved', 'detail']" :key="key">{{ t(`usageDiscount.${key}`) }}</th></tr></thead>
          <tbody>
            <template v-for="row in userItems" :key="row.user_id">
              <tr :class="{ 'bg-teal-50/60 dark:bg-teal-900/15': selected === row.user_id }">
                <td><span class="inline-block min-w-7 rounded-md px-1.5 py-1 text-center text-xs font-semibold" :class="row.rank <= 3 ? 'bg-amber-100 text-amber-800 dark:bg-amber-900/50 dark:text-amber-200' : 'muted'">{{ row.rank }}</span></td>
                <td class="font-semibold">#{{ row.user_id }}</td>
                <td><div class="flex items-center gap-3"><span class="w-24">{{ money(row.spent) }}</span><div class="hidden h-1.5 w-24 rounded-full bg-gray-100 dark:bg-dark-700 lg:block"><div class="h-full rounded-full bg-teal-500" :style="{ width: `${row.spent / report.rows[0].spent * 100}%` }" /></div></div></td>
                <td>{{ row.margin_reduction_percent }}%</td>
                <td>{{ row.groups.filter(g => g.manual_rate !== null && g.manual_rate < g.group_rate).length }}</td>
                <td class="accent font-medium">{{ row.groups.filter(g => g.estimated_rate !== null).length }} / {{ row.groups.length }}</td>
                <td><button class="accent inline-flex items-center gap-1 font-medium" :aria-expanded="selected === row.user_id" @click="toggle(row.user_id)">{{ t('usageDiscount.groupRates') }}<Icon :name="selected === row.user_id ? 'chevronDown' : 'chevronRight'" size="sm" /></button></td>
              </tr>
              <tr v-if="selected === row.user_id">
                <td colspan="7" class="!whitespace-normal bg-gray-50 dark:bg-dark-900">
                  <div class="flex flex-wrap items-center justify-between gap-2 py-2">
                    <strong>{{ t('usageDiscount.userRates', { id: row.user_id }) }}</strong>
                    <div class="flex flex-wrap items-center gap-2">
                      <input v-model.trim="groupQuery" class="input !w-48" type="search" :placeholder="t('usageDiscount.searchGroup')" :aria-label="t('usageDiscount.searchGroup')" />
                      <button class="btn btn-secondary btn-sm gap-1" @click="showPrivate(row.user_id)"><Icon name="eye" size="sm" />{{ t('usageDiscount.view') }}</button>
                    </div>
                  </div>
                  <div v-if="showViewer" class="py-3"><slot /></div>
                  <div class="mb-3 flex flex-wrap gap-1.5">
                    <button v-for="filter in filters" :key="filter" type="button" :aria-pressed="groupFilter === filter" class="rounded-md border px-2.5 py-1.5 text-xs" :class="groupFilter === filter ? 'accent border-teal-500 bg-teal-50 dark:bg-teal-900/20' : 'muted'" @click="groupFilter = filter">{{ t(`usageDiscount.${filter}`) }} · {{ counts[filter] }}</button>
                  </div>
                  <div class="overflow-auto rounded-lg border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-800">
                    <table class="ledger detail">
                      <thead><tr><th v-for="key in ['group', 'yesterday', 'groupRate', 'manual', 'liveRate', 'observedRate', 'floor', 'reduction', 'estimate', 'outcome']" :key="key">{{ t(`usageDiscount.${key}`) }}</th></tr></thead>
                      <tbody><tr v-for="g in detailItems" :key="g.group_id">
                        <td :data-label="t('usageDiscount.group')">{{ g.group_name }} <span class="muted">#{{ g.group_id }}</span></td>
                        <td :data-label="t('usageDiscount.yesterday')">{{ money(g.group_spent) }}</td><td :data-label="t('usageDiscount.groupRate')">{{ rate(g.group_rate) }}</td><td :data-label="t('usageDiscount.manual')">{{ rate(g.manual_rate) }}</td>
                        <td :data-label="t('usageDiscount.liveRate')" class="accent">{{ rate(g.live_rate) }}</td>
                        <td :data-label="t('usageDiscount.observedRate')">{{ rate(g.min_rate) }}<template v-if="g.max_rate !== g.min_rate"> – {{ rate(g.max_rate) }}</template></td>
                        <td :data-label="t('usageDiscount.floor')">{{ rate(g.floor) }}</td><td :data-label="t('usageDiscount.reduction')">{{ g.margin_reduction_percent }}%</td>
                        <td :data-label="t('usageDiscount.estimate')" class="font-semibold" :class="{ accent: g.estimated_rate !== null }">{{ rate(projectedRate(g)) }}</td>
                        <td :data-label="t('usageDiscount.outcome')"><span class="rounded-md px-2 py-1 text-xs" :class="g.estimated_rate !== null ? 'accent bg-teal-50 dark:bg-teal-900/30' : 'muted bg-gray-100 dark:bg-dark-700'">{{ t(`usageDiscount.${quoteStatus(g)}`) }}</span></td>
                      </tr></tbody>
                    </table>
                    <Pagination v-if="visibleGroups.length > 10" v-model:page="detailPage" v-model:page-size="detailSize" :total="visibleGroups.length" />
                    <p v-if="!visibleGroups.length" class="muted p-5 text-center">{{ t('usageDiscount.noMatches') }}</p>
                  </div>
                  <p class="muted mt-2 text-xs">{{ t('usageDiscount.observedHint') }}</p>
                </td>
              </tr>
            </template>
          </tbody>
        </table>
      </div>
      <Pagination v-if="filtered.length > 10" v-model:page="userPage" v-model:page-size="userSize" :total="filtered.length" class="overflow-x-auto" />
      <p v-if="!filtered.length" class="muted p-6 text-center">{{ t(report.rows.length ? 'usageDiscount.noMatches' : 'usageDiscount.empty') }}</p>
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Pagination from '@/components/common/Pagination.vue'
import { useDiscountPage } from './useDiscountPage'
import UserTokenRanking from '@/components/admin/usage/UserTokenRanking.vue'
import Icon from '@/components/icons/Icon.vue'
import { formatMultiplier } from '@/utils/formatters'
import { projectedRate, quoteStatus, type Quote, type Report } from './discount'

const { t } = useI18n()
const props = defineProps<{ report: Report }>()
const emit = defineEmits<{ (event: 'viewer', id: number): void }>()
const tabs = ['board', 'coverage', 'usage'] as const
const mode = ref<typeof tabs[number]>('board')
const query = ref('')
const groupQuery = ref('')
const selected = ref(0)
const showViewer = ref(false)
const searchLabel = computed(() => t(mode.value === 'coverage' ? 'usageDiscount.searchGroup' : 'usageDiscount.searchUser'))
const money = (n: number) => '$' + n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 8 })
const rate = (n: number | null) => n === null ? '—' : formatMultiplier(n)
const matches = (g: Quote, q: string) => `#${g.group_id} ${g.group_name}`.toLowerCase().includes(q.toLowerCase())
const filtered = computed(() => props.report.rows.filter(row => query.value.startsWith('#') ? `#${row.user_id}` === query.value : String(row.user_id).includes(query.value)))
const filters = ['allGroups', 'spentGroups', 'hasGrant', 'existing', 'improved', 'maintained'] as const
type GroupFilter = typeof filters[number]
const groupFilter = ref<GroupFilter>('allGroups')
const matched = computed(() => props.report.rows.find(r => r.user_id === selected.value)?.groups.filter(g => matches(g, groupQuery.value)) ?? [])
const filterGroup = (g: Quote, filter: GroupFilter) => {
  switch (filter) {
    case 'hasGrant': return g.live_rate != null
    case 'spentGroups': return g.group_spent > 0
    case 'existing': return g.manual_rate !== null && g.manual_rate < g.group_rate
    case 'improved': return g.estimated_rate !== null
    case 'maintained': return g.estimated_rate === null
    default: return true
  }
}
const counts = computed(() => Object.fromEntries(filters.map(key => [key, matched.value.filter(g => filterGroup(g, key)).length])))
const visibleGroups = computed(() => matched.value.filter(g => filterGroup(g, groupFilter.value)))
const { page: detailPage, size: detailSize, items: detailItems } = useDiscountPage(visibleGroups)
const { page: userPage, size: userSize, items: userItems } = useDiscountPage(filtered)
const coverage = computed(() => {
  const groups = new Map<number, Quote & { total: number; existing: number; published: number; improved: number; observed: number }>()
  for (const row of props.report.rows) {
    for (const g of row.groups) {
      const summary = groups.get(g.group_id) ?? { ...g, total: 0, existing: 0, published: 0, improved: 0, observed: 0 }
      summary.total++
      if (g.live_rate != null) summary.published++
      if (g.manual_rate !== null && g.manual_rate < g.group_rate) summary.existing++
      if (g.estimated_rate !== null) summary.improved++
      if (g.min_rate !== null && g.min_rate < g.group_rate) summary.observed++
      groups.set(g.group_id, summary)
    }
  }
  return [...groups.values()].filter(g => matches(g, query.value)).sort((a, b) => b.improved - a.improved || b.observed - a.observed)
})
const { page: coveragePage, size: coverageSize, items: coverageItems } = useDiscountPage(coverage)
watch(mode, () => { query.value = '' }, { flush: 'sync' })
function toggle(id: number) {
  selected.value = selected.value === id ? 0 : id
  groupQuery.value = ''
  groupFilter.value = 'allGroups'
  showViewer.value = false
}
function selectUsage(id: number) {
  mode.value = 'board'
  query.value = `#${id}`
  selected.value = 0
  toggle(id)
}
function showPrivate(id: number) {
  showViewer.value = !showViewer.value
  if (showViewer.value) emit('viewer', id)
}
</script>
<style scoped>
.ledger { width: 100%; text-align: left; font-size: 13px; }
.ledger th, .ledger td { padding: 12px 18px; border-top: 1px solid var(--line); white-space: nowrap; }
.ledger th { font-weight: 500; font-size: 12px; color: var(--muted); background: var(--c-table-head, rgb(128 140 135 / 6%)); }
.detail th, .detail td { padding: 10px 12px; font-size: 12px; }
.detail td:first-child { max-width: 17rem; overflow-wrap: anywhere; white-space: normal; }
@media (max-width: 1023px) {
  .users, .users > tbody, .users > tbody > tr, .users > tbody > tr > td[colspan], .detail, .detail tbody { display: block; }
  .users > thead, .detail thead { display: none; }
  .users > tbody > tr:not(:has(td[colspan])) { display: grid; grid-template-columns: auto 1fr auto auto; align-items: center; border-top: 1px solid var(--line); }
  .users > tbody > tr > td { padding: 10px 6px; border: 0; font-size: 12px; }
  .users > tbody > tr > td:nth-child(n+4):not(:last-child) { display: none; }
  .users > tbody > tr > td[colspan] { padding: 12px; }
  .detail tbody tr { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); padding: 10px; border-top: 1px solid var(--line); }
  .detail td { padding: 6px 3px; border: 0; white-space: normal; overflow-wrap: anywhere; }
  .detail td:first-child { grid-column: 1 / 3; font-weight: 600; max-width: none; }
  .detail td:last-child { grid-column: 1 / -1; }
  .detail td:not(:first-child,:last-child)::before { display: block; content: attr(data-label); font-size: 11px; color: var(--muted); margin-bottom: 3px; }
}
</style>
