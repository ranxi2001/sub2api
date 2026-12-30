<template>
  <div class="flex min-h-0 flex-1 flex-col">
    <div class="flex shrink-0 flex-col-reverse gap-x-4 border-b border-gray-200 px-4 dark:border-dark-700 sm:flex-row sm:items-center sm:justify-between sm:px-6">
      <div
        ref="tablist" role="tablist" :aria-label="entry.name"
        class="scrollbar-hide -mx-1 flex gap-4 overflow-x-auto sm:gap-6"
      >
        <button
          v-for="tab in tabs" :id="tabId(tab)" :key="tab" type="button" role="tab" :data-plaza-tab="tab"
          :aria-selected="active === tab" :tabindex="active === tab ? 0 : -1" :aria-controls="panelId(tab)"
          class="relative inline-flex h-12 shrink-0 items-center justify-center gap-2 whitespace-nowrap px-1 text-sm font-medium text-gray-500 transition-colors hover:text-primary-700 aria-selected:text-primary-700 dark:text-dark-300 dark:hover:text-primary-300 dark:aria-selected:text-primary-300 sm:h-14"
          @click="select(tab)" @keydown="navigate"
        >
          <Icon :name="icons[tab]" size="md" class="max-sm:hidden" />
          {{ label(tab) }}
          <span v-if="active === tab" class="absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-primary-500 dark:bg-primary-400"></span>
        </button>
      </div>
      <div
        class="flex min-w-0 items-center gap-2 pt-3 text-xs font-medium text-gray-500 dark:text-dark-300 sm:pt-0 sm:text-sm"
      >
        <PlazaModelIcon :platform="entry.platform" :vendor="entry.vendor" :icon="profile?.icon" />
        <span class="truncate">{{ entry.vendor || platformLabel(entry.platform) }}</span>
        <span aria-hidden="true" class="text-gray-400">·</span>
        <span class="shrink-0">{{ t('modelPlaza.catalog.offers', { count: entry.offers.length }) }}</span>
        <button type="button" class="share" data-plaza-share :title="t('modelPlaza.share.model')" @click="emit('share')">
          <Icon name="link" size="sm" />{{ t('modelPlaza.share.button') }}
        </button>
      </div>
    </div>
    <div v-if="profile && (profile.description || profile.tags?.length || profile.endpoints?.length || profile.display_name || profile.status === 'preview')" class="max-h-[24dvh] shrink-0 space-y-2 overflow-y-auto border-b px-4 py-3 text-sm dark:border-dark-700 sm:px-6">
      <div v-if="profile.display_name || profile.status === 'preview'" class="flex flex-wrap items-center gap-2">
        <code v-if="profile.display_name" class="text-xs text-gray-500 dark:text-dark-300">{{ entry.name }}</code>
        <span v-if="profile.status === 'preview'" class="rounded bg-amber-50 px-2 py-0.5 text-xs text-amber-800 dark:bg-amber-500/15 dark:text-amber-200">{{ t('modelPlaza.catalog.previewStatus') }}</span>
      </div>
      <p v-if="profile.description" class="whitespace-pre-wrap text-gray-700 dark:text-dark-100">{{ profile.description }}</p>
      <div v-if="profile.tags?.length" class="flex flex-wrap gap-1.5">
        <span v-for="tag in profile.tags" :key="tag" class="rounded-md bg-gray-100 px-2 py-0.5 text-xs text-gray-700 dark:bg-dark-700 dark:text-dark-200">{{ tag }}</span>
      </div>
      <div v-if="profile.endpoints?.length" class="flex flex-wrap items-center gap-1.5 text-xs text-gray-500 dark:text-dark-300">
        <span>{{ t('modelPlaza.catalog.supportedEndpoints') }}</span>
        <code v-for="endpoint in profile.endpoints" :key="endpoint" class="rounded-md bg-primary-50 px-2 py-1 text-primary-800 dark:bg-primary-500/10 dark:text-primary-200">{{ endpoint }}</code>
      </div>
    </div>
    <div
      v-for="tab in tabs" :id="panelId(tab)" :key="tab" class="min-h-0 flex-1" :hidden="active !== tab"
      role="tabpanel" :aria-labelledby="tabId(tab)"
    >
      <!-- Mount each pane only on its first visit. Keep its own scroll position and chart choices until close. -->
      <PlazaPriceComparison
        v-if="tab === 'prices' && visited.has(tab)"
        :offers="offers" :price-display="priceDisplay" :token-unit="tokenUnit"
      >
        <PlazaBenchmarks v-if="scoreSource" layout="detail" :facts="entry.facts" :source="scoreSource" />
        <div v-if="featured.model.stats" class="mt-3 flex flex-wrap items-center gap-x-2 text-xs">
          <strong>{{ featured.group.name }}</strong>
          <PlazaFactsLine :measured="featured.model.stats" />
        </div>
      </PlazaPriceComparison>
      <PlazaScrollArea v-else-if="visited.has(tab)" :label="label(tab)" :content-class="tab === 'status' ? 'space-y-4 py-4' : 'py-5'">
        <template v-if="tab === 'facts'">
          <section class="mb-5 rounded-xl border border-primary-200 bg-primary-50/50 px-4 py-3 dark:border-primary-400/25 dark:bg-primary-400/10" data-facts-price>
            <div class="flex flex-wrap items-center justify-between gap-2 text-sm">
              <h3 class="font-semibold">{{ featured.group.name }} <span class="text-xs font-normal">{{ unit }}</span></h3>
              <button type="button" class="font-medium text-primary-700 hover:underline dark:text-primary-200" @click="select('prices')">
                {{ t('modelPlaza.catalog.modelPrices') }} →
              </button>
            </div>
            <dl v-if="preview.length" class="mt-3 grid grid-cols-2 gap-3 sm:grid-cols-4">
              <div v-for="price in preview" :key="price.label">
                <dt class="text-xs text-gray-600 dark:text-dark-200">{{ t(price.label) }}</dt>
                <dd class="mt-1 text-lg"><PlazaPriceLines :price="price" /></dd>
              </div>
            </dl>
            <p v-else class="mt-2 text-sm">{{ t(complex ? 'modelPlaza.facts.conditionalPrice' : 'modelPlaza.detail.noPricing') }}</p>
            <PlazaFactsLine class="mt-2" :measured="featured.model.stats" />
          </section>
          <PlazaModelFacts :entry="entry" :source="scoreSource" />
        </template>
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
import PlazaFactsLine from './PlazaFactsLine.vue'
import PlazaModelIcon from './PlazaModelIcon.vue'
import { platformLabel } from '@/utils/platformColors'
import type { ModelScoreSource } from '@/api/modelPlaza'
import type { PlazaPriceDisplay } from '@/utils/plazaCurrency'
import PlazaPriceLines from './PlazaPriceLines.vue'
import { billingLabel, offerMode, summarizeOffer, type CatalogEntry } from './plazaCatalog'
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
const emit = defineEmits<{ share: [] }>()
/** Kept by the parent for the address. An unknown or unavailable tab shows prices. */
const requested = defineModel<string>('tab', { default: '' })
const { t } = useI18n()
const profile = computed(() => props.entry.offers[0]?.model.profile)
const id = useId()
const tablist = ref<HTMLElement>()
const tabId = (tab: PlazaTab) => `plaza-tab-${id}-${tab}`
const panelId = (tab: PlazaTab) => `plaza-panel-${id}-${tab}`
const icons = { prices: 'dollar', facts: 'infoCircle', usage: 'terminal', status: 'trendingUp' } as const
const labels: Record<PlazaTab, string> = {
  prices: 'modelPlaza.catalog.modelPrices', facts: 'modelPlaza.facts.title',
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

// Match the card's first quoted group. Never present a conditional rate as a flat price.
const scale = computed(() => props.tokenUnit === '1K' ? 1000 : 1000000)
const featured = computed(() => offers.value.find(item =>
  summarizeOffer(item, scale.value, props.priceDisplay).length) ?? offers.value[0])
const complex = computed(() => {
  const { model } = featured.value
  return !!(model.time_pricing?.periods?.length || model.price_rules || model.pricing?.intervals?.length ||
    model.tariff_mode === 'expression' || model.pricing?.image_minimum_charge)
})
const unit = computed(() => offerMode(featured.value) === 'token'
  ? t('modelPlaza.catalog.tokenUnit', { unit: props.tokenUnit })
  : t(billingLabel(offerMode(featured.value), featured.value.model)))
const preview = computed(() => complex.value ? [] :
  summarizeOffer(featured.value, scale.value, props.priceDisplay).filter(price => price.lines.length))

watch(() => props.performanceEnabled, enabled => { if (!enabled) visited.value.delete('status') })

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
.share {
  @apply ml-auto inline-flex shrink-0 items-center gap-1 rounded-lg border border-gray-200 px-2.5 py-1 text-xs font-medium text-gray-600 transition hover:border-primary-400 hover:text-primary-700 dark:border-dark-600 dark:text-dark-200 dark:hover:border-primary-500 dark:hover:text-primary-300 sm:ml-2;
}
</style>
