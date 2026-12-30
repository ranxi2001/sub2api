<template>
  <div class="grid gap-5 lg:grid-cols-[15rem_minmax(0,1fr)] xl:grid-cols-[16rem_minmax(0,1fr)]">
    <aside
      v-if="desktop" ref="sidebar"
      class="self-start rounded-2xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800"
      :class="{ 'sticky top-20': sidebarHeight <= stickyLimit }"
    >
      <div class="mb-4 flex items-center gap-2 border-b border-gray-100 pb-4 font-semibold text-gray-900 dark:border-dark-700 dark:text-white">
        <Icon name="filter" size="sm" />
        {{ t('common.filter') }}
        <button v-if="active" type="button" class="reset ml-auto" @click="reset">{{ t('common.reset') }}</button>
      </div>
      <PlazaCatalogFilters v-model="filters" :entries="entries" />
    </aside>
    <BaseDialog v-else :show="showFilters" :title="t('common.filter')" placement="right" close-on-click-outside @close="showFilters = false">
      <PlazaCatalogFilters v-model="filters" :entries="entries" />
      <template #footer>
        <button type="button" class="btn btn-secondary" @click="reset">{{ t('common.reset') }}</button>
        <button type="button" class="btn btn-primary" @click="showFilters = false">
          {{ t('modelPlaza.catalog.show', { count: filtered.length }) }}
        </button>
      </template>
    </BaseDialog>

    <div
      ref="results" class="min-w-0 self-start scroll-mt-20 space-y-4"
      :class="{ 'sticky top-20': desktop && resultsHeight <= stickyLimit }"
    >
      <div class="flex flex-wrap items-center gap-2 text-sm text-gray-600 dark:text-dark-300">
        <button v-if="!desktop" type="button" class="btn btn-secondary btn-sm" @click="showFilters = true">
          <Icon name="filter" size="sm" />
          {{ t('common.filter') }} {{ filterCount || '' }}
        </button>
        <span class="mr-auto tabular-nums" aria-live="polite">
          {{ t('modelPlaza.catalog.results', { count: filtered.length, total: entries.length }) }}
        </span>
        <select v-model="sort" data-plaza-sort class="max-w-[8rem] rounded-lg border border-gray-200 bg-white py-2 pl-2 pr-1 text-sm sm:max-w-none sm:pr-8 dark:border-dark-600 dark:bg-dark-800" :aria-label="t('modelPlaza.catalog.sort')">
          <optgroup v-for="choices in sorts" :key="choices.id" :label="t('modelPlaza.sort.groups.' + choices.id)">
            <option v-for="value in choices.values" :key="value" :value="value">{{ t(sortLabel(value)) }}</option>
          </optgroup>
        </select>
        <div class="switcher">
          <button v-for="choice in units" :key="choice" type="button" :aria-pressed="unit === choice" @click="unit = choice">
            {{ choice }}
          </button>
        </div>
        <div class="switcher">
          <button
            v-for="layout in layouts" :key="layout" type="button"
            :aria-label="t('modelPlaza.catalog.' + layout)" :title="t('modelPlaza.catalog.' + layout)"
            :aria-pressed="view === layout" @click="view = layout"
          >
            <Icon :name="layout === 'grid' ? 'grid' : 'menu'" size="sm" />
          </button>
        </div>
        <button type="button" class="btn btn-secondary btn-sm h-9" data-plaza-share-list :title="t('modelPlaza.share.list')" :aria-label="t('modelPlaza.share.list')" @click="shareList">
          <Icon name="link" size="sm" /><span class="max-sm:hidden">{{ t('modelPlaza.share.button') }}</span>
        </button>
      </div>

      <div v-if="missing" role="status" data-plaza-missing class="flex items-start gap-2 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-500/30 dark:bg-amber-500/10 dark:text-amber-100">
        <p class="min-w-0 flex-1 [overflow-wrap:anywhere]">{{ t('modelPlaza.share.missing', { model: missing }) }}</p>
        <button type="button" class="shrink-0 rounded p-0.5" :aria-label="t('common.close')" @click="missing = ''"><Icon name="x" size="sm" /></button>
      </div>
      <PlazaCatalogResults
        v-if="filtered.length" :show-scores="!!scoreSource" :entries="visible" :view="view" :unit="unit"
        :price-display="priceDisplay" :performance-enabled="performanceEnabled" @open="openDetails"
      />
      <div v-else class="rounded-2xl border border-dashed border-gray-300 py-16 text-center text-sm text-gray-500 dark:border-dark-600 dark:text-dark-300">
        <Icon name="search" size="lg" class="mx-auto mb-3" />
        <p>{{ t(entries.length ? 'modelPlaza.noSearchResult' : 'modelPlaza.catalog.empty') }}</p>
        <button v-if="active" type="button" class="reset mt-3" @click="reset">{{ t('common.reset') }}</button>
      </div>
      <p v-if="filtered.length && scoreSource && (scoreSorts.includes(sort) || visible.some(item => item.facts?.scores?.length))" class="text-xs text-gray-500 dark:text-dark-300" data-score-credit>
        {{ t('modelPlaza.facts.sourceNote', { version: scoreSource.version, date: scoreSource.updated }) }}
        <a :href="scoreSource.url" target="_blank" rel="noopener noreferrer" class="underline underline-offset-2">{{ scoreSource.name }}</a>
      </p>
      <Pagination
        v-if="filtered.length > pageSize" class="overflow-x-auto rounded-xl"
        :page="page" :page-size="pageSize" :total="filtered.length" :show-page-size-selector="false"
        @update:page="changePage"
      />
    </div>

    <BaseDialog
      :show="!!selected" :title="profile?.display_name || selected?.name || ''" placement="right" width="extra-wide"
      close-on-click-outside content-class="[overflow-wrap:anywhere]" body-class="flex min-h-0 flex-col !overflow-hidden !p-0" @close="closeDetails"
    >
      <template #header="{ titleId }">
        <div v-if="selected" class="flex min-w-0 flex-1 items-center gap-2 sm:gap-3">
          <PlazaModelIcon badge :platform="selected.platform" :vendor="selected.vendor" :icon="profile?.icon" />
          <div class="min-w-0 flex-1">
            <div class="flex items-center gap-1">
              <h3 :id="titleId" class="truncate text-lg font-semibold tracking-tight sm:text-xl" :title="profile?.display_name || selected.name">
                {{ profile?.display_name || selected.name }}
              </h3>
              <button type="button" class="detail-action" data-copy-model :aria-label="t('modelPlaza.table.copyModelId', { model: selected.name })" @click="copyToClipboard(selected.name)">
                <Icon name="copy" size="sm" />
              </button>
            </div>
            <div class="flex items-center gap-1.5 text-xs text-gray-500 dark:text-dark-300">
              <span class="truncate">{{ selected.vendor || platformLabel(selected.platform) }}</span>
              <span aria-hidden="true">·</span>
              <span class="shrink-0">{{ t('modelPlaza.catalog.offers', { count: selected.offers.length }) }}</span>
              <span v-if="profile?.status === 'preview'" class="shrink-0 text-amber-600 dark:text-amber-300">{{ t('modelPlaza.catalog.previewStatus') }}</span>
            </div>
          </div>
          <button type="button" class="detail-action" data-plaza-share :title="t('modelPlaza.share.model')" :aria-label="t('modelPlaza.share.model')" @click="shareModel">
            <Icon name="link" size="sm" /><span class="max-sm:hidden">{{ t('modelPlaza.share.button') }}</span>
          </button>
        </div>
      </template>
      <PlazaModelDetails
        v-if="selected" :key="selected.key" v-model:tab="tab" :entry="selected" :initial-group="focusGroup"
        :performance-enabled="performanceEnabled" :price-display="priceDisplay" :token-unit="unit" :score-source="scoreSource"
      />
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useElementSize, useMediaQuery, useWindowSize } from '@vueuse/core'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import Icon from '@/components/icons/Icon.vue'
import { platformLabel } from '@/utils/platformColors'
import type { PlazaPriceDisplay } from '@/utils/plazaCurrency'
import PlazaCatalogFilters from './PlazaCatalogFilters.vue'
import PlazaCatalogResults from './PlazaCatalogResults.vue'
import PlazaModelIcon from './PlazaModelIcon.vue'
import PlazaModelDetails from './PlazaModelDetails.vue'
import { useClipboard } from '@/composables/useClipboard'
import type { ModelScoreSource } from '@/api/modelPlaza'
import type { CatalogEntry } from './plazaCatalog'
import {
  bestScore, choiceFilters, countAbilities, countValues, emptyFilters, filterCatalog, offerPrice, sortCatalog, sortGroups, type CatalogSort
} from './plazaFacts'
import { buildPlazaQuery, modelLink, parsePlazaQuery, plazaShareUrl, type PlazaQuery } from './plazaQuery'

const props = defineProps<{
  entries: CatalogEntry[]
  priceDisplay?: PlazaPriceDisplay
  performanceEnabled?: boolean
  scoreSource?: ModelScoreSource
}>()
const search = defineModel<string>('search', { required: true })
/** The part of the address that belongs to this page. Local state when no parent binds it. */
const query = defineModel<PlazaQuery>('query', { default: () => ({}) })
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const units = ['1K', '1M'] as const
const layouts = ['grid', 'table'] as const
const initial = parsePlazaQuery(query.value)
const unit = ref(initial.unit)
const view = ref(initial.view)
const desktop = useMediaQuery('(min-width: 1024px)')

// Long columns scroll with the page. Keep a short column in view while
// browsing the other one, leaving 80px above and 16px below it.
const sidebar = ref<HTMLElement>()
const results = ref<HTMLElement>()
const { height: sidebarHeight } = useElementSize(sidebar, undefined, { box: 'border-box' })
const { height: resultsHeight } = useElementSize(results, undefined, { box: 'border-box' })
const { height: viewportHeight } = useWindowSize()
const stickyLimit = computed(() => viewportHeight.value - 96)

const showFilters = ref(false)
// A shared link can name a private group or a value that no longer exists.
// Dropping it shows the other models instead of an unexplained empty page.
function usableFilters(wanted: typeof initial.filters) {
  const known = { ...wanted }
  for (const key of choiceFilters) {
    if (known[key] && !countValues(props.entries, key).has(known[key])) known[key] = ''
  }
  const abilities = countAbilities(props.entries)
  known.abilities = wanted.abilities.filter(value => abilities.has(value))
  return known
}

const scoreSorts: CatalogSort[] = ['intelligence', 'coding', 'agentic', 'speed']
// Offer only the orders that this site has data for.
const sorts = computed(() => {
  const offers = props.entries.flatMap(entry => entry.offers)
  const price = (kind: 'input' | 'request') => offers.some(offer => offerPrice(offer, kind) != null)
  const score = (key: Parameters<typeof bestScore>[1]) => props.entries.some(entry => bestScore(entry.facts, key) != null)
  const available: Record<CatalogSort, boolean> = {
    default: true, name: true, groups: true,
    popular: props.entries.some(entry => entry.popularity != null),
    'input-asc': price('input'), 'input-desc': price('input'), 'output-asc': price('input'), 'output-desc': price('input'),
    'request-asc': price('request'), 'request-desc': price('request'),
    context: props.entries.some(entry => entry.facts?.context_tokens),
    intelligence: score('intelligence'), coding: score('coding'), agentic: score('agentic'), speed: score('tokens_per_second'),
    success: offers.some(offer => offer.model.stats?.success_rate != null),
    latency: offers.some(offer => offer.model.stats?.avg_ttft_ms != null)
  }
  return sortGroups
    .map(group => ({ id: group.id, values: ([...group.values] as CatalogSort[]).filter(value => available[value]) }))
    .filter(group => group.values.length)
})
const sortLabel = (value: CatalogSort) => 'modelPlaza.sort.' + (value === 'groups' ? 'groupsCount' : value)
const usableSort = (value: CatalogSort) => sorts.value.some(group => group.values.includes(value)) ? value : 'default'
const sort = ref(usableSort(initial.sort))

const opened = ref(initial.model)
const tab = ref(initial.tab)
const focusGroup = ref<number>()

function openDetails(entry: CatalogEntry, groupId?: number, showStatus = false) {
  focusGroup.value = groupId
  tab.value = showStatus && props.performanceEnabled ? 'status' : 'prices'
  opened.value = modelLink(entry)
}

function closeDetails() {
  focusGroup.value = undefined
  opened.value = ''
  tab.value = ''
}

const pageSize = 21
const page = ref(1)
const filters = ref(usableFilters(initial.filters))
const filterCount = computed(() => choiceFilters.filter(key => filters.value[key]).length + filters.value.abilities.length)
const active = computed(() => filterCount.value > 0 || !!search.value.trim())

function reset() {
  filters.value = emptyFilters()
  search.value = ''
}

const filtered = computed(() => sortCatalog(filterCatalog(props.entries, filters.value, search.value, platformLabel), sort.value))
const visible = computed(() => filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize))
const selected = computed(() => opened.value ? filtered.value.find(entry => modelLink(entry) === opened.value) ?? null : null)
const missing = ref(initial.model && !selected.value ? initial.model.slice(initial.model.indexOf('/') + 1) : '')

const profile = computed(() => {
  const offers = selected.value?.offers
  return (offers?.find(o => o.group.id === focusGroup.value) ?? offers?.[0])?.model.profile
})
const state = () => ({
  search: search.value, filters: filters.value, sort: sort.value, unit: unit.value, view: view.value,
  model: selected.value ? opened.value : '', tab: tab.value
})
// The address follows a little later. A value that this page sent itself must
// not undo what the visitor has typed since.
let sent: PlazaQuery[] = []
watch(() => buildPlazaQuery(state()), next => {
  if (sameQuery(next, sent.at(-1) ?? query.value)) return
  sent.push(next)
  query.value = next
})
// Back, forward and links inside the page change the address first.
watch(query, next => {
  const own = sent.findIndex(value => sameQuery(value, next))
  if (own >= 0) {
    sent = sent.slice(own + 1)
    return
  }
  sent = []
  if (sameQuery(next, buildPlazaQuery(state()))) return
  const wanted = parsePlazaQuery(next)
  search.value = wanted.search
  filters.value = usableFilters(wanted.filters)
  sort.value = usableSort(wanted.sort)
  unit.value = wanted.unit
  view.value = wanted.view
  if (opened.value !== wanted.model) focusGroup.value = undefined
  opened.value = wanted.model
  tab.value = wanted.tab
})
function sameQuery(a: PlazaQuery, b: PlazaQuery) {
  const keys = Object.keys(a)
  return keys.length === Object.keys(b).length && keys.every(key => a[key] === b[key])
}

// Both links open the public page. The link to a model leaves the filters out.
const shareList = () => copyToClipboard(plazaShareUrl(buildPlazaQuery({ ...state(), model: '', tab: '' }), window.location), t('modelPlaza.share.copied'))
const shareModel = () => copyToClipboard(
  plazaShareUrl(buildPlazaQuery({ ...parsePlazaQuery({}), model: opened.value, tab: tab.value }), window.location), t('modelPlaza.share.copied')
)

watch([filters, search, sort, () => props.entries], () => {
  page.value = 1
  closeStale()
})
function closeStale() {
  if (opened.value && !selected.value) closeDetails()
}
// Both columns can exceed one screen on sites with many groups.
watch(filters, () => {
  if (!desktop.value || !results.value) return
  const rect = results.value.getBoundingClientRect()
  if (rect.height > stickyLimit.value && rect.bottom <= 80) {
    results.value.scrollIntoView({ block: 'start' })
  }
}, { flush: 'post' })
watch(desktop, () => { showFilters.value = false })

function changePage(next: number) {
  page.value = next
  results.value?.scrollIntoView({ block: 'start' })
}
</script>

<style scoped>
.detail-action {
  @apply inline-flex shrink-0 items-center gap-1 rounded-lg p-2 text-xs text-gray-500 hover:bg-gray-100 hover:text-gray-900 dark:text-dark-300 dark:hover:bg-dark-700 dark:hover:text-white;
}
.switcher {
  @apply inline-flex rounded-lg border border-gray-200 bg-gray-100 p-0.5 dark:border-dark-700 dark:bg-dark-900;
}
.switcher button {
  @apply flex h-8 items-center rounded-md px-2 text-xs sm:px-2.5 font-medium transition hover:text-primary-600;
}
.switcher button[aria-pressed='true'] {
  @apply bg-white text-gray-900 shadow-sm dark:bg-dark-700 dark:text-white;
}
.reset {
  @apply text-sm font-medium text-primary-700 hover:underline dark:text-primary-300;
}
</style>
