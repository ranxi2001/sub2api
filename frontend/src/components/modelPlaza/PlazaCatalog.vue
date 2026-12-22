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
        <select v-model="sort" class="max-w-[7rem] rounded-lg border border-gray-200 bg-white py-2 pl-2 pr-1 text-sm sm:max-w-none sm:pr-8 dark:border-dark-600 dark:bg-dark-800" :aria-label="t('modelPlaza.catalog.sort')">
          <option value="default">{{ t('modelPlaza.catalog.default') }}</option>
          <option value="name">{{ t('modelPlaza.catalog.byName') }}</option>
          <option value="groups">{{ t('modelPlaza.catalog.byGroups') }}</option>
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
      </div>

      <PlazaCatalogResults
        v-if="filtered.length" :entries="visible" :view="view" :unit="unit"
        :price-display="priceDisplay" :performance-enabled="performanceEnabled" @open="openDetails"
      />
      <div v-else class="rounded-2xl border border-dashed border-gray-300 py-16 text-center text-sm text-gray-500 dark:border-dark-600 dark:text-dark-300">
        <Icon name="search" size="lg" class="mx-auto mb-3" />
        <p>{{ t(entries.length ? 'modelPlaza.noSearchResult' : 'modelPlaza.catalog.empty') }}</p>
        <button v-if="active" type="button" class="reset mt-3" @click="reset">{{ t('common.reset') }}</button>
      </div>
      <Pagination
        v-if="filtered.length > pageSize" class="overflow-x-auto rounded-xl"
        :page="page" :page-size="pageSize" :total="filtered.length" :show-page-size-selector="false"
        @update:page="changePage"
      />
    </div>

    <BaseDialog
      :show="!!selected" :title="selected?.offers[0]?.model.profile?.display_name || selected?.name || ''" placement="right" width="extra-wide"
      close-on-click-outside content-class="[overflow-wrap:anywhere]" body-class="flex min-h-0 flex-col !overflow-hidden !p-0" @close="selected = null"
    >
      <PlazaModelDetails
        v-if="selected" :key="selected.key" :entry="selected" :initial-group="focusGroup"
        :performance-enabled="performanceEnabled" :price-display="priceDisplay" :token-unit="unit"
      />
    </BaseDialog>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useElementSize, useMediaQuery, useWindowSize } from '@vueuse/core'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import Icon from '@/components/icons/Icon.vue'
import { platformLabel } from '@/utils/platformColors'
import type { PlazaPriceDisplay } from '@/utils/plazaCurrency'
import PlazaCatalogFilters from './PlazaCatalogFilters.vue'
import PlazaCatalogResults from './PlazaCatalogResults.vue'
import PlazaModelDetails from './PlazaModelDetails.vue'
import { offerMode, type CatalogEntry, type CatalogFilters } from './plazaCatalog'

const props = defineProps<{ entries: CatalogEntry[]; priceDisplay?: PlazaPriceDisplay; performanceEnabled?: boolean }>()
const search = defineModel<string>('search', { required: true })
const { t } = useI18n()
const units = ['1K', '1M'] as const
const layouts = ['grid', 'table'] as const
const unit = ref<typeof units[number]>('1M')
const view = ref<typeof layouts[number]>('grid')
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
const sort = ref('default')
const selected = shallowRef<CatalogEntry | null>(null)
const focusGroup = ref<number>()

function openDetails(entry: CatalogEntry, groupId?: number) {
  focusGroup.value = groupId
  selected.value = entry
}

const pageSize = 21
const page = ref(1)
const defaults: CatalogFilters = { platform: '', group: '', billing: '' }
const filters = ref({ ...defaults })
const filterCount = computed(() => Object.values(filters.value).filter(Boolean).length)
const active = computed(() => filterCount.value > 0 || !!search.value.trim())

function reset() {
  filters.value = { ...defaults }
  search.value = ''
}

const filtered = computed(() => {
  const q = search.value.trim().toLowerCase()
  const { platform, group, billing } = filters.value
  const matches: CatalogEntry[] = []
  for (const entry of props.entries) {
    if (platform && entry.platform !== platform) continue
    const matchesModel = !q || [entry.name, entry.platform, platformLabel(entry.platform), ...entry.offers.flatMap(offer => [offer.model.profile?.display_name || '', offer.model.provider || '', ...(offer.model.profile?.tags || []), ...(offer.model.profile?.endpoints || [])])]
      .some(value => value.toLowerCase().includes(q))
    const offers = entry.offers.filter(offer =>
      (!group || String(offer.group.id) === group) &&
      (!billing || offerMode(offer) === billing) &&
      (matchesModel || offer.group.name.toLowerCase().includes(q))
    )
    if (offers.length) matches.push({ ...entry, offers })
  }
  if (sort.value === 'name') matches.sort((a, b) => a.name.localeCompare(b.name))
  if (sort.value === 'groups') matches.sort((a, b) => b.offers.length - a.offers.length)
  return matches
})

const visible = computed(() => filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize))
watch(filtered, () => {
  page.value = 1
  selected.value = null
})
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
