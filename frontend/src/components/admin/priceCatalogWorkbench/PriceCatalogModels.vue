<template>
  <section :aria-label="p('catalog')" class="card overflow-hidden">
    <div class="space-y-3 border-b border-gray-100 px-4 py-4 dark:border-dark-700">
      <div class="flex flex-wrap items-center gap-2">
        <label class="relative min-w-[12rem] flex-1 sm:max-w-md">
          <Icon name="search" size="sm" class="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-gray-400" />
          <input v-model="search" type="search" class="input w-full !pl-9" :placeholder="p('search')" :aria-label="p('search')" />
        </label>
        <select v-model="mode" class="input !w-auto" :aria-label="p('tariffMode')" data-testid="catalog-mode-filter">
          <option value="">{{ w('allModes') }}</option>
          <option v-for="key in priceModes" :key="key" :value="key">{{ p(modeLabels[key]) }}</option>
        </select>
        <select v-model="source" class="input !w-auto" :aria-label="p('source')">
          <option value="">{{ p('all') }}</option>
          <option v-for="key in catalogSources" :key="key" :value="key">{{ p(key) }}</option>
        </select>
        <select v-model="currency" class="input !w-auto" :aria-label="w('originalCurrency')" data-testid="catalog-currency-filter">
          <option value="">{{ w('allCurrencies') }}</option>
          <option value="CNY">CNY</option>
          <option value="USD">USD</option>
        </select>
        <button v-if="hasFilters" type="button" class="table-link" @click="clearFilters">{{ w('clearFilters') }}</button>
      </div>
      <div class="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-gray-600 dark:text-dark-300">
        <p role="status" class="tabular-nums">{{ w('modelCount', { shown: filtered.length, total: rows.length }) }}</p>
        <label v-if="missingCount || missingOnly" class="flex cursor-pointer items-center gap-1.5">
          <input v-model="missingOnly" type="checkbox" data-testid="missing-facts" />
          {{ p('missingFacts') }} <span class="tabular-nums">({{ missingCount }})</span>
          <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.modelPlazaDetails" :user-id="userId" />
        </label>
        <label v-if="previewSettlement" class="ml-auto flex items-center gap-2">
          {{ w('priceDisplay') }}
          <select v-model="display" class="input !w-auto !py-1.5 text-xs" data-testid="catalog-price-display">
            <option value="both">{{ w('displayBoth') }}</option>
            <option value="original">{{ w('displayOriginal') }}</option>
            <option value="settlement">{{ w('displaySettlement', { currency: previewSettlement.currency }) }}</option>
          </select>
        </label>
      </div>
    </div>

    <div v-if="selectedRows.length" class="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-primary-100 bg-primary-50 px-4 py-2 text-sm dark:border-primary-500/20 dark:bg-primary-500/10">
      <strong class="text-primary-900 dark:text-primary-200">{{ w('selected', { n: selectedRows.length }) }}</strong>
      <button type="button" class="btn btn-secondary !py-1.5" :disabled="busy" @click="openBatch('copy', selectedRows)">{{ w('copySelected') }}</button>
      <button v-if="resetTargets.length" type="button" class="btn btn-secondary !py-1.5" :disabled="busy" @click="openBatch('reset', resetTargets)">{{ w('resetSelected') }} · {{ resetTargets.length }}</button>
      <button type="button" class="table-link ml-auto" :disabled="busy" @click="selected.clear()">{{ w('clearSelection') }}</button>
    </div>
    <div v-if="result" class="flex flex-wrap items-center gap-x-4 gap-y-1 border-b px-4 py-3 text-sm" :class="result.remaining.length ? 'border-amber-200 bg-amber-50 text-amber-950 dark:border-amber-500/25 dark:bg-amber-500/10 dark:text-amber-100' : 'border-emerald-100 bg-emerald-50 text-emerald-900 dark:border-emerald-500/25 dark:bg-emerald-500/10 dark:text-emerald-100'" role="status">
      <p>{{ w(result.remaining.length ? 'batchPartial' : 'batchDone', { done: result.completed.length, left: result.remaining.length }) }}</p>
      <span v-if="result.error" class="text-xs">{{ failure(result.error) }}</span>
      <button v-if="retryTargets.length" class="table-link" type="button" :disabled="busy" @click="retryBatch">{{ w('retryRemaining') }}</button>
      <button class="ml-auto rounded p-1 hover:bg-black/5 focus-visible:ring-2 focus-visible:ring-primary-400 dark:hover:bg-white/10" type="button" :aria-label="w('dismissResult')" @click="dismissResult"><Icon name="x" size="sm" /></button>
    </div>

    <div class="overflow-x-auto">
      <table class="w-full text-sm md:min-w-[59rem]">
        <thead class="bg-gray-50/80 text-xs text-gray-600 dark:bg-dark-900/45 dark:text-dark-300">
          <tr>
            <th scope="col" class="!pl-3 !pr-1 md:!px-4">
              <input type="checkbox" :checked="pageSelection === 'all'" :indeterminate="pageSelection === 'some'"
                :aria-label="w('selectPage')" :disabled="busy || !selectablePage.length" data-testid="catalog-select-page" @change="togglePage" />
            </th>
            <th scope="col" :aria-sort="ascending ? 'ascending' : 'descending'">
              <button type="button" class="inline-flex items-center gap-1 hover:text-primary-700 dark:hover:text-primary-300" @click="ascending = !ascending">
                {{ p('model') }}
                <Icon name="chevronDown" size="xs" :class="{ 'rotate-180': ascending }" />
              </button>
              <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.catalogProfiles" :user-id="userId" class="ml-1 align-middle" />
            </th>
            <th scope="col" class="hidden md:table-cell">
              {{ p('tariffMode') }}
              <NewFeatureBadge :notice-id="NEW_FEATURE_NOTICES.priceRules" :user-id="userId" class="ml-1 align-middle" />
            </th>
            <th scope="col" class="hidden md:table-cell">{{ p('source') }}</th>
            <th v-for="key in rates" :key="key" scope="col" class="numeric hidden md:table-cell">
              {{ p(key) }} <span class="block whitespace-nowrap text-[11px] font-normal">{{ p('tokenUnit') }}</span>
            </th>
            <th scope="col" class="!text-right">{{ w('actions') }}</th>
          </tr>
        </thead>
        <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
          <tr v-for="entry in visible" :key="entry.row.model" :data-model="entry.row.model"
            class="hover:bg-gray-50/80 dark:hover:bg-dark-700/30" :class="{ 'bg-primary-50/60 dark:bg-primary-500/5': selected.has(entry.row.model) }">
            <td class="!pl-3 !pr-1 md:!px-4">
              <input type="checkbox" :checked="selected.has(entry.row.model)" :disabled="busy || entry.row.image_only"
                :aria-label="w('selectModel', { model: entry.row.model })" @change="toggleModel(entry.row.model)" />
            </td>
            <td>
              <div class="flex max-w-xs items-start gap-2 md:min-w-40 md:items-center md:gap-2.5">
                <PlazaModelIcon badge class="!h-8 !w-8 !rounded-lg" :platform="entry.row.litellm_provider"
                  :vendor="entry.row.profile?.provider || entry.row.facts?.vendor" :icon="entry.row.profile?.icon" />
                <div class="min-w-0">
                  <strong class="block truncate font-mono text-xs font-semibold text-gray-900 dark:text-white" :title="entry.row.model">{{ entry.row.model }}</strong>
                  <div class="mt-0.5 flex flex-wrap gap-x-1.5 text-xs text-gray-500 dark:text-dark-300">
                    <span v-if="entry.row.profile?.display_name">{{ entry.row.profile.display_name }}</span>
                    <span>{{ entry.row.profile?.provider || entry.row.facts?.vendor || entry.row.litellm_provider }}</span>
                    <span v-if="entry.row.profile?.status" class="font-medium">{{ p(profileLabels[entry.row.profile.status]) }}</span>
                  </div>
                  <div class="mt-1.5 space-y-1 md:hidden">
                    <div class="flex flex-wrap gap-1">
                      <span class="pill" :class="modeTone(entry.mode)">{{ p(modeLabels[entry.mode]) }}</span>
                      <span class="pill bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-dark-200">{{ p(entry.row.source) }}</span>
                    </div>
                    <div v-if="entry.mode === 'per_request'" class="text-xs tabular-nums">
                      <CatalogPriceAmount :amount="entry.row.tariff?.per_request" :currency="entry.currency" :settlement="previewSettlement" :display="display" />
                      <span class="text-gray-500 dark:text-dark-300"> / {{ entry.row.tariff?.unit ? t('customUpstream.units.' + entry.row.tariff.unit) : p('requestUnit') }}</span>
                    </div>
                    <div v-else-if="entry.mode === 'token' || entry.mode === 'rules'" class="flex flex-wrap gap-x-3 gap-y-1 text-xs tabular-nums">
                      <div v-for="key in primaryRates" :key="key">
                        <span class="block text-[10px] text-gray-500 dark:text-dark-300">{{ p(key) }} · {{ p('tokenUnit') }}</span>
                        <CatalogPriceAmount :amount="perMillion(entry.row, key)" :currency="entry.currency" :settlement="previewSettlement" :display="display" />
                      </div>
                    </div>
                    <p v-else-if="entry.mode === 'expression'" class="text-xs text-gray-500 dark:text-dark-300">{{ w('dynamicPricing') }}</p>
                  </div>
                </div>
              </div>
            </td>
            <td class="hidden md:table-cell">
              <span class="pill" :class="modeTone(entry.mode)">{{ p(modeLabels[entry.mode]) }}</span>
              <span class="mt-0.5 block text-[11px] text-gray-500 dark:text-dark-300">{{ w('originalChip') }} {{ entry.currency }}</span>
            </td>
            <td class="hidden md:table-cell"><span class="pill" :class="entry.row.source === 'manual' ? 'bg-amber-50 text-amber-800 dark:bg-amber-500/10 dark:text-amber-200' : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-dark-200'">{{ p(entry.row.source) }}</span></td>
            <td v-if="entry.mode === 'per_request'" :colspan="rates.length" class="numeric hidden md:table-cell">
              <CatalogPriceAmount :amount="entry.row.tariff?.per_request" :currency="entry.currency" :settlement="previewSettlement" :display="display" />
              <span class="mt-0.5 block text-xs text-gray-500 dark:text-dark-300">/ {{ entry.row.tariff?.unit ? t('customUpstream.units.' + entry.row.tariff.unit) : p('requestUnit') }}</span>
            </td>
            <td v-else-if="entry.mode === 'expression' || entry.mode === 'image'" :colspan="rates.length" class="numeric hidden md:table-cell">
              <template v-if="entry.mode === 'expression'">
                <strong class="block text-xs font-medium text-gray-800 dark:text-dark-100">{{ w('dynamicPricing') }}</strong>
                <span v-if="entry.row.tariff?.timezone" class="text-xs text-gray-500 dark:text-dark-300">{{ entry.row.tariff.timezone }}</span>
              </template>
              <span v-else class="text-xs text-gray-500 dark:text-dark-300">{{ w('imageOnly') }}</span>
            </td>
            <template v-else>
              <td v-for="(key, index) in rates" :key="key" class="numeric hidden md:table-cell">
                <CatalogPriceAmount :amount="perMillion(entry.row, key)" :currency="entry.currency" :settlement="previewSettlement" :display="display" />
                <span v-if="entry.mode === 'rules' && index === 0 && ruleNames(entry.row)" data-testid="rules-summary"
                  class="block max-w-28 truncate text-[11px] text-gray-500 dark:text-dark-300" :title="ruleNames(entry.row)">
                  {{ p('rulesMode') }} · {{ ruleNames(entry.row) }}
                </span>
              </td>
            </template>
            <td>
              <div class="flex flex-wrap items-center justify-end gap-1.5 whitespace-nowrap md:flex-nowrap md:gap-2">
                <button type="button" class="table-link" :disabled="busy" aria-haspopup="dialog" @click="emit('edit', entry.row)">{{ p('edit') }}</button>
                <button type="button" :class="entry.mode === 'expression' ? 'table-link' : 'row-icon'" :disabled="busy || entry.mode === 'image'" :title="w('estimate')" :aria-label="w('estimateModel', { model: entry.row.model })" aria-haspopup="dialog" @click="emit('edit', entry.row, 'quoteTitle')">
                  <span v-if="entry.mode === 'expression'">{{ w('estimate') }}</span><Icon v-else name="calculator" size="sm" />
                </button>
                <button v-if="entry.row.source === 'manual'" type="button" class="row-icon" :disabled="busy" :title="p('reset')" :aria-label="w('resetModel', { model: entry.row.model })" aria-haspopup="dialog" @click="openBatch('reset', [entry.row])"><Icon name="refresh" size="sm" /></button>
              </div>
            </td>
          </tr>
          <tr v-if="!filtered.length"><td colspan="9" class="!py-10 text-center text-gray-500 dark:text-dark-300">{{ p('noRows') }}</td></tr>
        </tbody>
      </table>
    </div>

    <footer class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-100 px-4 py-2.5 text-xs text-gray-600 dark:border-dark-700 dark:text-dark-300">
      <label class="flex items-center gap-2">
        {{ w('perPage') }}
        <select v-model.number="pageSize" class="input !w-auto !py-1.5">
          <option v-for="size in [20, 40, 80]" :key="size" :value="size">{{ size }}</option>
        </select>
      </label>
      <div class="flex items-center gap-2">
        <button class="btn btn-secondary !px-2.5 !py-1.5" :disabled="page <= 1" @click="page--">{{ p('prev') }}</button>
        <span class="tabular-nums">{{ t('priceCatalog.page', { page, total: pageCount }) }}</span>
        <button class="btn btn-secondary !px-2.5 !py-1.5" :disabled="page >= pageCount" @click="page++">{{ p('next') }}</button>
      </div>
    </footer>
  </section>
  <CatalogBatchDialog :draft="draft" :rows="rows" :busy="busy" @close="draft = null" @run="runBatch" />
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PriceRow } from '@/api/admin/priceCatalog'
import type { SettlementSettings } from '@/api/admin/settlementSettings'
import NewFeatureBadge from '@/components/common/NewFeatureBadge.vue'
import Icon from '@/components/icons/Icon.vue'
import PlazaModelIcon from '@/components/modelPlaza/PlazaModelIcon.vue'
import { NEW_FEATURE_NOTICES } from '@/constants/newFeatureNotices'
import { priceErrorText } from '@/components/admin/priceRules/priceErrors'
import CatalogBatchDialog from './CatalogBatchDialog.vue'
import CatalogPriceAmount from './CatalogPriceAmount.vue'
import { buildCatalogIndex, catalogSources, modeLabels, perMillion, priceModes, rates, type BatchPriceAction, type PriceMode, type runPriceBatch } from './catalogWorkspace'

type BatchResult = Awaited<ReturnType<typeof runPriceBatch>>
type BatchDraft = { action: BatchPriceAction['action']; targets: PriceRow[]; revision: number; source?: string }
const props = defineProps<{
  rows: PriceRow[]
  revision: number
  settlement?: SettlementSettings
  userId?: number | null
  busy: boolean
  applyBatch: (batch: BatchPriceAction) => Promise<BatchResult>
}>()
const emit = defineEmits<{ edit: [row: PriceRow, section?: 'quoteTitle'] }>()
const { t, locale } = useI18n()
const p = (key: string) => t('priceCatalog.' + key)
const w = (key: string, values: Record<string, string | number> = {}) => t('priceCatalog.workbench.' + key, values)
const search = ref('')
const mode = ref('')
const source = ref('')
const currency = ref('')
const missingOnly = ref(false)
const ascending = ref(true)
const display = ref<'both' | 'original' | 'settlement'>('both')
const primaryRates = ['input', 'output'] as const
const previewSettlement = computed(() => props.settlement?.currency === 'CNY' ? props.settlement : undefined)
const page = ref(1)
const pageSize = ref(20)
const selected = ref(new Set<string>())
const draft = ref<BatchDraft | null>(null)
const result = ref<BatchResult | null>(null)
const retry = ref<BatchDraft | null>(null)
const index = computed(() => buildCatalogIndex(props.rows))
const rowsByName = computed(() => new Map(props.rows.map(row => [row.model, row])))
const missingCount = computed(() => index.value.filter(entry => entry.missing).length)
const profileLabels = { active: 'profileActive', preview: 'profilePreview', hidden: 'profileHidden' }
const hasFilters = computed(() => !!(search.value || mode.value || source.value || currency.value || missingOnly.value))
const collator = computed(() => new Intl.Collator(locale.value, { numeric: true }))
const filtered = computed(() => {
  const words = search.value.trim().toLowerCase().split(/\s+/)
  return index.value.filter(entry =>
    (!mode.value || entry.mode === mode.value) &&
    (!source.value || entry.row.source === source.value) &&
    (!currency.value || entry.currency === currency.value) &&
    (!missingOnly.value || entry.missing) &&
    words.every(word => entry.search.includes(word)),
  ).sort((a, b) => collator.value.compare(a.row.model, b.row.model) * (ascending.value ? 1 : -1))
})
const pageCount = computed(() => Math.max(1, Math.ceil(filtered.value.length / pageSize.value)))
const visible = computed(() => filtered.value.slice((page.value - 1) * pageSize.value, page.value * pageSize.value))
const selectablePage = computed(() => visible.value.filter(entry => !entry.row.image_only))
const pageSelection = computed(() => {
  const count = selectablePage.value.filter(entry => selected.value.has(entry.row.model)).length
  return count === 0 ? 'none' : count === selectablePage.value.length ? 'all' : 'some'
})
const selectedRows = computed(() => props.rows.filter(row => !row.image_only && selected.value.has(row.model)))
const resetTargets = computed(() => selectedRows.value.filter(row => row.source === 'manual'))
const retryTargets = computed(() => {
  const current = retry.value
  if (!current || current.action === 'copy' && (!current.source || !rowsByName.value.has(current.source))) return []
  return current.targets.flatMap(({ model }) => {
    const row = rowsByName.value.get(model)
    return row && (current.action === 'reset' ? row.source === 'manual' : !row.image_only) ? [row] : []
  })
})

watch([search, mode, source, currency, missingOnly, pageSize, ascending], () => { page.value = 1 })
watch(pageCount, count => { page.value = Math.min(page.value, count) })
watch(rowsByName, rows => {
  for (const name of selected.value) if (!rows.has(name) || rows.get(name)?.image_only) selected.value.delete(name)
})

function clearFilters() {
  search.value = mode.value = source.value = currency.value = ''
  missingOnly.value = false
}

function toggleModel(name: string) {
  if (!selected.value.delete(name)) selected.value.add(name)
}

function togglePage() {
  const remove = pageSelection.value === 'all'
  for (const { row } of selectablePage.value) {
    if (remove) selected.value.delete(row.model)
    else selected.value.add(row.model)
  }
}

function modeTone(value: PriceMode) {
  return value === 'rules' || value === 'expression'
    ? 'bg-primary-50 text-primary-800 dark:bg-primary-500/10 dark:text-primary-200'
    : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-dark-200'
}

function ruleNames(row: PriceRow) {
  const { tiers = [], adjustments = [], min_charge } = row.tariff?.rules ?? {}
  return [...tiers, ...adjustments].map(rule => rule.name).concat(min_charge == null ? [] : p('rules.minCharge')).join(' · ')
}

const failure = (error: unknown) => priceErrorText(error, t)

function openBatch(action: BatchPriceAction['action'], targets: PriceRow[], sourceModel?: string) {
  draft.value = { action, targets, revision: props.revision, source: sourceModel }
}

function retryBatch() {
  if (retry.value) openBatch(retry.value.action, retryTargets.value, retry.value.source)
}

function dismissResult() {
  result.value = retry.value = null
}

async function runBatch(batch: BatchPriceAction) {
  const outcome = await props.applyBatch(batch)
  for (const model of outcome.completed) selected.value.delete(model)
  retry.value = outcome.remaining.length
    ? { action: batch.action, revision: props.revision, targets: batch.targets.slice(outcome.completed.length), source: batch.action === 'copy' ? batch.source.model : undefined }
    : null
  result.value = outcome
  draft.value = null
}
</script>

<style scoped>
th, td { @apply px-2.5 py-2.5; }
th { @apply font-medium text-left; }
.numeric { @apply text-right tabular-nums; }
.pill { @apply inline-block whitespace-nowrap rounded-md px-1.5 py-0.5 text-[11px] font-medium; }
.table-link { @apply whitespace-nowrap text-sm font-medium text-primary-700 hover:underline disabled:opacity-50 dark:text-primary-300; }
.row-icon { @apply rounded-md p-1 text-gray-500 hover:bg-gray-100 hover:text-primary-700 focus-visible:ring-2 focus-visible:ring-primary-400 disabled:opacity-40 dark:text-dark-300 dark:hover:bg-dark-700 dark:hover:text-primary-300; }
</style>
