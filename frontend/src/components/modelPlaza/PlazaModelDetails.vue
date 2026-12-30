<template>
  <div class="flex min-h-0 flex-1 flex-col">
    <div
      ref="tablist" role="tablist" :aria-label="entry.name"
      class="mx-4 mt-3 flex shrink-0 gap-1 rounded-xl bg-gray-100 p-1 dark:bg-dark-900 sm:mx-6 sm:mt-4"
    >
      <button
        v-for="tab in tabs" :id="tabId(tab)" :key="tab" type="button" role="tab" :data-plaza-tab="tab"
        :aria-selected="active === tab" :tabindex="active === tab ? 0 : -1" :aria-controls="panelId(tab)"
        class="tab"
        @click="select(tab)" @keydown="navigate"
      >
        <Icon :name="icons[tab]" size="sm" class="max-sm:hidden" />
        {{ label(tab) }}
      </button>
    </div>
    <div
      v-for="tab in tabs" :id="panelId(tab)" :key="tab" class="min-h-0 flex-1" :hidden="active !== tab"
      role="tabpanel" :aria-labelledby="tabId(tab)"
    >
      <!-- Mount each pane only on its first visit. Keep its own scroll position and chart choices until close. -->
      <PlazaScrollArea v-if="visited.has(tab)" :label="label(tab)" :content-class="tab === 'status' ? 'space-y-4 py-4' : 'py-4'">
        <div v-if="tab === 'prices'" class="space-y-5 pb-4 text-sm">
          <p v-if="profile?.description && !longDescription" class="whitespace-pre-wrap leading-relaxed text-gray-600 dark:text-dark-200">{{ profile.description }}</p>
          <div v-if="featured.model.stats || (scoreSource && entry.facts?.scores?.length)" class="summaries">
            <PlazaFactsLine v-if="featured.model.stats" :group="featured.group.name" :measured="featured.model.stats" />
            <PlazaBenchmarks v-if="scoreSource" layout="overview" :facts="entry.facts" :source="scoreSource" />
          </div>
          <PlazaPriceComparison :offers="offers" :selected-group="initialGroup" :price-display="priceDisplay" :token-unit="tokenUnit" />
          <p v-if="longDescription" class="whitespace-pre-wrap leading-relaxed text-gray-600 dark:text-dark-200">{{ profile?.description }}</p>
          <PlazaModelFacts :entry="entry" />
          <PlazaBenchmarks v-if="scoreSource && breakdown" layout="full" :facts="entry.facts" :source="scoreSource" />
        </div>
        <PlazaModelUsage v-else-if="tab === 'usage'" :offers="offers" :image-output="entry.facts?.output?.includes('image')" />
        <template v-else>
          <PlazaGroupSection
            v-for="{ group, model } in offers" :key="group.id"
            status-only :group="{ ...group, models: [model] }"
          />
        </template>
      </PlazaScrollArea>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import PlazaBenchmarks from './PlazaBenchmarks.vue'
import type { ModelScoreSource } from '@/api/modelPlaza'
import type { PlazaPriceDisplay } from '@/utils/plazaCurrency'
import PlazaFactsLine from './PlazaFactsLine.vue'
import { featuredOffer, type CatalogEntry } from './plazaCatalog'
import PlazaScrollArea from './PlazaScrollArea.vue'
import PlazaPriceComparison from './PlazaPriceComparison.vue'
import PlazaGroupSection from './PlazaGroupSection.vue'
import PlazaModelFacts from './PlazaModelFacts.vue'
import PlazaModelUsage from './PlazaModelUsage.vue'
import { plazaTabs, type PlazaTab } from './plazaQuery'

const props = defineProps<{
  entry: CatalogEntry
  initialGroup?: number
  priceDisplay?: PlazaPriceDisplay
  tokenUnit: '1K' | '1M'
  performanceEnabled?: boolean
  scoreSource?: ModelScoreSource
}>()
/** Kept by the parent for the address. An unknown or unavailable tab shows prices. */
const requested = defineModel<string>('tab', { default: '' })
const { t } = useI18n()
const profile = computed(() => offers.value[0]?.model.profile)
// Keep long descriptions in the same pane without displacing the first quote.
const longDescription = computed(() => {
  const text = profile.value?.description ?? ''
  return text.length > 150 || text.split('\n').length > 3
})
const breakdown = computed(() => {
  const scores = props.entry.facts?.scores
  return scores && (scores.length > 1 || scores[0]?.effort)
})
const id = useId()
const tablist = ref<HTMLElement>()
const tabId = (tab: PlazaTab) => `plaza-tab-${id}-${tab}`
const panelId = (tab: PlazaTab) => `plaza-panel-${id}-${tab}`
const icons = { prices: 'infoCircle', usage: 'terminal', status: 'trendingUp' } as const
const labels: Record<PlazaTab, string> = {
  prices: 'modelPlaza.catalog.pricingAndSpecs',
  usage: 'modelPlaza.usage.title', status: 'modelPlaza.performance.title'
}
const label = (tab: PlazaTab) => t(labels[tab])
const tabs = computed(() => plazaTabs.filter(tab => tab !== 'status' || props.performanceEnabled))
const active = computed(() => tabs.value.find(tab => tab === requested.value) ?? 'prices')
const visited = ref(new Set<PlazaTab>())
watch(active, tab => visited.value.add(tab), { immediate: true })
const offers = computed(() => {
  const list = props.entry.offers
  if (props.initialGroup == null) return list
  return [...list].sort((a, b) => Number(b.group.id === props.initialGroup) - Number(a.group.id === props.initialGroup))
})

watch(() => props.performanceEnabled, enabled => { if (!enabled) visited.value.delete('status') })

const featured = computed(() =>
  offers.value.find(offer => offer.group.id === props.initialGroup)
  ?? featuredOffer(offers.value, props.tokenUnit === '1K' ? 1_000 : 1_000_000, props.priceDisplay))

function select(tab: PlazaTab) {
  requested.value = tab
}

function navigate(event: KeyboardEvent) {
  const list = tabs.value
  const index = list.indexOf(active.value)
  let next: PlazaTab
  switch (event.key) {
    case 'ArrowLeft': next = list[(index - 1 + list.length) % list.length]; break
    case 'ArrowRight': next = list[(index + 1) % list.length]; break
    case 'Home': next = list[0]; break
    case 'End': next = list[list.length - 1]; break
    default: return
  }
  event.preventDefault()
  select(next)
  tablist.value?.querySelector<HTMLButtonElement>(`[data-plaza-tab="${next}"]`)?.focus()
}
</script>

<style scoped>
.summaries {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 26rem), 1fr));
  gap: 1rem;
}
.tab {
  @apply inline-flex min-h-9 min-w-0 flex-1 items-center justify-center gap-1.5 rounded-lg px-1 text-xs font-medium text-gray-600 transition-colors hover:text-gray-950 dark:text-dark-300 dark:hover:text-white sm:text-sm;
}
.tab[aria-selected="true"] {
  @apply bg-white text-primary-800 shadow-sm dark:bg-dark-700 dark:text-primary-200;
}
</style>
